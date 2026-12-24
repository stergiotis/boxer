package watchbill

import (
	"fmt"
	"slices"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

const (
	seqChip = 0x100
	// rowHeight is a framed button's height, on whose middle line the
	// labels and chips beside it stand.
	rowHeight = 30
	// kindWidth is the kind field's width, so what follows it stays
	// in a narrow window.
	kindWidth = 220
	// filtersOneRow is the width the filters need on one row. The row does
	// not wrap by itself: a greyed or hinted control sits in a scope of its
	// own, which egui squeezes into what is left rather than moving down.
	filtersOneRow = 1130
)

const (
	tipRefresh = "Read the jobs, the trail and the workers now"
	tipAuto    = "Read again every two seconds, and whenever a worker announces a change"
	tipClear   = "Show the jobs of every state and kind"
	tipKind    = "Patterns separated by spaces; a job is shown when its kind matches all of them. Upper and lower case are the same."
	whyNoClear = "No filter is set."
	noteNoFull = "A pattern that is not a valid regular expression matches literally."
)

func (inst *App) render() {
	snap := inst.snapshot()
	jobs := inst.visibleJobs(snap.jobs)
	if snap.inflight > 0 {
		// The answer lands between frames; without this a host that draws on
		// input would show it at the next input (W7).
		c.RequestRepaint()
	}
	// The body probe goes first, before any panel takes its share: it is
	// the width the split is kept against.
	bodyW, _, bodyOK := c.CapturePaneSize(c.ProbeSeq(string(manifest.Id), "body"))
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).Resizable(false).KeepIter() {
		inst.renderStatusRow(snap, len(jobs))
	}
	for range c.PanelTopInside(inst.ids.PrepareStr("top")).Resizable(false).KeepIter() {
		inst.renderFilters(bodyOK && bodyW < filtersOneRow)
	}
	// The list panel's own probe reports what the panel gave it last frame;
	// the split state tells a drag from a window resize by the body probe.
	obs, obsOK := c.CurrentApplicationState.StateManager.GetUiRect(c.ProbeSeq(string(manifest.Id), "list"))
	inst.mu.Lock()
	exact, width := inst.split.frame(bodyW, bodyOK, obs.MaxX-obs.MinX, obsOK)
	inst.mu.Unlock()
	panel := c.PanelLeftInside(inst.ids.PrepareStr("list")).Resizable(true)
	if exact {
		panel = panel.ExactSize(width)
	} else {
		panel = panel.DefaultSize(width)
	}
	if bodyOK {
		// A drag stops where the kept width is clamped, so the job pane keeps
		// the room its tabs and its trail need.
		panel = panel.MaxSize(clampSplit(bodyW, bodyW))
	}
	for range panel.KeepIter() {
		c.CaptureUiAvailableRect(c.ProbeSeq(string(manifest.Id), "list"))
		// A panel takes the width of what it holds; without this a line of
		// text in place of the grid would shrink it, and the split would
		// take that for a drag and keep it.
		c.UiSetMinWidthAvailable()
		inst.renderList(snap, jobs)
	}
	for range c.PanelCentralInside().KeepIter() {
		inst.renderDetail(snap)
	}
}

// button draws a command, greyed with its reason in the hover where why says
// it does not apply. One that applies stands in the row itself: a row that
// wraps moves a button to the next line, but not a scope around one, whose
// label would be broken to the room left.
func (inst *App) button(key, label, tip string, kind c.ButtonKindE, why string) bool {
	draw := func(tip string) bool {
		return c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(kind).ReserveFrame().Extend().HoverText(tip).SendResp().HasPrimaryClicked()
	}
	if why == "" {
		return draw(tip)
	}
	for range c.EnabledUi(false).KeepIter() {
		draw(why)
	}
	return false
}

// whyNoClearing is why the filters cannot be cleared, "" when they can.
func (inst *App) whyNoClearing() (why string) {
	if len(inst.filters.stateList()) == 0 && inst.filters.kind == "" {
		return whyNoClear
	}
	return
}

// setStates shows only the jobs in states, through the catalog like every
// gesture (A3).
func (inst *App) setStates(states []string) {
	gesture(inst, opSetFilter, SetFiltersArgs{States: states, Kind: inst.filters.kind}, func() { inst.setFilters(states, inst.filters.kind) })
}

// clear drops the state chips and the kind text at once. The field is told
// its binding changed under it either way: the handler may run after the
// field was drawn.
func (inst *App) clear() {
	gesture(inst, opSetFilter, SetFiltersArgs{}, inst.clearFilters)
	c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&inst.kindDraft)
}

