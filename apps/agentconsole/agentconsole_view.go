package agentconsole

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/apps/opsdemo"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsmview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/inspector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// The window runs in the order of the work: above, the window and the grant
// over it; under them, at the left what there is to pick from, the operations
// that window offers and the calls made, and beside it the call being written
// and the result of one; at the foot the status.

const (
	tabCall uint64 = iota + 1
	tabOperations
	tabCalls
	tabResult
)

// setupRowHeight is a framed button's height, on whose middle line the
// captions and fields of a row stand.
const setupRowHeight = 30

// The widths of the call's two fields, in points. A line of JSON is short, so
// the arguments box stops at argsWidth; operationBeside is what the caption and
// the longest effect badge take beside the operation's name.
const (
	argsWidth         float32 = 520
	operationWidth    float32 = 200
	operationMinWidth float32 = 90
	operationBeside   float32 = 190
)

const (
	whyNoWindow = "Open a window first, or give the key of one that is open."
	whyNoBus    = "This needs the app runtime, and this host has none."
	whyAsking   = "Waiting for your answer, under Your turn in the menu bar."
	whyNoGrant  = "This needs a grant over the window. Request one first."
)

const (
	tipApp          = "The apps with operations an agent may call."
	tipOpen         = "Open a window of this app and take its key."
	tipDemo         = "Open the operations demo: a note and a level, made for trying calls."
	tipGrant        = "Ask for a task that may act on this window. You approve it yourself, as you would a model's."
	tipStop         = "End the task and its grant."
	tipDestinations = "What the task may reach beyond the window, separated by commas."
	tipTurn         = "Do what a coordinator does before each model turn: list what others changed in the task's windows, and lift the pause such a change caused."
	tipCall         = "Send the operation with these arguments."
	tipCatalog      = "Ask the host again what the window's app offers."
	tipSvg          = "Ask the host for a picture of the window as SVG."
	tipPng          = "Ask the host for a picture of the window as PNG."
)

// catalog is what the granted window's app offers. gen moves with it, so
// the list's record is rebuilt only then.
type catalog struct {
	app     string
	display string
	ops     []agent.Operation
	schemas map[string]string
	asked   map[string]bool
	gen     uint64
}

// view is what one frame draws, taken under the lock.
type view struct {
	phase    phaseE
	grant    agent.Grant
	granted  uint64
	note     string
	noteAt   time.Time
	rows     []row
	refs     []*row
	inflight int
	logGen   uint64
	app      string
	display  string
	ops      []agent.Operation
	catGen   uint64
	schema   string
}

// viewLocked copies what the frame draws, the newest call first; inst.mu is
// held. n is the log, at most keepRows.
func (inst *App) viewLocked() (v view) {
	v = view{phase: observePhase(inst.asking, inst.grant.Handle), grant: inst.grant, granted: inst.granted, note: inst.note, noteAt: inst.noteAt,
		inflight: inst.inflight, logGen: inst.logGen, app: inst.cat.app, display: inst.cat.display, ops: inst.cat.ops, catGen: inst.cat.gen,
		schema: inst.cat.schemas[strings.TrimSpace(inst.op)]}
	for _, r := range slices.Backward(inst.rows) {
		v.rows, v.refs = append(v.rows, *r), append(v.refs, r)
	}
	return
}

// takePickedLocked fills in the arguments of the operation picked, once its
// schema is here; inst.mu is held.
func (inst *App) takePickedLocked() {
	schema, ok := inst.cat.schemas[inst.picked]
	if inst.picked == "" || !ok {
		return
	}
	inst.args, inst.picked = blankArgs(schema), ""
	c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&inst.args)
}

