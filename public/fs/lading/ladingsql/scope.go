package ladingsql

import (
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/identity/identifier"
)

// Scope is the snapshots a statement is about, as Go values: what the two
// arguments of a macro say. The zero value names no mount; set one, or
// AllMounts.
type Scope struct {
	// Mount is the mount; AllMounts is every mount the visibility offers
	// instead.
	Mount     identifier.TaggedId
	AllMounts bool
	// Snap pins one snapshot. Zero is the newest complete one of each mount
	// in scope, unless AllSnapshots is set.
	Snap         time.Time
	AllSnapshots bool
}

// Args renders the scope as the mount and the snapshot argument of a macro.
func (inst Scope) Args() (mount string, snap string) {
	mount = "'" + AllMounts + "'"
	if !inst.AllMounts {
		mount = strconv.FormatUint(inst.Mount.Value(), 10)
	}
	switch {
	case inst.AllSnapshots:
		snap = "'" + AllSnapshots + "'"
	case inst.Snap.IsZero():
		snap = "'" + LatestSnapshot + "'"
	default:
		snap = strconv.FormatInt(inst.Snap.UnixNano(), 10)
	}
	return
}

// Call renders a call of the named macro over the scope. The newest snapshot
// is left out where a missing second argument means it, which is everywhere
// but in [FuncSnapshots].
func (inst Scope) Call(macro string) string {
	mount, snap := inst.Args()
	if macro != FuncSnapshots && !inst.AllSnapshots && inst.Snap.IsZero() {
		return macro + "(" + mount + ")"
	}
	return macro + "(" + mount + ", " + snap + ")"
}