func (inst *App) renderFilters(twoRows bool) {
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		c.Label("State").Selectable(false).Send()
		for i, s := range watchbillstore.AllStates {
			on := inst.filters.states[s]
			variant := badge.VariantOutline
			if on {
				variant = badge.VariantSolid
			}
			if badge.New(inst.ids.PrepareSeq(seqChip+uint64(i)), s).Tone(toneOf(s)).Variant(variant).Size(badge.SizeSm).Selected(on).Tooltip(meaningOf(s)).SendResp().HasPrimaryClicked() {
				toggled := inst.filters.stateList()
				if i := slices.Index(toggled, s); i >= 0 {
					toggled = slices.Delete(toggled, i, i+1)
				} else {
					toggled = append(toggled, s)
				}
				inst.setStates(toggled)
			}
		}
		if !twoRows {
			c.AddSpace(styletokens.PaddingInner(inst.density))
			inst.renderKindAndReading()
		}
	}
	if twoRows {
		for range c.Horizontal().KeepIter() {
			c.UiSetMinHeight(rowHeight)
			inst.renderKindAndReading()
		}
	}
	if inst.kindLiteral() {
		c.Label(noteNoFull).Wrap().Send()
	}
}

// renderKindAndReading is the rest of the filters: the kind field, Clear, and
// how the list is kept current.
func (inst *App) renderKindAndReading() {
	c.Label("Kind").Selectable(false).Send()
	// The kind box is a regex battery (F1): regexedit paints one
	// pattern per whitespace-separated token.
	inst.kindH = widgethandle.Make(inst.ids.PrepareStr("kind").Derive())
	for range c.HoverText(tipKind).KeepIter() {
		if inst.kindHl.TextEdit(inst.ids.PrepareStr("kind"), inst.kindDraft, false, regexedit.ModeTokens).DesiredWidth(kindWidth).
			HintText("Filter (regex, space = AND)").AccessibleName("Kind").SendRespVal(&inst.kindDraft).HasChanged() {
			inst.filters.kind = inst.kindDraft
		}
	}
	if inst.button("clear", "Clear filters", tipClear, c.ButtonKindGhost, inst.whyNoClearing()) {
		inst.clear()
	}
	c.AddSpace(styletokens.PaddingInner(inst.density))
	if inst.button("refresh", "Refresh", tipRefresh, c.ButtonKindGhost, "") {
		inst.markDirty()
	}
	for range c.HoverText(tipAuto).KeepIter() {
		c.Checkbox(inst.ids.PrepareStr("auto"), inst.autoDraft, "Auto-refresh").SendRespVal(&inst.autoDraft)
	}
	inst.mu.Lock()
	inst.autoRefresh = inst.autoDraft
	inst.mu.Unlock()
}

// renderStatusRow is the window's instrument panel (L7): what is listed and
// how old it is, who is alive to run it, and what went wrong or was done
// last, which takes the rest of the row.
func (inst *App) renderStatusRow(snap snapshot, shown int) {
	for range c.Horizontal().KeepIter() {
		c.Label(listedText(shown, len(snap.jobs), snap.refreshed, time.Now())).Selectable(false).Send()
		if snap.reads && !snap.refreshed.IsZero() {
			c.Separator().Vertical().Send()
			if n := aliveCount(&snap.workers); n == 0 {
				badge.New(inst.ids.PrepareStr("no-worker"), "no worker alive").Tone(badge.ToneWarning).Variant(badge.VariantSoft).Size(badge.SizeSm).
					Tooltip("Queued jobs wait until a process that runs their kind is started").Send()
			} else {
				c.Label(counted(n, "worker", "workers") + " alive").Selectable(false).Send()
			}
		}
		if snap.inflight > 0 {
			c.Label("waiting on " + counted(snap.inflight, "request", "requests")).Selectable(false).Send()
		}
		found := inst.problems.Snapshot()
		if snap.lastNote != "" || !found.Empty() {
			c.Separator().Vertical().Send()
		}
		pr := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: found, State: &inst.problemsChip,
			Note: snap.lastNote, NoteAt: snap.lastNoteAt})
		if pr.Dismiss != 0 {
			inst.problems.Dismiss(pr.Dismiss)
		}
	}
}

// listedText counts what the list shows of what was read, and says so when
// the read stopped at its bound.
func listedText(shown, held int, read, now time.Time) (s string) {
	if read.IsZero() {
		return "No list read so far"
	}
	s = fmt.Sprintf("%d of %s shown", shown, counted(held, "job", "jobs"))
	if held >= listLimit {
		s += fmt.Sprintf(" (only the newest %d are read)", listLimit)
	}
	return s + ", read " + humanfmt.Away(read, now)
}

func toneOf(state string) (tone badge.ToneE) {
	switch state {
	case watchbillstore.StateQueued:
		return badge.ToneInfo
	case watchbillstore.StateRunning:
		return badge.TonePrimary
	case watchbillstore.StateSucceeded:
		return badge.ToneSuccess
	case watchbillstore.StateFailed, watchbillstore.StateCancel:
		return badge.ToneWarning
	case watchbillstore.StateDiscarded, watchbillstore.StateAbandoned:
		return badge.ToneError
	default:
		return badge.ToneNeutral
	}
}

// mirror sets the job machine to job's state.
func (inst *App) mirror(job watchbillstore.Job) {
	inst.machine.Mirror(job.State)
	inst.mirrored = job.ID
}