func (v *view) operation(name string) (o agent.Operation, ok bool) {
	i := slices.IndexFunc(v.ops, func(o agent.Operation) bool { return o.Name == name })
	if i < 0 {
		return
	}
	return v.ops[i], true
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func caption(text string) { c.Label(text).Selectable(false).Send() }

// button draws a command, greyed with its reason in the hover where why says
// it does not apply. One that applies stands in the row itself: a row that
// wraps moves a button to the next line, but not a scope around one, whose
// label would be broken to the room left.
func (inst *App) button(key, label, tip string, kind c.ButtonKindE, why string) bool {
	draw := func(tip string) bool {
		return c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(kind).Extend().HoverText(tip).SendResp().HasPrimaryClicked()
	}
	if why == "" {
		return draw(tip)
	}
	for range c.EnabledUi(false).KeepIter() {
		draw(why)
	}
	return false
}

// whyNoRequest is why a grant cannot be asked for, "" when it can.
func (inst *App) whyNoRequest(v *view) string {
	_, ok := inst.instance()
	switch {
	case inst.bus == nil:
		return whyNoBus
	case v.phase == phaseAsking:
		return whyAsking
	case !ok:
		return whyNoWindow
	}
	return ""
}

// whyNoCall is why nothing can be called, "" when it can.
func (inst *App) whyNoCall(v *view) string {
	_, ok := inst.instance()
	switch {
	case v.grant.Handle != "" && ok:
		return ""
	case v.phase == phaseAsking:
		return whyAsking
	case !ok:
		return whyNoWindow
	}
	return whyNoGrant
}

func (inst *App) renderBody(v view) {
	if v.inflight > 0 {
		// An answer lands between frames; without this a host that draws on
		// input would show it at the next input.
		c.RequestRepaint()
	}
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).Resizable(false).KeepIter() {
		inst.renderStatusRow(&v)
	}
	for range c.PanelTopInside(inst.ids.PrepareStr("setup")).Resizable(false).KeepIter() {
		inst.renderSetup(&v)
	}
	for range c.PanelCentralInside().KeepIter() {
		if v.phase != phaseGranted && len(v.rows) == 0 {
			inst.renderIntro(&v)
			continue
		}
		inst.renderDock(&v)
	}
}

// renderSetup is the first two steps: a window, and a grant over it.
func (inst *App) renderSetup(v *view) {
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(setupRowHeight)
		caption("App")
		inst.renderAppChoice()
		if inst.button("open", "Open a window", tipOpen, c.ButtonKindSecondary, whyUnless(inst.bus != nil, whyNoBus)) {
			inst.openWindow(app.AppIdT(inst.openApp))
		}
		c.Separator().Vertical().Send()
		caption("Window")
		c.TextEdit(inst.ids.PrepareStr("window-key"), inst.windowKey, false).DesiredWidth(60).HintText("key").AccessibleName("Window key").SendRespVal(&inst.windowKey)
		if v.display != "" && inst.windowKey == strconv.FormatUint(v.granted, 10) {
			c.Label(v.display).Truncate().Send()
		}
	}
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(setupRowHeight)
		caption("May also reach")
		for range c.HoverText(tipDestinations).KeepIter() {
			c.TextEdit(inst.ids.PrepareStr("destinations"), inst.destinations, false).DesiredWidth(260).
				HintText("keelson:apps, clickhouse:localhost:8123").AccessibleName("Destinations").SendRespVal(&inst.destinations)
		}
		if v.phase == phaseGranted {
			if inst.button("stop", "Stop the task", tipStop, c.ButtonKindSecondary, "") {
				inst.stop()
			}
			c.Label("grant " + v.grant.Task).Truncate().Send()
			continue
		}
		why := inst.whyNoRequest(v)
		kind := c.ButtonKindSecondary
		if why == "" {
			kind = c.ButtonKindPrimary
		}
		if inst.button("grant", "Request grant", tipGrant, kind, why) {
			inst.requestGrant()
		}
		if why != "" {
			c.Label(why).Truncate().Send()
		}
	}
}

// callableApps are the apps a window can be opened of to call: those that
// declare operations, without the ones minted from documents, which offer
// what the app they are drawn by offers.
func callableApps() (out []app.Manifest) {
	for _, m := range app.AllManifests() {
		switch m.Kind {
		case app.KindApplet, app.KindChatlet, app.KindDashboardlet, app.KindNotebooklet, app.KindWorkstatelet:
			continue
		}
		if m.Operations != nil && m.Surface == app.SurfaceWindowed {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b app.Manifest) int { return strings.Compare(a.Display, b.Display) })
	return
}

