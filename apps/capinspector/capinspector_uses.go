package capinspector

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// Who uses a capability is read from the app registry: an app declares the
// subjects it asks for, each with a reason. keelson('client_caps') is the
// same as a table.

// use is one subject an app declares.
type use struct {
	app     app.AppIdT
	name    string
	why     string
	subject string
	// reason is the declaration's own text, which why shortens.
	reason string
}

// usesOf is what the apps of manifests declare of one capability, by app name;
// an app's own stay in the order it declares them, since one reason may carry on
// from the one before. It is linear in the declared subjects of all apps.
func usesOf(spec CapSpec, manifests []app.Manifest) (uses []use) {
	if spec.Everyone != "" {
		return
	}
	for _, m := range manifests {
		name := cmp.Or(m.Display, m.SubjectAlias())
		if spec.AppFilter != nil {
			for _, f := range m.Caps {
				if spec.AppFilter(f) {
					uses = append(uses, use{app: m.Id, name: name, why: plainReason(f.Reason), subject: f.Pattern, reason: f.Reason})
				}
			}
		}
		if spec.HostInjected != nil {
			if pattern := spec.HostInjected(m); pattern != "" {
				// A key that ends in "-" is the prefix of one key per item.
				why := "Keeps its " + strings.ReplaceAll(strings.Join(m.PersistedKeys, ", ")+",", "-,", ",")
				why = strings.TrimSuffix(why, ",")
				uses = append(uses, use{app: m.Id, name: name, why: why, subject: pattern, reason: why})
			}
		}
	}
	slices.SortStableFunc(uses, func(a, b use) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), cmp.Compare(a.app, b.app))
	})
	return
}

var (
	reasonApp    = regexp.MustCompile(`^[a-z0-9_.]+: `)
	reasonRecord = regexp.MustCompile(`\s*\((?:proposed, )?ADR-[^()]*\)`)
)

// plainReason is a declared reason without what the table says beside it or a
// reader of the table does not look up: the app's own name in front, and the
// decision records cited. The cell's hover has the whole text.
func plainReason(reason string) (s string) {
	s = reasonApp.ReplaceAllString(strings.TrimSpace(reason), "")
	s = reasonRecord.ReplaceAllString(s, "")
	if r, n := utf8.DecodeRuneInString(s); n > 0 {
		s = string(unicode.ToUpper(r)) + s[n:]
	}
	return
}

// countApps is the number of different apps in uses, which are sorted by app.
func countApps(uses []use) (n int) {
	for i := range uses {
		if i == 0 || uses[i].app != uses[i-1].app {
			n++
		}
	}
	return
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// usesText is the line over the table.
func usesText(uses []use) string {
	n := countApps(uses)
	switch {
	case n == 0:
		return "No app of this program asks for it."
	case n == len(uses):
		return plural(n, "app") + " can ask for it"
	}
	return plural(n, "app") + " can ask for it, on " + plural(len(uses), "subject")
}

// registryUses is every capability's uses, read again when an app was
// registered since: an applet stored while the program runs is one.
type registryUses struct {
	apps int
	of   map[CapId][]use
	gen  uint64
}

func (inst *registryUses) refresh(reg *app.Registry) {
	n := reg.Len()
	if inst.of != nil && inst.apps == n {
		return
	}
	manifests := reg.AllManifests()
	inst.apps, inst.of = n, make(map[CapId][]use, len(Registry))
	for id, spec := range Registry {
		inst.of[id] = usesOf(spec, manifests)
	}
	inst.gen++
}

// usesTable is the record of one capability's uses, and what the grid over it
// keeps between frames.
type usesTable struct {
	cap   CapId
	gen   uint64
	rec   arrow.RecordBatch
	sort  recordtable.SortState
	state recordtable.State
	// picked is the row the person selected, -1 for none.
	picked int64
	// width is the pane's width the columns are laid out for.
	width float32
}

func (inst *usesTable) bind(capId CapId, gen uint64, uses []use) {
	if inst.rec != nil && inst.cap == capId && inst.gen == gen {
		return
	}
	inst.release()
	rows := make([][]string, len(uses))
	for i, u := range uses {
		rows[i] = []string{u.name, u.why}
	}
	inst.cap, inst.gen, inst.picked = capId, gen, -1
	inst.rec = recordtable.StringRecord([]string{"App", "What for"}, rows)
}

func (inst *usesTable) release() {
	if inst.rec != nil {
		inst.rec.Release()
		inst.rec = nil
	}
}

// appWidth is the App column's, wide enough for most names on one line; the
// reasons get the rest of the pane.
const (
	appWidth    float32 = 205
	reasonFloor float32 = 200
	gridMargin  float32 = 14
)

// layout takes the pane's width and says whether the columns have to be laid
// out again for it.
func (inst *usesTable) layout(pane float32) (reason float32, changed bool) {
	if d := pane - inst.width; d > 1 || d < -1 {
		inst.width, changed = pane, true
	}
	return max(inst.width-appWidth-gridMargin, reasonFloor), changed
}
