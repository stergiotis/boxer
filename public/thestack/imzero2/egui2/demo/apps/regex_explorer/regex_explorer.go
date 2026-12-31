package regex_explorer

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

// Per-match display budgets. A pattern like `.` over a few KB of text yields
// thousands of matches. maxHighlightedMatches bounds the marks in the text
// editor, each a section of its layout job; maxMatchRows bounds what
// get_matches hands out, and maxTableMatches the rows of the matches table,
// which draws only the visible ones. The exact count is reported everywhere.
const (
	maxHighlightedMatches = 500
	maxMatchRows          = 200
	maxTableMatches       = 5000
)

// App holds per-window state for the regex explorer: the current pattern
// and haystack bound to the UI text-edit widgets, the last result of each
// kind of ClickHouse query, and the compiled-regexp cache the Go-side
// highlight painter uses.
//
// The ClickHouse queries run on three [queryLane]s — the pattern
// functions, the replace functions, and multiMatchAllIndices — so they can
// be in flight concurrently as independent broker requests.
//
// Concurrency, precisely — the fields fall into three groups:
//
//   - Input and view state (pattern, haystack, replacement, patternList,
//     the flag toggles, lastFocusedInput, ids, the lanes, the analysis
//     memo) is confined to the render thread. The egui bindings write
//     several of these through pointers handed to SendRespVal, which no
//     lock could cover anyway, so the confinement is the invariant, not a
//     lock. A lane's worker touches only its bgjob.Runner, which carries
//     its own lock.
//   - The hand-off state (eval*) and bus are written off the render thread
//     or read from it by workers; mu covers those. The SD1 tripwire's
//     outcome is the process's, not an App's ([sharedTripwire]).
//   - compileCache has its own mutex (compileCacheMu) because the
//     tripwire goroutine shares it with the render thread.
type App struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its persist and bus calls
	// run under when no call of its own carries one.
	ioCtx context.Context
	// copyDenied logs once that the broker refused a copy.
	copyDenied sync.Once
	mu         sync.RWMutex
	pattern    string
	haystack   string

	replacement string
	patternList string

	// One lane per query. Each owns its own in-flight state, last-good
	// result, input fingerprint, and error — so "is this showing the
	// current input?" is one comparison rather than a convention every
	// result surface has to remember to follow.
	fnLane      queryLane[fnOutcome]
	replaceLane queryLane[replaceOutcome]
	multiLane   queryLane[[]multiLine]

	// mode is which tier the window shows. It decides what is drawn, never
	// what is computed: the lanes converge in both modes.
	mode modeE
	// tab is the result tab on screen, read back from the dock; layout is
	// what carries a request to change it there.
	tab    resultTabE
	layout layoutState
	// menusInBody draws the menus as a row over the inputs, for a host
	// without a menu bar around the explorer.
	menusInBody bool

	matchTable, fnTable, multiTable tableView
	// selectedMatch and selectedFn are the rows the detail panes describe.
	selectedMatch int
	selectedFn    chFnE

	caseInsensitive bool
	multiline       bool
	dotAll          bool

	// lastFocusedInput is the text input a cheatsheet token goes into, and
	// pendingInsert the tokens waiting for each input's next build — see
	// [App.insertToken].
	lastFocusedInput inputFieldE
	pendingInsert    [inputFieldCount]string

	// The inputs' widget handles for the operations' Editing check, and
	// the frame context while AppInstance.Frame draws, for routing a
	// click through its operation ([gesture]). nil outside that frame
	// and in hosts without operations. Render-thread-confined.
	patternEdit, haystackEdit, replacementEdit, patternListEdit widgetEdit
	frameCtx                                                    runtimeapp.FrameContextI

	// Extraction hand-off state (ADR-0017). Written by the worker
	// goroutine that publishes and opens, read by the render thread —
	// so it belongs to the mu group above.
	evalBusy   bool
	evalErr    string
	evalStatus string
	// copied is the expression last handed to the clipboard, copyErr why the
	// broker refused it. Same group.
	copied  string
	copyErr string
	// evalKey fingerprints the inputs evalStatus / evalErr describe, so
	// an outcome is retired when the editors move on rather than
	// presented as current — the [queryLane] freshness rule.
	evalKey queryKey
	// goPub / chPub hold the two datasets, one handle each across
	// republishes, so one window holds at most two against the quotas.
	goPub, chPub *adhocdata.Publisher

	alloc memory.Allocator

	// bus is the per-instance BusI captured at Mount. All SQL goes
	// through runtime.ch.local.exec.regex_explorer via the broker.
	//
	// Guarded by mu: a host may re-attach a bus between frames
	// (regexsummary pushes one on every open frame) while query
	// goroutines are still in flight, so writes go through [App.setBus]
	// and reads through [App.busSnapshot]. Reading the field directly
	// from a query goroutine races with the render thread.
	bus runtimeapp.BusI

	// ids is the per-instance WidgetIdStack the host pre-prepares
	// with a window-unique salt every frame. Captured from
	// MountCtx.Ids() at Mount time; every renderer reaches the stack
	// through its receiver's ids and so inherits the host's salt.
	// Cross-app id collisions cannot happen even when two apps use
	// the same label string. Demo scenes rebind it per frame from the
	// gallery's stack; tests keep the default stack from newApp().
	//
	// Render-thread-confined, like [App.pattern] and friends — see the
	// mu comment above.
	ids *c.WidgetIdStack

	compileCacheMu sync.Mutex
	compileCache   map[string]compileResult

	// analysisMemo backs [App.analysis]. Render-thread-confined, like the
	// inputs it is keyed on.
	analysisMemo patternAnalysis
	// analysisGen counts the recomputations, a cheap key for what is derived
	// from the analysis.
	analysisGen uint64

	// What is derived from the inputs and the lanes, kept until one of them
	// changes. Render-thread-confined.
	singleKeyMemo, replaceKeyMemo, multiKeyMemo keyMemo
	standingMemo                                patternStanding
	rowsMemo                                    fnTable
	listMemo                                    patternLines

	// Retained syntax-highlight jobs for the two pattern editors
	// (ADR-0015), one per box — the regexedit widget doc explains why they
	// must not be shared — rebuilt only when their buffer changes. The
	// painting lives in widgets/regexedit (ADR-0164 §SD4); validity stays
	// with getCompiledRegexp (ADR-0054), not the painter.
	// Render-thread-confined.
	patternHl     regexedit.Cache
	patternListHl regexedit.Cache
	// marks are the match highlights of the text editor.
	marks matchMarks
}