func displayOf(id app.AppIdT) string {
	if m, ok := app.LookupManifest(id); ok {
		return m.Display
	}
	return string(id)
}

func (inst *App) renderAppChoice() {
	for range c.HoverText(tipApp).KeepIter() {
		for range c.ComboBox(inst.ids.PrepareStr("app"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(displayOf(app.AppIdT(inst.openApp))).Keep()).Width(170).KeepIter() {
			for range c.IdScope(inst.ids.PrepareStr("app-items")) {
				for _, m := range inst.apps {
					if c.Button(inst.ids.PrepareStr(string(m.Id)), c.Atoms().Text(m.Display).Keep()).Selected(string(m.Id) == inst.openApp).HoverText(m.Summary).
						SendResp().HasPrimaryClicked() {
						inst.openApp = string(m.Id)
					}
				}
			}
		}
	}
}

// renderIntro says what the window is for and what comes next, until there
// is a grant to work under.
func (inst *App) renderIntro(v *view) {
	c.AddSpace(styletokens.PaddingDefault(styletokens.ActiveDensity()))
	c.Label("Call another window's operations by hand, as an agent would, and read what comes back.").Wrap().Send()
	c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
	for _, s := range []string{
		"1. Open a window of an app, or give the key of one that is open.",
		"2. Request a grant over it. You approve it yourself, under Your turn in the desktop's menu bar.",
		"3. Pick one of its operations, fill in the arguments and call it.",
	} {
		c.Label(s).Wrap().Send()
	}
	c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
	if _, ok := inst.instance(); ok || v.phase == phaseAsking {
		return
	}
	for range c.Horizontal().KeepIter() {
		if inst.button("open-demo", "Open operations demo", tipDemo, c.ButtonKindPrimary, whyUnless(inst.bus != nil, whyNoBus)) {
			inst.openWindow(opsdemo.AppId)
		}
		c.Label("A small window made for trying this").Selectable(false).Send()
	}
}

func whyUnless(ok bool, why string) string {
	if ok {
		return ""
	}
	return why
}

func (inst *App) renderDock(v *view) {
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		root := dock.InitRoot(tabCall)
		left := dock.Split(root, c.DockLeft, 0.34, tabOperations)
		dock.Split(left, c.DockBelow, 0.55, tabCalls)
		dock.Split(root, c.DockBelow, 0.52, tabResult)
		operations, calls := "Operations", "Calls"
		if n := len(v.ops); n > 0 {
			operations += " (" + strconv.Itoa(n) + ")"
		}
		if n := len(v.rows); n > 0 {
			calls += " (" + strconv.Itoa(n) + ")"
		}
		for range dock.TabNoScroll(tabOperations, operations) {
			inst.renderOperations(v)
		}
		for range dock.Tab(tabCall, "Next call") {
			inst.renderCall(v)
		}
		for range dock.TabNoScroll(tabCalls, calls) {
			inst.renderCalls(v)
		}
		for range dock.Tab(tabResult, "Result") {
			inst.renderResult(v)
		}
	}
}

// operationTable is the list of operations as a grid (D1).
type operationTable struct {
	rec  arrow.RecordBatch
	gen  uint64
	sort recordtable.SortState
	grid recordtable.State
}

// effectOf says what a call does: a command's effect, and for what changes
// nothing how it reads.
func effectOf(o agent.Operation) string {
	if o.Class != app.OperationClassCommand.String() {
		return o.Class
	}
	return o.Effect
}

