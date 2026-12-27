package appcenter

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/dockfront"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

// The window is one dock with the two tabs (ADR-0348 §SD1) over a status
// row. Which tab is in front is the window's view, which the poller reads
// for and an agent may set, so the dock only shows it (package dockfront).

const (
	// rowHeight is a framed button's height, on whose middle line the
	// labels beside it stand.
	rowHeight = 30
	// viewTabBase plus a viewE is a tab's id in the window's dock.
	viewTabBase uint64 = 0x100
	filterHint         = "Filter (regex, space = AND)"
	noteLiteral        = "A pattern that is not a valid regular expression matches literally."
	// srcCpu is the problem board's source for Measure CPU.
	srcCpu = "cpu"
)

// battery is a filter's compiled patterns, compiled when its text moves.
type battery struct {
	text string
	b    search.Battery
}

func (inst *battery) of(text string) *search.Battery {
	if text = strings.TrimSpace(text); text != inst.text {
		inst.text, inst.b = text, search.ParseQuery(text)
	}
	return &inst.b
}

// literal says a pattern did not compile and matches literally.
func (inst *battery) literal() bool {
	for i := range inst.b.Patterns {
		if inst.b.Patterns[i].Literal {
			return true
		}
	}
	return false
}

// say puts an outcome in the status row.
func (inst *App) say(note string) { inst.note, inst.noteAt = note, time.Now() }

// takeOutcomes moves what ended off the frame to the status row and the
// problem board.
func (inst *App) takeOutcomes() {
	inst.mu.Lock()
	out := inst.snap.opened
	inst.snap.opened = openOutcome{}
	inst.mu.Unlock()
	switch {
	case out.failed != nil:
		inst.problems.Report("open", *out.failed)
	case out.said != "":
		inst.say(out.said)
	}
	inst.takeServiceOutcome()
	var failed []problems.Problem
	if s := inst.cpu.job.Snapshot(); s.State == bgjob.StateFailed && s.Err != nil {
		failed = append(failed, problems.Problem{Code: "measure_failed", Severity: problems.SeverityWarning, Cause: s.Err,
			Message: "The CPU could not be measured; Measure CPU tries again."})
	}
	if m := inst.cpu.last; m != nil && m.publishErr != "" {
		failed = append(failed, problems.Problem{Code: "profile_unpublished", Severity: problems.SeverityWarning, Message: "The CPU profile cannot be opened in play: it could not be published. " + m.publishErr})
	}
	inst.problems.Set(srcCpu, failed...)
}

func (inst *App) render() {
	snap := inst.snapshot()
	probes := dockfront.Probes{Scope: "appcenter-" + strconv.FormatUint(inst.selfKey, 10)}
	if v, ok := inst.follow.Step(uint8(inst.view), probes.Drawn(viewTabBase, int(viewCount))); ok {
		inst.setViewGesture(viewE(v))
	}
	for range c.PanelBottomInside(inst.ids.PrepareStr("status")).Resizable(false).KeepIter() {
		inst.renderStatus(&snap)
	}
	for range c.PanelCentralInside().KeepIter() {
		for dock := range c.DockArea(inst.ids.PrepareStr("views")) {
			dock.InitRoot(viewTabBase+uint64(viewRunning), viewTabBase+uint64(viewApps), viewTabBase+uint64(viewTogether))
			if inst.follow.Raising() {
				dock.ActivateTab(viewTabBase + uint64(inst.view))
				c.RequestRepaint()
			}
			for range dock.TabNoScroll(viewTabBase+uint64(viewRunning), "Running") {
				probes.Mark(viewTabBase + uint64(viewRunning))
				if inst.view == viewRunning {
					inst.renderRunningTab(&snap)
				} else {
					// Seen on the frame of the click alone; the body follows.
					c.RequestRepaint()
				}
			}
			for range dock.TabNoScroll(viewTabBase+uint64(viewApps), "Apps") {
				probes.Mark(viewTabBase + uint64(viewApps))
				if inst.view == viewApps {
					inst.renderAppsTab(&snap)
				} else {
					c.RequestRepaint()
				}
			}
			for range dock.TabNoScroll(viewTabBase+uint64(viewTogether), "Used together") {
				probes.Mark(viewTabBase + uint64(viewTogether))
				if inst.view == viewTogether {
					inst.renderTogetherTab(&snap)
				} else {
					c.RequestRepaint()
				}
			}
		}
	}
}