// inputFieldE names the text inputs a cheatsheet token can be appended
// to. The zero value is the pattern, which is where a token goes before
// any input has had focus.
type inputFieldE uint8

const (
	inputFieldPattern inputFieldE = iota
	inputFieldHaystack
	inputFieldPatternList
	inputFieldReplacement
	inputFieldCount
)

// resultTabE names the result tabs. The zero value, Matches, is the tab a
// window opens on.
type resultTabE uint8

const (
	resultTabMatches resultTabE = iota
	resultTabFunctions
	resultTabMulti
	resultTabSyntax
	resultTabCount
)

// newApp builds one [App] — the unit of per-window state. clickhouse-local
// is reached via the chlocalbroker subject `runtime.ch.local.exec.regex_explorer`;
// no binary path or env var is consulted here. The fresh WidgetIdStack the
// App carries is the fallback used by tests; AppInstance.Mount (and the
// demo scenes' BusInit) override it with the host-supplied per-instance
// stack so interactive multi-window renders don't collide.
func newApp() (inst *App) {
	inst = &App{
		ids:   c.NewWidgetIdStack(),
		alloc: memory.NewGoAllocator(),
		goPub: adhocdata.NewWindowPublisher(goDatasetAlias),
		chPub: adhocdata.NewWindowPublisher(chDatasetAlias),
		// ClickHouse's own default — see [inlineFlags].
		dotAll:     true,
		selectedFn: chFnExtractAll,
	}
	return
}

