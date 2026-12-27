package appcenter

import (
	"fmt"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
)

// What the window says about an open window, a service and an app, apart
// from how it is drawn. Each function takes the clock, so a test can hold it
// still.

// slowFrameText is the slow-window line as the texts name it.
var slowFrameText = humanfmt.Span(windowhost.SlowFrame)

const (
	whyNoSelection   = "Nothing is selected in the list."
	whyNotWindow     = "A service is selected, not a window."
	whyNotService    = "A window is selected, not a service."
	whyNoHost        = "This host does not let the app center close or pause windows."
	whyNoServiceHost = "This host does not let the app center start or stop services."
	whySelf          = "This is the app center's own window; pause it from its Window menu."
	whyClosing       = "It is closing."
	whyGone          = "It is no longer in the list."
	whyBusy          = "Another change of it is under way."
)

// windowStanding is what an open window is doing to the rest, in a
// sentence.
func windowStanding(r *runningRow, cx *cellCtx) string {
	switch {
	case cx.closing[r.key]:
		return "It is closing: what it keeps is saved and its work is being ended."
	case cx.paused(r):
		since := ""
		if a := ageOf(r.pausedSince, cx.now); a != "" {
			since = " for " + a
		}
		return "Paused" + since + ". The host does not draw it and it takes no commands; it keeps everything it holds."
	case !r.sampled:
		return "It has not been drawn so far."
	case r.p95Us >= slowFrameUs:
		return "Slow: one in twenty of its frames takes " + fmtUs(r.p95Us) + " or more, past the " + slowFrameText +
			" where the host warns. Every other window waits while it is drawn."
	}
	return "Not slow: drawing it typically takes " + fmtUs(r.p50Us) + ", and one frame in twenty " + fmtUs(r.p95Us) + " or more."
}

// loopShare is a window's typical frame as a share of the time from one
// frame of the desktop to the next; "" while either is unread.
func loopShare(r *runningRow, loopP50Us int64) string {
	if !r.sampled || loopP50Us <= 0 {
		return ""
	}
	return fmt.Sprintf("%.0f%% of %s", 100*float64(r.p50Us)/float64(loopP50Us), fmtUs(loopP50Us))
}

// serviceStanding is where a service stands and why, in a sentence.
func serviceStanding(r *serviceRow, v *runningView, now time.Time) string {
	at := func(rfc string, before string) string {
		if a := ageOf(rfc, now); a != "" {
			return before + a
		}
		return ""
	}
	switch {
	case r.state == svcStarting:
		return "Starting."
	case r.state == svcStopping:
		return "Stopping: its work is being ended."
	case r.state == svcPaused:
		return "Paused" + at(r.pausedSince, " for ") + ". It keeps what it holds and does no work until it is resumed."
	case r.state == svcRunning:
		s := "Running" + at(r.startedAt, " for ")
		if len(r.claims) == 0 {
			if in := untilOf(r.lingerUntil, now); in != "" {
				return s + ". Nothing needs it any more; the host stops it in " + in + "."
			}
			return s + ". Nothing needs it any more; the host is stopping it."
		}
		return s + ": " + claimsText(r, v, &cellCtx{now: now}) + "."
	case r.denied:
		return "This host is set not to run it, so it cannot be started from here."
	case r.state == svcFailed:
		return "The last run failed" + at(r.stoppedAt, " after ending ") + "."
	case r.runs == 0:
		return "It has not run in this process. A start, or a window that needs it, runs it."
	}
	s := "Stopped"
	if a := ageOf(r.stoppedAt, now); a != "" {
		s += " " + a + " ago"
	}
	if r.stopReason != "" {
		s += " (" + r.stopReason + ")"
	}
	return s + ". A start, or a window that needs it, runs it again."
}

// startedByText is what started a task no open window owns.
func startedByText(u *unownedTask, cx *cellCtx) string {
	switch {
	case u.ownerAppId == "":
		return "the runtime"
	case u.ownerKey != 0:
		return cx.nameOf(u.ownerAppId) + ", window closed"
	}
	return cx.nameOf(u.ownerAppId)
}

// shownText counts what a list shows of what was read, and says how old the
// reading is.
func shownText(shown, held int, one, many string, read, now time.Time) string {
	if read.IsZero() {
		return "Reading the " + many + "…"
	}
	return fmt.Sprintf("%d of %s shown, read %s", shown, countOf(held, one, many), humanfmt.Away(read, now))
}