// button draws a command, greyed with its reason in the hover where why says
// it does not apply. One that applies stands in the row itself: a row that
// wraps moves a button to the next line, but not a scope around one, whose
// label would be broken to the room left.
func (inst *App) button(key, label, tip string, kind c.ButtonKindE, why string) bool {
	draw := func(tip string) bool {
		return c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(kind).ReserveFrame().Extend().HoverText(tip).
			SendResp().HasPrimaryClicked()
	}
	if why == "" {
		return draw(tip)
	}
	for range c.EnabledUi(false).KeepIter() {
		draw(why)
	}
	return false
}

// filterField draws one of the two filters. Typing commits per keystroke
// inside the frame (ADR-0345 §SD3).
func (inst *App) filterField(key string, name string, tip string, hl *regexedit.Cache, text *string, width float32) {
	for range c.HoverText(tip).KeepIter() {
		hl.TextEdit(inst.ids.PrepareStr(key), *text, false, regexedit.ModeTokens).DesiredWidth(width).
			HintText(filterHint).AccessibleName(name).SendRespVal(text)
	}
}

// clearFilter empties the shown tab's filter; the field is told its text
// changed under it.
func (inst *App) clearFilter() {
	text := &inst.filter
	if inst.view == viewRunning {
		text = &inst.runFilter
	}
	*text = ""
	c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(text)
}

// renderStatus is the window's instrument panel (L7): what the shown tab
// lists and how old it is, and what went wrong or was done last, which takes
// the rest of the row.
func (inst *App) renderStatus(snap *snapshot) {
	for range c.Horizontal().KeepIter() {
		c.Label(inst.statusText(snap, time.Now())).Selectable(false).Send()
		if v := &snap.running.view; inst.view == viewRunning && v.loopP50Us > 0 {
			c.Separator().Vertical().Send()
			for range c.HoverText("The middle value of the recent times from one frame of this desktop to the next").KeepIter() {
				c.Label("a frame every " + fmtUs(v.loopP50Us)).Selectable(false).Send()
			}
		}
		found := inst.problems.Snapshot()
		if inst.note != "" || !found.Empty() {
			c.Separator().Vertical().Send()
		}
		pr := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: found, State: &inst.problemsChip,
			Note: inst.note, NoteAt: inst.noteAt})
		if pr.Dismiss != 0 {
			inst.problems.Dismiss(pr.Dismiss)
		}
	}
}

func (inst *App) statusText(snap *snapshot, now time.Time) string {
	switch {
	case !snap.reads && inst.reader == nil:
		return "Nothing read"
	case inst.view == viewRunning:
		return shownText(len(inst.running.windowsShown), len(snap.running.view.rows), "window", "windows", snap.running.read, now)
	case inst.view == viewTogether && snap.pairs.read.IsZero():
		return "Reading the apps used together…"
	case inst.view == viewTogether:
		return "The last 30 days, read " + humanfmt.Away(snap.pairs.read, now)
	}
	if snap.global.read.IsZero() {
		return "Reading the apps…"
	}
	s := fmt.Sprintf("%d of %s shown", len(inst.listedApps(snap)), countOf(len(snap.global.apps.cols.Id), "app", "apps"))
	if p := &snap.page; inst.selected != "" && p.appId == inst.selected && !p.read.IsZero() {
		s += ", page read " + humanfmt.Away(p.read, now)
	}
	return s
}

// notReady says why a list shows nothing, "" when it has rows to draw. The
// three causes are apart (ADR-0260 §SD3): not read, not served or refused,
// and empty. What failed is on the problem board besides.
func notReady(state lensStateE, note string, rows int, empty string) string {
	switch {
	case state == lensStateUnread:
		return "Reading…"
	case state == lensStateRefused && unserved(note):
		return "This host does not serve it."
	case state == lensStateRefused:
		return "The runtime refused the read: " + note
	case state == lensStateFailed && rows == 0:
		return "It could not be read; the next read tries again."
	case rows == 0:
		return empty
	}
	return ""
}

// fmtPct is a share of one core.
func fmtPct(pct float64) string { return fmt.Sprintf("%.1f%%", pct) }

// fields draws captions and values, leaving out what is empty.
func (inst *App) fields(key string, rows [][2]string) {
	for range c.Grid(inst.ids.PrepareStr(key)).NumColumns(2).KeepIter() {
		for _, r := range rows {
			if r[1] != "" {
				c.LabelAtoms(c.Atoms().BeginRichText(r[0]).Weak().End().Keep()).Selectable(false).Send()
				c.Label(r[1]).Wrap().Send()
				c.EndRow()
			}
		}
	}
}