// copyToClipboard hands text to the clipboard broker (ADR-0026 Update
// 2026-05-30), off the frame goroutine since Request blocks until the
// broker acks; a request, not a publish, so the audit records the copy.
// The button is greyed without a bus, so a nil bus here is a frame that lost
// it since; a refusal is said beside the button and logged once, as the
// manifest grants the subject.
func (inst *App) copyToClipboard(text string) {
	bus := inst.busSnapshot()
	if !isAttached(bus) {
		return
	}
	go func() {
		_, err := clipboardbroker.Write(inst.ioCtx, bus, clipboardbroker.Payload{Text: text, Source: "regex_explorer.expr"})
		inst.mu.Lock()
		inst.copied, inst.copyErr = text, ""
		if err != nil {
			inst.copyErr = err.Error()
		}
		inst.mu.Unlock()
		if err != nil {
			inst.copyDenied.Do(func() {
				log.Warn().Err(err).Msg("regex_explorer: the clipboard broker refused the copy")
			})
		}
	}()
}

// setBus attaches bus as the transport for subsequent queries. Safe to
// call from the render thread while queries are in flight; an in-flight
// query keeps whatever [App.busSnapshot] handed it when it started.
//
// ctx, when not nil, replaces the ctx the explorer's bus calls run under.
func (inst *App) setBus(ctx context.Context, bus runtimeapp.BusI) {
	inst.mu.Lock()
	if ctx != nil {
		inst.ioCtx = ctx
	}
	inst.bus = bus
	inst.mu.Unlock()
}

// swapBus replaces the transport and keeps the I/O context.
func (inst *App) swapBus(bus runtimeapp.BusI) {
	inst.mu.Lock()
	inst.bus = bus
	inst.mu.Unlock()
}

// busSnapshot returns the currently attached transport. Query goroutines
// must reach the bus through here rather than touching the field, so a
// host re-attaching a bus mid-flight does not race them.
func (inst *App) busSnapshot() (bus runtimeapp.BusI) {
	inst.mu.RLock()
	bus = inst.bus
	inst.mu.RUnlock()
	return
}

// AppInstance is the per-window regex_explorer AppI value. Each host
// Open() yields a fresh AppInstance with its own *App state (pattern,
// haystack, replacement, query results, mode flags, …), and Frame()
// renders that state directly.
//
// Every renderer is a method on *App, so per-window state reaches them
// through the receiver. This is deliberate: the app previously kept a
// package-level *App that Frame swapped in and out for the duration of
// each render call, which worked only as long as nothing outside the
// render thread read it — and the SD1 tripwire goroutine did, racing
// the swap and landing in whichever window happened to be drawing.
type AppInstance struct {
	state *App
}

var _ runtimeapp.AppI = (*AppInstance)(nil)

func newInstance() (inst *AppInstance) {
	inst = &AppInstance{
		state: newApp(),
	}
	return
}

func (inst *AppInstance) Manifest() (m runtimeapp.Manifest) { m = manifest; return }

// Mount captures the host's BusI and per-instance WidgetIdStack
// on inst.state. The bus is used by query goroutines to publish on
// runtime.ch.local.exec.<pool> via the chlocalbroker (ADR-0028 §SD9). The
// ids stack is pre-prepared by the host every frame with a window-
// unique salt so the renderer can derive widget ids that cannot
// collide with another app's ids — even when two apps use the same
// label string (e.g. "btm" for their bottom panel).
func (inst *AppInstance) Mount(ctx runtimeapp.MountContextI) (err error) {
	if inst.state != nil {
		inst.state.setBus(runtimeapp.ContextOf(ctx), ctx.Bus())
		inst.state.ids = ctx.Ids()
	}
	return
}

// Unmount abandons anything still in flight: without it a closed window
// leaves up to three queries running against pooled clickhouse-local workers
// with nothing left to consume their results. The ad-hoc datasets this
// window published (ADR-0017) are not retracted here — the runtime retracts
// them when the host closes the window's bus client (ADR-0240 §SD5).
func (inst *AppInstance) Unmount(ctx runtimeapp.MountContextI) (err error) {
	if inst.state != nil {
		inst.state.cancelQueries()
	}
	return
}

// Frame renders this instance's state. The host has already pre-pushed a
// window-unique salt onto inst.state.ids via c.IdScope
// (windowhost.renderWindowBody), so every widget id the renderer derives
// from inst.ids is scoped under that salt and cannot collide with another
// open app's ids.
//
// Kicks off the SD1 engine-fidelity tripwire on the first call
// (once per process — see [App.RunTripwire]).
func (inst *AppInstance) Frame(ctx runtimeapp.FrameContextI) (err error) {
	inst.state.RunTripwire(inst.state.ioCtx)
	inst.state.frameCtx = ctx
	inst.state.RenderWindow()
	inst.state.frameCtx = nil
	return
}

