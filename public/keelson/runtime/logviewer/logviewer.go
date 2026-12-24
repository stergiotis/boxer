// Package logviewer is the window on the program's log lines as boxer.facts
// holds them: one row of filters, the lines, oldest first, a pane under them
// with the selected line in full, and a status row that says how old the lines
// are and what was lost on the way.
//
// Log lines reach boxer.facts only when the host sets BOXER_LOG_FACTS and
// ClickHouse answers; without that the window says so and how to change it
// (ADR-0345, the update of 2026-10-30). Each window keeps a bounded cache of
// the newest matching lines, filled by a background read on an interval, on
// Refresh and when the filter changes (cache.go); a frame never queries the
// store.
//
// Every window is an instance of its own: its filter, selection, cache and
// widget id stack. The source is shared, one bridge per process; Register is
// the host's entry point for it.
package logviewer

import (
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fieldview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

// levelOptions are the level floors, least severe first. Trace keeps every
// line, a line without a level included.
var levelOptions = []zerolog.Level{
	zerolog.TraceLevel,
	zerolog.DebugLevel,
	zerolog.InfoLevel,
	zerolog.WarnLevel,
	zerolog.ErrorLevel,
	zerolog.FatalLevel,
	zerolog.PanicLevel,
}

// LogViewerApp is one log viewer window.
type LogViewerApp struct {
	manifest app.Manifest
	ids      *c.WidgetIdStack
	density  styletokens.DensityE

	filterLevel    zerolog.Level
	filterAppId    string
	filterMessage  string
	filterAllRuns  bool
	filterInstance uint64
	follow         bool

	appHl, msgHl regexedit.Cache

	// cache is the lines read from boxer.facts (cache.go); shown is the cache
	// narrowed by the filter, recomputed only when either changed, and
	// shownSeq counts those times.
	cache     logCache
	shown     []Entry
	shownGen  uint64
	shownFor  filterState
	shownInit bool
	shownSeq  uint64

	table lineTable

	// selected is a value copy, so the pane under the lines keeps showing the
	// line when the next read no longer holds it.
	selected    Entry
	hasSelected bool

	// frameCtx is the current frame's context, through which the person's
	// controls route as gestures (logviewer_ops.go); the two handles tell that
	// the person is typing in a filter box.
	frameCtx   app.FrameContextI
	appFilterH widgethandle.WidgetHandle
	msgFilterH widgethandle.WidgetHandle
	// followDraft is what the Follow check box is bound to. A binding lands at
	// the frame's sync, after the body returned, so the click is noticed at
	// the top of the next frame and routed as a gesture.
	followDraft bool

	// fvState is the fields' expansion. It outlives the selection on purpose:
	// who opens a nested field and walks the log wants it open on the next
	// line too.
	fvState fieldview.State

	// fixed, when set, stands in for the process's source: the tour's seeded
	// window has lines without a store.
	fixed *Source

	problems     *problems.Board
	problemsChip problemview.State
	// lossesSeen is what the board was last told of the bridge's losses.
	lossesSeen losses

	widths     *colwidth.Resolver
	widthsInit bool
}

var _ app.AppI = (*LogViewerApp)(nil)

// newInstance is a window before Mount gives it the host's id stack and board.
func newInstance(m app.Manifest) (out *LogViewerApp) {
	out = &LogViewerApp{
		manifest:    m,
		ids:         c.NewWidgetIdStack(),
		density:     styletokens.ActiveDensity(),
		filterLevel: zerolog.TraceLevel,
		follow:      true,
		followDraft: true,
		problems:    problems.NewBoard(m.Id, 0, zerolog.Nop()),
	}
	return
}

func (inst *LogViewerApp) Manifest() (m app.Manifest) { m = inst.manifest; return }

func (inst *LogViewerApp) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.problems = problems.Attach(ctx)
	return
}

func (inst *LogViewerApp) Unmount(ctx app.MountContextI) (err error) {
	inst.cache.close()
	inst.table.release()
	return
}

func (inst *LogViewerApp) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	inst.initWidths(ctx)
	inst.noticeDrafts()
	inst.cache.tick(time.Now(), inst.source(), inst.filterValue())
	inst.publishProblems()
	inst.render()
	return
}

// source is where the window reads from.
func (inst *LogViewerApp) source() *Source {
	if inst.fixed != nil {
		return inst.fixed
	}
	return sourceRef.Load()
}

// initWidths acquires the widths the person dragged the columns to.
func (inst *LogViewerApp) initWidths(ctx app.FrameContextI) {
	if inst.widthsInit {
		return
	}
	inst.widthsInit = true
	store := colwidth.StoreOf(ctx)
	if store == nil {
		return
	}
	res, err := colwidth.New(app.ContextOf(ctx), store, colwidth.Opts{
		AppId: ctx.AppId(), InstanceKey: ctx.InstanceKey(),
		MinPoints: float64(recordtable.DragMinWidth(inst.density)),
		MaxPoints: float64(recordtable.MaxColumnWidth),
	})
	if err != nil {
		log.Warn().Err(err).Msg("logviewer: column widths are not kept")
		return
	}
	if lErr := res.Load(); lErr != nil {
		log.Warn().Err(lErr).Msg("logviewer: the stored column widths could not be loaded")
	}
	inst.widths = res
}

