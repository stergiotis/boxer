package sensors

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// HwmonClassDir is the sysfs-relative root for kernel hwmon devices.
const HwmonClassDir = "class/hwmon"

// DefaultCriticalC is the per-sensor critical threshold to use when no
// "<basepath>_crit" file exists. Matches btop's 95000-millidegree default.
const DefaultCriticalC float32 = 95

// CollectorI is the public surface a sensor enumerator implements.
type CollectorI interface {
	All(ctx context.Context) iter.Seq2[sysmsnap.TempReading, error]
	Sample(ctx context.Context) (readings []sysmsnap.TempReading, err error)
}

// Options configures a [Collector].
type Options struct {
	// Sys, when non-nil, overrides the sysfs.Reader the Collector reads
	// from. The default is sysfs.New("") which resolves "/sys".
	Sys *sysfs.Reader
}

// Collector enumerates temperature sensors under /sys/class/hwmon. The
// zero value is not directly usable — call [New].
type Collector struct {
	sys *sysfs.Reader
}

// New returns a sensor Collector configured by opts. The returned error
// is always nil today; the signature reserves the slot for forward-
// compatibility.
func New(opts Options) (inst *Collector, err error) {
	if opts.Sys == nil {
		opts.Sys = sysfs.New("")
	}
	inst = &Collector{sys: opts.Sys}
	return
}

var _ CollectorI = (*Collector)(nil)

// All iterates discovered temperature sensors. Discovery is repeated each
// call (cheap on a typical machine — one or two hwmon entries with a
// handful of inputs); a hot loop should call [Collector.Sample] and reuse the slice.
//
// A missing /sys/class/hwmon directory yields nothing without error; this
// matches low-end / virtualized hardware that expose no hwmon class.
func (inst *Collector) All(ctx context.Context) (seq iter.Seq2[sysmsnap.TempReading, error]) {
	return func(yield func(sysmsnap.TempReading, error) bool) {
		names, err := inst.sys.ListDir(HwmonClassDir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return
			}
			yield(sysmsnap.TempReading{}, err)
			return
		}
		for _, hwmonName := range names {
			if !strings.HasPrefix(hwmonName, "hwmon") {
				continue
			}
			select {
			case <-ctx.Done():
				yield(sysmsnap.TempReading{}, ctx.Err())
				return
			default:
			}
			if !inst.walkHwmon(hwmonName, yield) {
				return
			}
		}
	}
}

// Sample returns all discovered temperature readings as a slice. Unreadable
// individual temp*_input files are skipped best-effort during enumeration; hard
// errors (such as directory read failure or ctx cancellation) abort and return
// the partial slice with the error.
func (inst *Collector) Sample(ctx context.Context) (readings []sysmsnap.TempReading, err error) {
	for r, ierr := range inst.All(ctx) {
		if ierr != nil {
			err = ierr
			return
		}
		readings = append(readings, r)
	}
	return
}

// walkHwmon enumerates one hwmon device, yielding TempReadings via yield.
// Returns false when the caller broke out of iteration so the outer loop
// can stop too.
func (inst *Collector) walkHwmon(hwmonName string, yield func(sysmsnap.TempReading, error) bool) (cont bool) {
	base := filepath.Join(HwmonClassDir, hwmonName)
	chip, _ := inst.sys.ReadString(filepath.Join(base, "name"))
	if chip == "" {
		chip = hwmonName
	}

	// Try the hwmon dir first. If it has no temp*_input files, fall back
	// to <hwmon>/device/. Some chipsets (k10temp on certain kernels) put
	// the temp files under device/.
	dir := base
	names, err := inst.sys.ListDir(base)
	if err != nil {
		return true
	}
	if !hasTempInputs(names) {
		deviceDir := filepath.Join(base, "device")
		dnames, derr := inst.sys.ListDir(deviceDir)
		if derr != nil || !hasTempInputs(dnames) {
			return true
		}
		dir = deviceDir
		names = dnames
	}

	var chipReadings []sysmsnap.TempReading
	hasTdie := false
	for _, n := range names {
		if !strings.HasPrefix(n, "temp") || !strings.HasSuffix(n, "_input") {
			continue
		}
		inputPath := filepath.Join(dir, n)
		basePath := strings.TrimSuffix(inputPath, "_input")

		tempStr, terr := inst.sys.ReadString(inputPath)
		if terr != nil {
			// Best-effort: skip unreadable inputs. Kernel files may
			// transiently disappear (sensor unplug), have unusual
			// permissions, or sit behind broken symlink chains; none
			// warrant aborting enumeration of the remaining sensors.
			continue
		}
		tempC, perr := parseMilliC(tempStr)
		if perr != nil {
			continue
		}

		label, _ := inst.sys.ReadString(basePath + "_label")
		if label == "" {
			label = strings.TrimSuffix(n, "_input")
		}
		if strings.HasPrefix(label, "Tdie") {
			hasTdie = true
		}

		critC := DefaultCriticalC
		critKnown := false
		if critStr, cerr := inst.sys.ReadString(basePath + "_crit"); cerr == nil && critStr != "" {
			if c, err := parseMilliC(critStr); err == nil {
				critC = c
				critKnown = true
			}
		}

		chipReadings = append(chipReadings, sysmsnap.TempReading{
			Name:           chip + "/" + label,
			Path:           inputPath,
			TempC:          tempC,
			CriticalC:      critC,
			CriticalKnown:  critKnown,
			KindCPUPackage: isCPUPackageLabel(label),
			KindCPUCore:    isCPUCoreLabel(label),
		})
	}
	for _, tr := range chipReadings {
		if !hasTdie && !tr.KindCPUPackage && strings.HasPrefix(strings.TrimPrefix(tr.Name, chip+"/"), "Tctl") {
			tr.KindCPUPackage = true
		}
		if !yield(tr, nil) {
			return false
		}
	}
	return true
}

func hasTempInputs(names []string) (yes bool) {
	for _, n := range names {
		if strings.HasPrefix(n, "temp") && strings.HasSuffix(n, "_input") {
			return true
		}
	}
	return false
}

func parseMilliC(s string) (c float32, err error) {
	var n int64
	n, err = strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return
	}
	c = float32(n) / 1000
	return
}

func isCPUPackageLabel(label string) (yes bool) {
	return strings.HasPrefix(label, "Package id") ||
		strings.HasPrefix(label, "Tdie") ||
		strings.HasPrefix(label, "SoC Temperature")
}

func isCPUCoreLabel(label string) (yes bool) {
	return strings.HasPrefix(label, "Core") ||
		strings.HasPrefix(label, "Tccd")
}