// Screenshot capture is enrolled via registry.Register in
// regex_explorer_tour.go (ADR-0057), which allocates one [App] per demo
// scene through the registry's stateful BusInit/RenderStateful contract
// and draws it through RenderWindow below; the central widgets TestDriver
// captures the result.

// weakLabel draws a de-emphasised line of explanatory text.
func weakLabel(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Weak()
	}
}

// renderTruncationNote states what a per-match surface left undrawn. Weak
// and terse: every caller already states the exact total, so this line
// only has to say that the drawing stopped early and by how much. Silent
// when nothing was dropped.
func renderTruncationNote(shown int, total int) {
	if shown >= total {
		return
	}
	weakLabel(fmt.Sprintf("The first %d of %d matches are listed.", shown, total))
}

// Colours the tabs use for verdicts: agreement, and disagreement or error.
var (
	agreeFg = color.Hex(styletokens.SuccessDefault.AsHex()).Keep()
	errorFg = color.Hex(styletokens.ErrorDefault.AsHex()).Keep()
	warnFg  = color.Hex(styletokens.WarningDefault.AsHex()).Keep()
)

// coloredLabel draws text in fg on no background.
func coloredLabel(fg color.Color, text string) {
	for range c.RichTextLabelColored(fg, color.Transparent, text) {
	}
}

// fmtElapsed renders a round-trip time at the precision a person reads.
func fmtElapsed(d time.Duration) (s string) {
	if d < time.Millisecond {
		s = "<1 ms"
		return
	}
	s = strconv.FormatInt(d.Round(time.Millisecond).Milliseconds(), 10) + " ms"
	return
}

// fnValue renders one pattern function's value the way ClickHouse prints
// it: numbers bare, strings and array elements as quoted literals — so an
// empty string reads as ” rather than as nothing. Equal values render
// equal, which is what the Functions tab compares. `\C` can cut a character
// apart; what is left of it is printed as the replacement character.
func fnValue(fn chFnE, o fnOutcome) (text string) {
	defer func() { text = strings.ToValidUTF8(text, "\uFFFD") }()
	switch fn {
	case chFnMatch:
		text = "0"
		if o.Match {
			text = "1"
		}
	case chFnCountMatches:
		text = strconv.FormatUint(o.Count, 10)
	case chFnExtract:
		text = marshalling.EscapeString(o.Extract)
	case chFnRegexpExtract:
		text = marshalling.EscapeString(o.RegexpExtract)
	case chFnExtractAll:
		text = fmtStrings(o.ExtractAll)
	case chFnExtractAllGroups:
		parts := make([]string, 0, len(o.Groups))
		for _, g := range o.Groups {
			parts = append(parts, fmtStrings(g))
		}
		text = "[" + strings.Join(parts, ",") + "]"
	}
	return
}

// fnReplaceValue renders a replace function's value as a quoted literal.
func fnReplaceValue(fn chFnE, o replaceOutcome) (text string) {
	defer func() { text = strings.ToValidUTF8(text, "\uFFFD") }()
	if fn == chFnReplaceRegexpOne {
		text = marshalling.EscapeString(o.One)
		return
	}
	text = marshalling.EscapeString(o.All)
	return
}

// fmtStrings renders an Array(String) as ClickHouse prints it.
func fmtStrings(ss []string) (text string) {
	parts := make([]string, 0, len(ss))
	for _, s := range ss {
		parts = append(parts, marshalling.EscapeString(s))
	}
	text = "[" + strings.Join(parts, ",") + "]"
	return
}