func (inst *App) renderOperations(v *view) {
	if len(v.ops) == 0 {
		switch {
		case v.phase != phaseGranted:
			c.Label("What the window offers is listed here once there is a grant over it.").Wrap().Send()
		case v.app == "":
			c.Label("Asking what the window offers…").Wrap().Send()
		default:
			c.Label(v.display + " offers no operations to agents.").Wrap().Send()
		}
		return
	}
	t := &inst.opsList
	if t.rec == nil || t.gen != v.catGen {
		if t.rec != nil {
			t.rec.Release()
		}
		cells := make([][]string, 0, len(v.ops))
		for _, o := range v.ops {
			cells = append(cells, []string{o.Name, effectOf(o)})
		}
		t.rec, t.gen = recordtable.StringRecord([]string{"operation", "effect"}, cells), v.catGen
	}
	selected := int64(slices.IndexFunc(v.ops, func(o agent.Operation) bool { return o.Name == strings.TrimSpace(inst.op) }))
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "operations", Record: t.rec, NoRowNumbers: true,
		Columns: []recordtable.Column{
			{Arrow: 0, Header: "operation", Width: 160, Cell: func(r int64) recordtable.Cell {
				return recordtable.Cell{Text: v.ops[r].Name, LeftAlign: true, Hover: v.ops[r].Summary}
			}},
			{Arrow: 1, Header: "effect", Width: 80, Hover: "What a call does: query and external_read read; the others change the view or the document, runs something, or writes outside the app (consequential)."},
		},
		Sort: &t.sort, Order: t.sort.OrderFor(t.rec, t.rec.NumRows()),
		Selected: selected, HasSelection: selected >= 0, State: &t.grid,
	})
	t.sort.Apply(res)
	if res.Clicked >= 0 && res.Clicked < int64(len(v.ops)) {
		inst.pick(v.ops[res.Clicked].Name)
	}
}

// pick takes an operation from the list; its arguments are filled in when
// its schema is here.
func (inst *App) pick(name string) {
	inst.op, inst.args = name, "{}"
	sm := c.CurrentApplicationState.StateManager
	sm.OverrideDatabindingSPtr(&inst.op)
	sm.OverrideDatabindingSPtr(&inst.args)
	inst.mu.Lock()
	inst.picked = name
	inst.mu.Unlock()
}

// renderCall is the call being written.
func (inst *App) renderCall(v *view) {
	op, known := v.operation(strings.TrimSpace(inst.op))
	if known {
		inst.readSchema(op.Name)
	}
	// Both fields give way in a narrow pane. Measured before the first row,
	// which could widen the pane.
	opWidth, width := operationWidth, argsWidth
	if pane, _, ok := c.CapturePaneSize(inst.ids.PrepareStr("args-pane").Derive()); ok {
		opWidth = min(opWidth, max(operationMinWidth, pane-operationBeside))
		width = min(width, pane)
	}
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(setupRowHeight)
		caption("Operation")
		c.TextEdit(inst.ids.PrepareStr("op"), inst.op, false).DesiredWidth(opWidth).HintText("name").AccessibleName("Operation").SendRespVal(&inst.op)
		if known {
			tone := badge.ToneNeutral
			if op.Effect == app.OperationEffectConsequential.String() {
				tone = badge.ToneWarning
			}
			badge.New(inst.ids.PrepareStr("effect"), effectOf(op)).Tone(tone).Variant(badge.VariantSoft).Send()
		}
	}
	switch {
	case known:
		c.Label(op.Summary).Wrap().Send()
	case len(v.ops) > 0:
		c.Label(v.display + " lists no operation of this name; the host will refuse the call.").Wrap().Send()
	}
	c.TextEdit(inst.ids.PrepareStr("args"), inst.args, true).CodeEditor().DesiredRows(3).DesiredWidth(width).HintText("arguments as JSON").AccessibleName("Arguments").SendRespVal(&inst.args)
	why := inst.whyNoCall(v)
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(setupRowHeight)
		if inst.button("call", "Call", tipCall, c.ButtonKindPrimary, why) {
			inst.call()
		}
		if inst.button("turn", "Start a turn", tipTurn, c.ButtonKindSecondary, whyUnless(v.grant.Handle != "", whyNoGrant)) {
			inst.turn()
		}
	}
	if why != "" {
		c.Label(why).Wrap().Send()
	}
	if !known || v.schema == "" {
		return
	}
	lines := argumentLines(v.schema)
	if len(lines) == 0 {
		c.Label("It takes no arguments.").Send()
		return
	}
	for _, l := range lines {
		c.Label(l).Wrap().Send()
	}
}

