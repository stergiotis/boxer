package psi

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strconv"
	"syscall"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/procfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// Options configures a [Collector].
type Options struct {
	// Proc is the procfs reader; nil defaults to procfs.New("") ("/proc").
	Proc *procfs.Reader
	// NowFunc overrides the sample clock when non-nil.
	NowFunc func() time.Time
}

// CollectorI is the public surface a PSI sampler implements.
type CollectorI interface {
	Sample(ctx context.Context) (sysmsnap.PSISnapshot, error)
}

// Collector samples Linux Pressure Stall Information. It is stateless beyond
// its readers — every field is an absolute reading, so no priming is needed.
type Collector struct {
	proc  *procfs.Reader
	nowFn func() time.Time
}

// New returns a PSI Collector.
func New(opts Options) (inst *Collector, err error) {
	if opts.Proc == nil {
		opts.Proc = procfs.New("")
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}
	inst = &Collector{proc: opts.Proc, nowFn: opts.NowFunc}
	return
}

var _ CollectorI = (*Collector)(nil)

// Sample reads the three pressure files. Missing or unsupported /proc/pressure
// files (ENOENT, ENOTSUP/EOPNOTSUPP) yield Available=false without error so
// callers degrade gracefully on kernels without PSI; hard read errors (such as
// EACCES or EIO) propagate.
func (inst *Collector) Sample(ctx context.Context) (snap sysmsnap.PSISnapshot, err error) {
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	default:
	}

	snap.SampledAtUnixMs = inst.nowFn().UnixMilli()
	var ok1, ok2, ok3 bool
	var e1, e2, e3 error
	snap.CPU, ok1, e1 = inst.readResource("pressure/cpu")
	snap.Memory, ok2, e2 = inst.readResource("pressure/memory")
	snap.IO, ok3, e3 = inst.readResource("pressure/io")
	snap.Available = ok1 || ok2 || ok3
	if joined := errors.Join(e1, e2, e3); joined != nil {
		err = eh.Errorf("read /proc/pressure: %w", joined)
	}
	return
}

// readResource parses one /proc/pressure/<name> file. Absent or unsupported
// files return (zero, false, nil); unexpected errors return (zero, false, err).
func (inst *Collector) readResource(rel string) (r sysmsnap.PSIResource, ok bool, err error) {
	raw, e := inst.proc.ReadFile(rel)
	if e != nil {
		if errors.Is(e, fs.ErrNotExist) || errors.Is(e, syscall.ENOTSUP) || errors.Is(e, syscall.EOPNOTSUPP) {
			return sysmsnap.PSIResource{}, false, nil
		}
		return sysmsnap.PSIResource{}, false, e
	}
	for line := range procfs.IterLines(raw) {
		var kind []byte
		var p sysmsnap.PSIPressure
		fieldIdx := 0
		for f := range procfs.IterFields(line) {
			if fieldIdx == 0 {
				kind = f
				fieldIdx++
				continue
			}
			applyPressureKV(&p, f)
			fieldIdx++
		}
		if fieldIdx < 2 {
			continue
		}
		switch string(kind) {
		case "some":
			r.Some = p
		case "full":
			r.Full = p
		}
	}
	return r, true, nil
}

// applyPressureKV parses one "avg10=…", "avg60=…", "avg300=…", or "total=…" field.
func applyPressureKV(p *sysmsnap.PSIPressure, kv []byte) {
	k, v, found := bytes.Cut(kv, []byte("="))
	if !found {
		return
	}
	switch string(k) {
	case "avg10":
		p.Avg10 = parseFloat32(string(v))
	case "avg60":
		p.Avg60 = parseFloat32(string(v))
	case "avg300":
		p.Avg300 = parseFloat32(string(v))
	case "total":
		if n, err := strconv.ParseUint(string(v), 10, 64); err == nil {
			p.TotalUs = n
		}
	}
}

func parseFloat32(s string) (f float32) {
	v, err := strconv.ParseFloat(s, 32)
	if err != nil {
		return 0
	}
	return float32(v)
}