// truncateRunes cuts s to at most n runes, marking a cut with "…".
func truncateRunes(s string, n int) (out string, cut bool) {
	i := 0
	for range n {
		if i >= len(s) {
			break
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	if i >= len(s) {
		out = s
		return
	}
	out = s[:i] + "…"
	cut = true
	return
}

// startEvalHandoff snapshots both result sets and dispatches the worker.
// Render-thread only. A snapshot failure is reported in place rather than
// dispatched — there is nothing to publish.
func (inst *App) startEvalHandoff() {
	snap, err := inst.snapshotEval()
	if err != nil {
		// snapshotEval failed before it could build a key, so stamp the
		// current one — the message describes what is on screen now.
		// Built outside the lock: it reads render-thread input state.
		key := inst.singleKey()
		inst.mu.Lock()
		inst.evalKey = key
		inst.evalErr = err.Error()
		inst.evalStatus = ""
		inst.mu.Unlock()
		return
	}
	inst.mu.Lock()
	if inst.evalBusy {
		inst.mu.Unlock()
		return
	}
	inst.evalBusy = true
	inst.evalErr = ""
	inst.evalStatus = ""
	inst.mu.Unlock()
	go inst.requestEvalInPlay(snap)
}

// singleKey is the query fingerprint for the lane driven purely by the
// single pattern and the haystack, so a result surface can ask its lane
// whether what it holds describes what is on screen.
func (inst *App) singleKey() (key queryKey) {
	key = inst.singleKeyMemo.of(inst.effectivePattern(inst.pattern), inst.haystack)
	return
}

// replaceKey extends [App.singleKey] with the replacement text.
func (inst *App) replaceKey() (key queryKey) {
	key = inst.replaceKeyMemo.of(inst.effectivePattern(inst.pattern), inst.haystack, inst.replacement)
	return
}

// multiKey is the query fingerprint for the VectorScan lane.
func (inst *App) multiKey() (key queryKey) {
	key = inst.multiKeyMemo.of(inst.patternList, inst.haystack, inst.flagPrefix())
	return
}

// insertToken puts tok into the last-focused text input at its caret,
// replacing any selection — the editor's own caret, which it keeps across
// losing focus to the cheatsheet click. An input that has never had a caret
// takes the token at its end.
//
// The token waits in pendingInsert for the input's next build, which hands
// it to the widget ([App.withInsert]); the widget splices it and the text
// comes back through the binding a frame later. Tokens clicked before that
// build queue up in order. The replacement and pattern-list inputs live on
// tabs, so their tab is brought up: the token lands where it can be seen,
// and it lands at all only once the input is drawn.
func (inst *App) insertToken(tok string) {
	field := inst.lastFocusedInput
	inst.pendingInsert[field] += tok
	switch field {
	case inputFieldReplacement:
		inst.showTab(resultTabFunctions)
	case inputFieldPatternList:
		inst.showTab(resultTabMulti)
	}
}

// withInsert hands field's pending tokens to its editor's build and clears
// them. Cleared here, when the build carries them, rather than on the
// click: a token for an input that was not drawn this frame is kept, not
// dropped.
func (inst *App) withInsert(field inputFieldE, edit c.TextEditFluid) c.TextEditFluid {
	if tok := inst.pendingInsert[field]; tok != "" {
		edit = edit.InsertAtCursor(tok)
		inst.pendingInsert[field] = ""
	}
	return edit
}

// applyShowcase sets both the pattern and haystack inputs to showcase
// content, overriding whatever is currently in those fields. Used by the
// examples; like [App.insertToken], it only writes
// state — reconciliation does the rest.
func (inst *App) applyShowcase(pattern string, haystack string) {
	inst.pattern = pattern
	inst.haystack = haystack
}

// engineCheckWarning words the engine check when it needs attention: a short
// label, and a tooltip that says what the check is and names the cases
// behind it. "" while it runs, when all held, and when ClickHouse could not
// be reached, which the match verdict beside it says already.
func (inst *App) engineCheckWarning() (label string, tip string) {
	tw, started, running := tripwireSnapshot()
	if !started || running || len(tw.Drifts) == 0 {
		return
	}
	names := make([]string, 0, len(tw.Drifts))
	for _, i := range tw.Drifts {
		names = append(names, tripwireCorpus[i].Name)
	}
	label = "ClickHouse differs from this app's model in " + counted(len(tw.Drifts), "test", "tests")
	tip = "At startup a fixed set of patterns runs through this app's model of ClickHouse and through ClickHouse. The model was wrong for: " +
		strings.Join(names, ", ") + ". The log has the details. The Advanced mode shows ClickHouse's own results."
	return
}