// callTable is the log as a grid (D1), rebuilt when the log moves.
// fit counts the frames left on which the columns are fitted: the host asks
// for a row that is new one frame after it has heard of it, so a single fit
// would miss the last.
type callTable struct {
	rec  arrow.RecordBatch
	gen  uint64
	fit  int
	grid recordtable.State
}

func (inst *App) renderCalls(v *view) {
	if len(v.rows) == 0 {
		c.Label("The calls you make are listed here, the newest first.").Wrap().Send()
		return
	}
	t := &inst.calls
	if t.rec == nil || t.gen != v.logGen {
		t.fit = 3
		if t.rec != nil {
			t.rec.Release()
		}
		cells := make([][]string, 0, len(v.rows))
		for _, r := range v.rows {
			cells = append(cells, []string{r.key, r.op, r.phase, r.reason})
		}
		t.rec, t.gen = recordtable.StringRecord([]string{"call", "operation", "outcome", "reason"}, cells), v.logGen
	}
	refit := t.fit > 0
	if refit {
		t.fit--
		c.RequestRepaint()
	}
	text := func(col func(r *row) string) func(int64) recordtable.Cell {
		return func(i int64) recordtable.Cell { return recordtable.Cell{Text: col(&v.rows[i]), LeftAlign: true} }
	}
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "calls", Record: t.rec, NoRowNumbers: true, Refit: refit,
		Columns: []recordtable.Column{
			{Arrow: 0, Header: "call", Width: 48, NoSort: true, Hover: "k, a call or a capture; t, a turn.", Cell: text(func(r *row) string { return r.key })},
			{Arrow: 1, Header: "operation", Width: 130, NoSort: true, Cell: text(func(r *row) string { return r.op })},
			{Arrow: 2, Header: "outcome", Width: 90, NoSort: true, Cell: func(i int64) (cell recordtable.Cell) {
				cell = recordtable.Cell{Text: v.rows[i].phase, LeftAlign: true}
				cell.Tone, cell.Toned = outcomeTone(cell.Text)
				return
			}},
			{Arrow: 3, Header: "reason", Width: 200, NoSort: true, Cell: func(i int64) recordtable.Cell {
				return recordtable.Cell{Text: v.rows[i].reason, LeftAlign: true, Hover: v.rows[i].reason}
			}},
		},
		Selected: inst.shownRow(v), HasSelection: true, State: &t.grid,
	})
	if res.Clicked >= 0 && res.Clicked < int64(len(v.refs)) {
		inst.sel = v.refs[res.Clicked]
		if res.Clicked == 0 {
			// The newest: what lands next is shown too.
			inst.sel = nil
		}
	}
}

// outcomeTone colours the outcomes a person looks for: what went through
// and what did not. What still waits has no colour.
func outcomeTone(phase string) (tone color.Color, ok bool) {
	var def styletokens.RGBA8
	switch phase {
	case opwire.PhaseCompleted.String(), opwire.PhaseRendered.String():
		def = styletokens.SuccessDefault
	case opwire.PhaseConflict.String(), opwire.PhaseStale.String(), opwire.PhaseExpired.String(), opwire.PhaseCancelled.String():
		def = styletokens.WarningDefault
	case opwire.PhaseDenied.String(), opwire.PhaseRefused.String(), opwire.PhaseRejected.String(), opwire.PhaseFailed.String(), phaseError:
		def = styletokens.ErrorDefault
	default:
		return
	}
	return color.Hex(def.AsHex()), true
}

// shownRow is the log's row whose result is shown: the one chosen, or the
// newest.
func (inst *App) shownRow(v *view) int64 {
	return int64(max(slices.Index(v.refs, inst.sel), 0))
}

func (inst *App) renderResult(v *view) {
	if len(v.rows) == 0 {
		c.Label("What a call returns is shown here.").Wrap().Send()
		return
	}
	r := v.rows[inst.shownRow(v)]
	c.LabelAtoms(c.Atoms().BeginRichText(r.key + "  " + r.op + ": " + r.phase).Strong().End().Keep()).Wrap().Send()
	if r.reason != "" {
		c.Label(r.reason).Wrap().Send()
	}
	if r.from != "" {
		// How a coordinator shows its model untrusted content: delimited and
		// attributed, as data (ADR-0269 §SD7).
		c.Label("untrusted, from " + r.from).Wrap().Send()
	}
	if r.result != "" {
		c.LabelAtoms(c.Atoms().BeginRichText(r.result).Monospace().End().Keep()).Wrap().Selectable(true).Send()
	}
}

