// Package drm provides shared Linux sysfs DRM card discovery for GPU
// collectors.
package drm

import (
	"cmp"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/sysfs"
)

// SysClassDRM is the sysfs-relative class root for DRM cards.
const SysClassDRM = "class/drm"

// Card describes one discovered DRM card matching a requested PCI vendor.
type Card struct {
	// Name is the /sys/class/drm basename (e.g. "card0").
	Name string
	// Index is the numeric card index parsed from Name (e.g. 0 for "card0").
	Index int
	// PCIID is the normalized lowercase hex PCI device ID (e.g. "0x9a49").
	PCIID string
}

// DiscoverByVendor enumerates /sys/class/drm/cardN entries whose PCI vendor
// matches vendor, returning them sorted numerically by card index. An absent
// /sys/class/drm directory yields nil, nil.
func DiscoverByVendor(sys *sysfs.Reader, vendor uint16) (cards []Card, err error) {
	names, lerr := sys.ListDir(SysClassDRM)
	if lerr != nil {
		if errors.Is(lerr, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, lerr
	}
	for _, name := range names {
		idx, ok := parseCardIndex(name)
		if !ok {
			continue
		}
		base := filepath.Join(SysClassDRM, name, "device")
		vendorStr, verr := sys.ReadString(filepath.Join(base, "vendor"))
		if verr != nil {
			continue
		}
		v, perr := parseHex16(vendorStr)
		if perr != nil || v != vendor {
			continue
		}
		devStr, derr := sys.ReadString(filepath.Join(base, "device"))
		if derr != nil {
			continue
		}
		cards = append(cards, Card{
			Name:  name,
			Index: idx,
			PCIID: normalizePCIID(devStr),
		})
	}
	slices.SortFunc(cards, func(a, b Card) int {
		return cmp.Compare(a.Index, b.Index)
	})
	return cards, nil
}

// CardPCIBDF resolves the PCI bus/device/function string (e.g. "0000:00:02.0")
// for card via the /sys/class/drm/<card>/device symlink. Returns ok=false if
// the symlink cannot be resolved or does not name a PCI BDF.
func CardPCIBDF(sys *sysfs.Reader, card string) (bdf string, ok bool) {
	target, err := sys.EvalSymlink(filepath.Join(SysClassDRM, card, "device"))
	if err != nil {
		return "", false
	}
	base := filepath.Base(target)
	if !strings.Contains(base, ":") {
		return "", false
	}
	return base, true
}

func parseCardIndex(name string) (idx int, ok bool) {
	rest, found := strings.CutPrefix(name, "card")
	if !found || rest == "" {
		return 0, false
	}
	for i := range len(rest) {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseHex16(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	v, err := strconv.ParseUint(s, 16, 16)
	return uint16(v), err
}

func normalizePCIID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s != "" && !strings.HasPrefix(s, "0x") {
		s = "0x" + s
	}
	return s
}