// shownRows is the cache narrowed by the filter, newest first. The cache was
// read under the filter, so this changes the lines only while a changed filter
// waits for its read: a narrower filter shows at once, a wider one when the
// read lands.
func (inst *LogViewerApp) shownRows() (rows []Entry) {
	f := inst.filterValue()
	if !inst.shownInit || inst.shownGen != inst.cache.gen || inst.shownFor != f {
		inst.shown = filterEntries(inst.cache.rows, f.Level, f.AppId, f.Message)
		inst.shown = narrowScope(inst.shown, f, inst.cache.scope)
		inst.shownGen, inst.shownFor, inst.shownInit = inst.cache.gen, f, true
		inst.shownSeq++
	}
	rows = inst.shown
	return
}

// noticeDrafts routes the previous frame's check box write-back as the
// person's gesture (ADR-0345 §SD3). A command that set follow in between also
// set the draft, so a difference here is the person's click.
func (inst *LogViewerApp) noticeDrafts() {
	if inst.followDraft != inst.follow {
		inst.setFollowGesture(inst.followDraft)
	}
}

// losses are what the bridge could not carry to the store since the process
// started.
type losses struct {
	readErr                       string
	filled                        bool
	dropped, parseErrs, writeErrs uint64
}

const (
	srcRead    = "read"
	srcDropped = "dropped"
	srcParse   = "parse"
	srcWrite   = "write"
)

// publishProblems puts what is wrong on the window's board (ADR-0413): the
// last read's failure, and the lines the bridge lost.
func (inst *LogViewerApp) publishProblems() {
	now := losses{filled: inst.cache.filled}
	if inst.cache.lastErr != nil {
		now.readErr = inst.cache.lastErr.Error()
	}
	if src := inst.source(); src != nil && src.Sink != nil {
		now.dropped, now.parseErrs, now.writeErrs = src.Sink.Dropped(), src.Sink.ParseErrors(), src.Sink.WriteErrors()
	}
	if now == inst.lossesSeen {
		return
	}
	inst.lossesSeen = now
	readFailed := "The log could not be read from ClickHouse; the window tries again by itself."
	if inst.cache.filled {
		readFailed = "The log could not be read again from ClickHouse; the lines shown are from the last read, and the window tries again by itself."
	}
	inst.problems.Check(srcRead, inst.cache.lastErr, problems.Problem{Code: "read_failed", Message: readFailed})
	lost := func(source, code string, n uint64, severity problems.SeverityE, message string) {
		if n == 0 {
			inst.problems.Clear(source)
			return
		}
		inst.problems.Set(source, problems.Problem{Code: code, Severity: severity,
			Message: counted(n, "log line was", "log lines were") + " " + message,
			Values:  []problems.Value{{Key: "lines", Value: fmt.Sprint(n)}}})
	}
	lost(srcDropped, "lines_dropped", now.dropped, problems.SeverityWarning, "not stored: the store took them more slowly than they were written.")
	lost(srcParse, "lines_unreadable", now.parseErrs, problems.SeverityError, "not stored: the log bridge could not decode them.")
	lost(srcWrite, "lines_refused", now.writeErrs, problems.SeverityError, "not stored: ClickHouse refused them.")
}

// rowKey is the stable composite identifier used to compare a row in
// the current snapshot against the operator's selected row. The
// selected row is stored by value (not by pointer or slice index) so
// it survives a refresh; we still need a way to highlight the same
// row in the next read, hence the key.
//
// Timestamp, caller and message do not name an event on their own: the
// stored timestamp is only as fine as the writer made it (a CBOR float
// under binary_log, about a quarter of a microsecond at today's epoch;
// milliseconds for the task supervisor), so a burst of one log line
// yields rows equal in all three. The store id separates those; it is
// unique only within a process when it was not leased
// ([factsstore.LogRowRead]), which is why it is added to the three rather
// than replacing them.
func rowKey(e Entry) (s string) {
	r := e.Row
	s = fmt.Sprintf("%d|%d|%s|%s", r.Ts.UnixNano(), e.Id, r.Caller, r.Message)
	return
}

// shortAppId trims github.com/.../ prefixes so the App column stays
// readable. Falls back to the full id when no prefix matches; the
// column is Resizable so a curious operator can stretch it out.
func shortAppId(id string) (s string) {
	const ghPrefix = "github.com/"
	if !strings.HasPrefix(id, ghPrefix) {
		s = id
		return
	}
	parts := strings.Split(id, "/")
	s = parts[len(parts)-1]
	return
}