func (inst *App) renderStatusRow(v *view) {
	for range c.Horizontal().KeepIter() {
		if inst.phaseChip != nil {
			inst.phaseChip.Opts.Provenance = inspector.Provenance{Subject: "app.agentconsole.grant.phase", SourceApp: string(AppId)}
			inst.phaseChip.Opts.ChipTooltip = tipPhase
			inst.phaseChip.Render()
		}
		if v.inflight > 0 {
			c.Label("waiting on " + counted(v.inflight, "request", "requests")).Send()
		}
		r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: inst.problems.Snapshot(), State: &inst.problemsChip,
			Note: v.note, NoteAt: v.noteAt})
		if r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
}

func (inst *App) mountPhase() {
	inst.phaseMachine = newPhaseMachine()
	inst.phaseChip = fsmview.New(inst.ids, "grant-phase", inst.phaseMachine, fsmview.Options[phaseE]{
		Title: "Grant", Tethered: true, BadgeTone: phaseTone, AutoAnchor: true,
	})
}

// mirrorPhase moves the machine to the phase this frame observed. A request
// answered between two frames skips asking, which is the declared path taken
// unwatched.
func (inst *App) mirrorPhase(obs phaseE) {
	m := inst.phaseMachine
	if m == nil || m.Current() == obs || m.Mirror(obs) {
		return
	}
	inst.log.Debug().Stringer("to", obs).Msg("agentconsole: the grant phase skipped a state no frame sampled")
}

// readCatalog asks what the granted window's app offers.
func (inst *App) readCatalog(ctx context.Context, handle string, key uint64) {
	insts, err := inst.cli.List(ctx, handle)
	inst.problems.Check(sourceCatalog, err, problems.Problem{Code: "list_failed", Message: "The task's windows were not listed, so the operations are not known."})
	if err != nil {
		return
	}
	i := slices.IndexFunc(insts, func(i agent.Instance) bool { return i.Instance == key })
	if i < 0 {
		return
	}
	cat := catalog{app: insts[i].App, display: displayOf(app.AppIdT(insts[i].App)), schemas: map[string]string{}, asked: map[string]bool{}}
	apps, err := inst.cli.Describe(ctx, agent.DescribeRequest{App: cat.app})
	inst.problems.Check(sourceCatalog, err, problems.Problem{Code: "describe_failed", Message: "The host did not describe the window's app."})
	if err != nil {
		return
	}
	for _, a := range apps {
		if a.App == cat.app {
			cat.ops = a.Operations
		}
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.grant.Handle != handle {
		// The task ended, or another took its place, meanwhile.
		return
	}
	inst.catGen++
	cat.gen = inst.catGen
	inst.cat = cat
}

// readSchema asks for an operation's arguments, once per catalog read: the
// host gives schemas for a named operation only.
func (inst *App) readSchema(name string) {
	inst.mu.Lock()
	gen, appId := inst.cat.gen, inst.cat.app
	if inst.cat.asked == nil || inst.cat.asked[name] {
		inst.mu.Unlock()
		return
	}
	inst.cat.asked[name] = true
	inst.mu.Unlock()
	inst.spawn(func(ctx context.Context) {
		apps, err := inst.cli.Describe(ctx, agent.DescribeRequest{App: appId, Operation: name})
		inst.problems.Check(sourceCatalog, err, problems.Problem{Code: "describe_failed", Message: "The host did not describe " + name + "."})
		if err != nil {
			return
		}
		inst.mu.Lock()
		defer inst.mu.Unlock()
		if inst.cat.gen != gen {
			return
		}
		for _, a := range apps {
			for _, o := range a.Operations {
				if a.App == appId && o.Name == name {
					inst.cat.schemas[name] = o.ArgsSchema
				}
			}
		}
	})
}