// appStanding is an app's page in a sentence: whether it is open, how often
// it was used, what went wrong in it, and what it keeps.
func appStanding(p *page, now time.Time) string {
	var parts []string
	if p.open.state == lensStateOk {
		if n := len(p.open.cols.Key); n > 0 {
			parts = append(parts, countOf(n, "window", "windows")+" open")
		} else {
			parts = append(parts, "No window open")
		}
	}
	if p.use.state == lensStateOk {
		parts = append(parts, useStanding(&p.use.cols, now)...)
	} else if p.runs.state == lensStateOk {
		s := summarizeRuns(&p.runs.cols)
		switch {
		case s.sessions == 0:
			parts = append(parts, "not used in the last 30 days")
		case s.sessions >= runsRead:
			parts = append(parts, fmt.Sprintf("used at least %d times in the last 30 days, last %s", s.sessions, humanfmt.Away(time.UnixMilli(s.lastMs), now)))
		default:
			parts = append(parts, "used "+countOf(s.sessions, "time", "times")+" in the last 30 days, last "+humanfmt.Away(time.UnixMilli(s.lastMs), now))
		}
	}
	if p.logs.state == lensStateOk {
		if n := errorsLogged(&p.logs.cols); n > 0 {
			parts = append(parts, countOf(n, "error", "errors")+" logged")
		} else {
			parts = append(parts, "no error logged")
		}
	}
	if p.state.state == lensStateOk {
		if n := len(p.state.cols.Key); n > 0 {
			parts = append(parts, "keeps "+countOf(n, "entry", "entries"))
		} else {
			parts = append(parts, "keeps nothing")
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

// errorsLogged counts the log rows at error or above among those read.
func errorsLogged(lc *logCols) (n int) {
	for _, l := range lc.Level {
		if l == "error" || l == "fatal" || l == "panic" {
			n++
		}
	}
	return
}

// readTime reads a time as the introspection tables write it.
func readTime(at string) (t time.Time, ok bool) {
	t, err := time.Parse(time.RFC3339Nano, at)
	return t, err == nil
}

// whyNoWindowVerb is why the selected row takes neither Pause nor Close, ""
// when it does; pausing refuses this window besides.
func (inst *App) whyNoWindowVerb(v *runningView, pausing bool) (row *runningRow, why string) {
	switch inst.runSel.kind {
	case selNone:
		return nil, whyNoSelection
	case selService:
		return nil, whyNotWindow
	}
	for i := range v.rows {
		if v.rows[i].key == inst.runSel.key {
			row = &v.rows[i]
		}
	}
	switch {
	case row == nil:
		return nil, whyGone
	case hostOf() == nil:
		return row, whyNoHost
	case inst.closing[row.key]:
		return row, whyClosing
	case pausing && row.key == inst.selfKey:
		return row, whySelf
	}
	return row, ""
}

// serviceVerbs is why each of the four does not apply to the selected
// service, "" for one that does.
type serviceVerbs struct {
	start, stop, pause, resume string
}

func (inst *App) serviceVerbsFor(v *runningView) (row *serviceRow, why serviceVerbs) {
	all := func(s string) serviceVerbs { return serviceVerbs{s, s, s, s} }
	switch inst.runSel.kind {
	case selNone:
		return nil, all(whyNoSelection)
	case selWindow:
		return nil, all(whyNotService)
	}
	for i := range v.services {
		if v.services[i].id == inst.runSel.id {
			row = &v.services[i]
		}
	}
	switch {
	case row == nil:
		return nil, all(whyGone)
	case servicesOf() == nil:
		return row, all(whyNoServiceHost)
	}
	inst.svc.mu.Lock()
	busy := inst.svc.inflight[row.id] != nil
	inst.svc.mu.Unlock()
	if busy || row.state == svcStopping {
		return row, all(whyBusy)
	}
	why = serviceVerbs{pause: "Only a running service is paused.", resume: "Only a paused service is resumed."}
	switch {
	case !row.live():
		why.stop = "It is not running."
		if row.denied {
			why.start = "This host is set not to run it."
		}
		return
	case row.state == svcRunning && !row.pausable:
		why.pause = "It does not stop its work when asked; stop it instead."
	case row.state == svcRunning:
		why.pause = ""
	case row.state == svcPaused:
		why.resume = ""
	}
	why.start = "It is running."
	return
}
