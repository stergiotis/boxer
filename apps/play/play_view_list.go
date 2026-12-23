package play

import (
	"slices"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// play_view_list.go is the list of views beside the result (ADR-0434
// (proposed) §SD6): every view of the body, grouped by the question it
// answers, each with whether it fits the result or what it needs. The dock
// holds the views that are open; choosing one that does not fit opens it on
// its guide (play_pane_guide.go).
//
// The list is a tab like any other (viewsTabID). A play without it, as an
// applet embeds it, keeps every registered tab on the strip with its mark.

const viewsTabID = "views"

// ViewGroupE is the question a view answers. A tab without a group is not a
// view: it is not listed, and it is always on the strip.
type ViewGroupE uint8

const (
	ViewGroupNone ViewGroupE = iota
	ViewGroupRows
	ViewGroupTrends
	ViewGroupPlaces
	ViewGroupStructure
	ViewGroupFlows
	ViewGroupItems
	ViewGroupRisk
	ViewGroupQuery
	viewGroupCount
)

var viewGroupTitles = [viewGroupCount]string{"", "Rows", "Amounts and time", "Places",
	"Structure", "Connections", "Items", "Risk", "This query"}

// viewListed reports whether the view list decides if the tab is on the
// strip: it is a view, still in the body, and the window has the list.
func (inst *PlayApp) viewListed(spec *TabSpec) bool {
	if spec.Group == ViewGroupNone || spec.Zone != TabZoneBody {
		return false
	}
	_, has := inst.tabs.specForSlug(viewsTabID)
	return has
}

// closable reports whether the tab can be off the strip: a listed view, or a
// tool pane, which the View menu lists.
func (inst *PlayApp) closable(spec *TabSpec) bool {
	if inst.viewListed(spec) {
		return true
	}
	_, has := inst.tabs.specForSlug(viewsTabID)
	return has && spec.Zone == TabZoneTools
}

// viewOpen reports whether the tab is on the strip.
func (inst *PlayApp) viewOpen(spec *TabSpec) bool {
	return !inst.closable(spec) || inst.openViews[spec.ID]
}

// firstTools are the tool panes a fresh window has open: the ones a person
// reads while writing the query. The others are in the View menu.
var firstTools = []string{"docs", "diagnostics", "snippets"}

// openView puts a view or a tool pane on its strip; a tab that is always on
// it is not affected.
func (inst *PlayApp) openView(id string) {
	if inst.openViews == nil {
		inst.openViews = make(map[string]bool, 4)
	}
	inst.openViews[id] = true
}

func (inst *PlayApp) closeView(spec *TabSpec) {
	delete(inst.openViews, spec.ID)
	if inst.raisedTab == spec.DockID {
		inst.raisedTab = 0
	}
}

// seedOpenViews opens what a fresh window starts with: the rows, a few
// tools, the panes a host contributed, and those a BOXER_PLAY_FOCUS_* knob
// names. A launch on a view comes before it, and the rows then stay in the
// list.
func (inst *PlayApp) seedOpenViews() {
	if inst.viewsSeeded {
		return
	}
	inst.viewsSeeded = true
	launched := slices.ContainsFunc(inst.tabs.all(), func(spec TabSpec) bool {
		return inst.viewListed(&spec) && inst.openViews[spec.ID]
	})
	if !launched {
		inst.openView(tablePaneId)
	}
	for _, id := range slices.Concat(firstTools, focusedTabIDs()) {
		inst.openView(id)
	}
	for _, spec := range inst.tabs.all() {
		if spec.Contributed {
			inst.openView(spec.ID)
		}
	}
}

// needsPanelI is a panel without a format that can still say in a few words
// what it needs.
type needsPanelI interface{ Needs() string }

// paneNeeds is paneReject in a few words: what the result lacks for the
// panel, as names. It is empty when the panel accepts, and while there is
// nothing to judge.
func paneNeeds(p PanelI, in tabVerdict) (needs string) {
	if reason, verdict := paneReject(p, in); reason == "" || !verdict {
		return
	}
	var format *paneFormat
	if fp, ok := p.(formattedPanelI); ok {
		format = fp.Format()
	}
	for _, ch := range p.Channels() {
		if !ch.Required {
			continue
		}
		state, schema := requiredOffer(ch.ID, in)
		switch {
		case state == offerAbsent:
			node, _ := splitFedChannel(ch.ID)
			return "needs a CTE " + string(node)
		case state == offerSchema && format != nil:
			input := format.input(ch.ID)
			if input == nil {
				continue
			}
			var names []string
			for _, col := range input.formFor(schema).unmet(schema) {
				if col.Open {
					names = append(names, "a "+col.Kind.String())
				} else {
					names = append(names, col.Name)
				}
			}
			if len(names) > 0 {
				return "needs " + strings.Join(names, ", ")
			}
		}
	}
	if np, ok := p.(needsPanelI); ok {
		return np.Needs()
	}
	return "does not fit"
}

// viewState is a view's state in words, and the longer text for its hover.
func (inst *PlayApp) viewState(spec *TabSpec, row *paneRow, f *TabFrame) (state string, hover string) {
	switch {
	case row.Needs != "":
		state, hover = row.Needs, row.Reject
	case spec.ShapeContract && row.Draws == PaneDrawYes:
		state = "fits"
		// Some views tell only from the values, once they have drawn them.
		mark, drew := inst.paneDrawn[spec.ID]
		if spec.Status != nil && row.Node == "" && drew && mark.fed && mark.result == f.Result {
			if _, reject := spec.Status(); reject != "" {
				state, hover = "does not fit these values", reject
			}
		}
	}
	if row.Node != "" {
		state = strings.TrimPrefix(state+" · reads "+string(row.Node), " · ")
	}
	if len(row.Drives) > 0 {
		drives := "drives the query"
		if len(row.Unfilled) > 0 {
			drives = "the query waits for it"
		}
		state = strings.TrimPrefix(state+" · "+drives, " · ")
		hover = strings.TrimPrefix(hover+"\nIt writes "+describeDrivenSignals(row.Drives, row.Unfilled)+", which the query reads.", "\n")
	}
	return
}

// renderViewList draws the list. Its order is the registration order within
// a group and does not follow the result, so that a view keeps its place.
func (inst *PlayApp) renderViewList(f *TabFrame) {
	specs := inst.tabs.all()
	rows := inst.paneRows(f.Schema)
	for group := ViewGroupRows; group < viewGroupCount; group++ {
		first := true
		for i := range specs {
			spec := &specs[i]
			if spec.Group != group || !inst.viewListed(spec) {
				continue
			}
			if first {
				menuWeak(viewGroupTitles[group])
				first = false
			}
			inst.renderViewEntry(spec, &rows[i], f)
		}
	}
}

func (inst *PlayApp) renderViewEntry(spec *TabSpec, row *paneRow, f *TabFrame) {
	state, hover := inst.viewState(spec, row, f)
	atoms := c.Atoms().Text(spec.Title)
	if state != "" {
		atoms = atoms.BeginRichText(state).Small().Weak().End().ShrinkLast()
	}
	btn := c.Button(inst.ids.PrepareStr("view-"+spec.ID), atoms.Keep()).
		Kind(c.ButtonKindGhost).Small().Selected(inst.openViews[spec.ID]).ReserveFrame().Truncate()
	if hover == "" {
		hover = state // which a narrow list cuts
	}
	if hover != "" {
		btn = btn.HoverText(hover)
	}
	if btn.SendResp().HasPrimaryClicked() {
		inst.personShowPane(spec.ID)
	}
}

// paneRow is what play knows about one pane this frame. Title is the spec's
// static title.
type paneRow struct {
	TabID  string
	Title  string
	DockID uint64
	// Node is the node feeding this pane when it is not the active one — a 6c
	// binding, or the Detail follow. Empty otherwise.
	Node NodeID
	// Reject is the panel's own reason its required channels cannot be filled,
	// or "" when they can (or when there is no honest text — see paneReject).
	Reject string
	// Drives are the names this pane writes that the split reads; Unfilled is
	// the subset nothing has filled yet.
	Drives   []string
	Unfilled []string
	// Panel says the pane draws a result; only a panel can be bound or
	// rejects one.
	Panel bool
	// Draws is the three-way verdict list_panes reports (paneDraws), and
	// Publishes every name the pane writes, read or not.
	Draws PaneDrawE
	// Needs is Reject in a few words, for the view list.
	Needs     string
	Publishes []string
}

// paneRows is every pane's row, in registration order: the view list groups
// them, and list_panes reports them (ADR-0270 §SD1). A pane bound to another
// node is judged against that node's schema.
func (inst *PlayApp) paneRows(active *arrow.Schema) (rows []paneRow) {
	specs := inst.tabs.all()
	reads := bufferReads(inst.paramSlots)
	rows = make([]paneRow, 0, len(specs))
	for i := range specs {
		spec := &specs[i]
		row := paneRow{TabID: spec.ID, Title: spec.Title, DockID: spec.DockID, Panel: spec.Panel != nil}
		in := tabVerdict{
			schema: inst.paneSchemaFor(spec.ID, active),
			split:  inst.currentSplit,
			reads:  reads,
			sig:    inst.frameSig,
			bound:  inst.paramSyncedValues,
		}
		if node := inst.resolvedTabNode(spec.ID); node != inst.activeNodeID() {
			row.Node = node
		}
		row.Drives, row.Unfilled = signalRelation(spec, in)
		if spec.Panel != nil {
			// An interaction-gated reason ("Select a row …") is reported too;
			// only the strip's marks leave it out.
			row.Reject, _ = paneReject(spec.Panel, in)
			row.Draws, _ = paneDraws(spec.Panel, in)
			row.Needs = paneNeeds(spec.Panel, in)
		}
		for _, w := range declaredWrites(spec) {
			row.Publishes = append(row.Publishes, string(w))
		}
		rows = append(rows, row)
	}
	return
}

// paneSchemaFor is the schema a tab's frame-fed channels would be offered this
// frame: the bound node's lane view when the tab resolves off the active node
// (6c), else the active result's. The narrow half of frameFor.
func (inst *PlayApp) paneSchemaFor(tabID string, active *arrow.Schema) (schema *arrow.Schema) {
	schema = active
	node, bound := inst.resolvedNodes[tabID]
	if !bound || node == inst.activeNodeID() {
		return
	}
	if v, has := inst.boundViews[node]; has {
		schema = v.schema
	}
	return
}

// describeDrivenSignals lists the driven names, marking the ones nothing has
// filled — those are why a Run is refused, and this pane is where to fix it.
func describeDrivenSignals(drives, unfilled []string) string {
	if len(unfilled) == 0 {
		return strings.Join(drives, ", ")
	}
	needs := make(map[string]bool, len(unfilled))
	for _, n := range unfilled {
		needs[n] = true
	}
	parts := make([]string, 0, len(drives))
	for _, n := range drives {
		if needs[n] {
			n += " (needs a value)"
		}
		parts = append(parts, n)
	}
	return strings.Join(parts, ", ")
}

func menuWeak(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Small().Weak()
	}
}
