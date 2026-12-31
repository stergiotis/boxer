package regex_explorer

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// errRefusedPattern is what the broker returns for `\p{Letter}+` over a text
// with "(NASA)" in it, shortened in the advice.
var errRefusedPattern = eh.Errorf(`execute query: regex_explorer: chlocal exec: chlocalbroker: chlocalpool: worker exit: exit status 171 (stderr: Code: 427. DB::Exception: OptimizedRegularExpression: cannot compile re2: (?s)\p{Letter}+, error: invalid character class range: \p{Letter}. Look at https://github.com/google/re2/wiki/Syntax for reference. For example, write '\(': In scope WITH 'ab (NASA)' AS haystack SELECT match(haystack, '(?s)\\p{Letter}+'). (CANNOT_COMPILE_REGEXP)`)

// fail puts a failure for key into the lane, as a finished run would.
func fail[T any](lane *queryLane[T], key queryKey, err error) {
	lane.rev++
	lane.err, lane.errKey, lane.errFinal = err, key, true
}

// A pattern Go accepts and ClickHouse refuses is not valid, and nothing of
// what Go matched is left standing.
func TestClickHouseDecidesWhetherAPatternIsValid(t *testing.T) {
	inst := newTestApp(t)
	h := ops.Bind(inst)
	inst.pattern, inst.haystack = `\p{Letter}+`, "ab (NASA)"
	require.Equal(t, patternStateValid, inst.standing().state, "Go accepts it, or this test shows nothing")
	assert.False(t, query[State](t, h, opGetState).PatternChecked)

	fail(&inst.fnLane, inst.singleKey(), errRefusedPattern)
	s := inst.standing()
	assert.Equal(t, patternStateInvalid, s.state)
	assert.Equal(t, `ClickHouse refuses this pattern: invalid character class range: \p{Letter}`, s.reason)
	assert.Contains(t, s.full, `cannot compile re2: \p{Letter}+,`, "the added flags are not the person's")
	assert.Equal(t, s.reason, s.notValidText(), "the tab has the reason in full")
	assert.Equal(t, "Matches", inst.tabTitle(resultTabMatches))
	assert.NotEmpty(t, inst.whyNoCopy())

	st := query[State](t, h, opGetState)
	assert.True(t, st.PatternChecked)
	assert.Contains(t, st.CompileError, "invalid character class range")
	assert.Zero(t, st.Matches)
	assert.False(t, query[MatchesResult](t, h, opGetMatches).Valid)
	f := query[FunctionsResult](t, h, opGetFunctions)
	assert.False(t, f.Valid)
	assert.False(t, f.Pending)
	assert.Empty(t, f.Rows)

	inst.pattern = `\p{L}+`
	assert.Equal(t, patternStateValid, inst.standing().state, "the refusal was about the pattern before")
}

// A failure that is not about the pattern leaves it valid.
func TestOtherFailuresLeaveThePatternValid(t *testing.T) {
	for _, msg := range []string{
		"chlocalbroker: bus request timed out",
		"stderr: Code: 241. DB::Exception: Memory limit exceeded: In scope SELECT match('(CANNOT_COMPILE_REGEXP)', 'a'). (MEMORY_LIMIT_EXCEEDED)",
	} {
		inst := newTestApp(t)
		inst.pattern, inst.haystack = "a", "a"
		fail(&inst.fnLane, inst.singleKey(), eh.Errorf("%s", msg))
		assert.Equal(t, patternStateValid, inst.standing().state, msg)
	}
}

// What only Go rejects is asked of ClickHouse, and valid once it answers.
func TestAPatternOnlyClickHouseReads(t *testing.T) {
	inst := newTestApp(t)
	h := ops.Bind(inst)
	inst.pattern, inst.haystack = `(?P<é>a)`, "aba"
	require.Equal(t, patternStateInvalid, inst.standing().state)
	assert.True(t, query[FunctionsResult](t, h, opGetFunctions).Pending)

	inst.fnLane.serve(inst.singleKey(), fnOutcome{Match: true, Count: 2, YieldsGroups: true, Groups: [][]string{{"a"}, {"a"}}})
	assert.Equal(t, patternStateClickHouseOnly, inst.standing().state)
	st := query[State](t, h, opGetState)
	assert.True(t, st.ClickHouseOnly)
	assert.Empty(t, st.CompileError)
	f := query[FunctionsResult](t, h, opGetFunctions)
	require.True(t, f.Valid)
	require.Len(t, f.Rows, 8, "with extractAllGroups: ClickHouse says there is a group")
	for _, r := range f.Rows {
		assert.False(t, r.Modelled, r.Function)
	}
	inst.setBus(context.Background(), &closedBus{})
	assert.Contains(t, inst.whyNoHandoff(), "no matches of its own")
	assert.Empty(t, inst.whyNoCopy())
	_, err := inst.snapshotEval()
	assert.Error(t, err)

	t.Cleanup(egui2test.Install())
	inst.setMode(modeAdvanced)
	inst.renderPattern()
	inst.renderStatusRow()
	for _, tab := range dockTabs {
		inst.renderResult(tab, 860)
	}
	require.False(t, typed.HasErrors(), typed.GetError())
	c.CurrentApplicationState.StateManager.ScriptReset()
}

// A refusal of the replacement query is laid on the replacement only when the
// pattern went through without it.
func TestARefusalNamesTheReplacementOnlyWhenItIsTheCause(t *testing.T) {
	inst := newTestApp(t)
	inst.pattern, inst.haystack, inst.replacement = "(a)", "a", `\9`
	refusal := eh.Errorf(`DB::Exception: Substitution '\9' in replacement argument is invalid: In scope SELECT 1. (BAD_ARGUMENTS)`)
	last := func() fnRow { rows := inst.functions().rows; return rows[len(rows)-1] }

	fail(&inst.replaceLane, inst.replaceKey(), refusal)
	assert.Equal(t, fnStatePending, last().state)
	inst.fnLane.serve(inst.singleKey(), predictFunctions(inst.analysis()))
	assert.Equal(t, fnStateRefused, last().state)
	inst.fnLane.reset()
	fail(&inst.fnLane, inst.singleKey(), refusal)
	assert.Equal(t, fnStateFailed, last().state)
}

// Each lane's key holds every input its query reads: with one left out, an
// answer for older inputs is shown as current.
func TestLaneKeysHoldEveryInput(t *testing.T) {
	set := map[string]func(inst *App){
		"pattern":     func(inst *App) { inst.pattern += "x" },
		"haystack":    func(inst *App) { inst.haystack += "x" },
		"replacement": func(inst *App) { inst.replacement += "x" },
		"list":        func(inst *App) { inst.patternList += "x" },
		"ignore case": func(inst *App) { inst.caseInsensitive = !inst.caseInsensitive },
		"multiline":   func(inst *App) { inst.multiline = !inst.multiline },
		"dot":         func(inst *App) { inst.dotAll = !inst.dotAll },
	}
	flags := []string{"ignore case", "multiline", "dot"}
	for name, tc := range map[string]struct {
		key   func(inst *App) queryKey
		reads []string
	}{
		"single":  {(*App).singleKey, append([]string{"pattern", "haystack"}, flags...)},
		"replace": {(*App).replaceKey, append([]string{"pattern", "haystack", "replacement"}, flags...)},
		"multi":   {(*App).multiKey, append([]string{"list", "haystack"}, flags...)},
	} {
		for input, change := range set {
			inst := newTestApp(t)
			inst.pattern, inst.haystack, inst.replacement, inst.patternList = "p", "h", "r", "l"
			before := tc.key(inst)
			assert.Equal(t, before, tc.key(inst))
			change(inst)
			if slices.Contains(tc.reads, input) {
				assert.NotEqual(t, before, tc.key(inst), "%s key after a change of %s", name, input)
			} else {
				assert.Equal(t, before, tc.key(inst), "%s key after a change of %s", name, input)
			}
		}
	}
}

// The status row's verdict and the Prediction column say when ClickHouse
// disagrees, and only then.
func TestTheVerdictAndThePredictionReportAMismatch(t *testing.T) {
	inst := newTestApp(t)
	inst.pattern, inst.haystack = "a", "aba"
	a := inst.analysis()
	verdict := func() verdictE { v, _, _ := verdictOf(a, inst.fnLane.view(inst.singleKey())); return v }
	cell := func(fn chFnE) string { return predictionCell(inst.functions().rows[fn], a).Text }
	assert.Equal(t, verdictAsking, verdict())
	assert.Equal(t, "–", cell(chFnCountMatches))

	right := predictFunctions(a)
	inst.fnLane.serve(inst.singleKey(), right)
	assert.Equal(t, verdictAgrees, verdict())
	assert.Contains(t, cell(chFnCountMatches), "same")

	wrong := right
	wrong.Count = 7
	inst.fnLane.serve(inst.singleKey(), wrong)
	v, text, _ := verdictOf(a, inst.fnLane.view(inst.singleKey()))
	assert.Equal(t, verdictDiffers, v)
	assert.Contains(t, text, "7")
	assert.Contains(t, cell(chFnCountMatches), "differs")
	assert.Contains(t, cell(chFnMatch), "same", "the other rows stand on their own")

	fail(&inst.fnLane, inst.singleKey(), eh.Errorf("chlocalbroker: bus request timed out"))
	inst.fnLane.hasServed = false
	assert.Equal(t, verdictUnchecked, verdict())
}

// A failure stays on screen while the lane tries again.
func TestAFailureStaysDuringTheRetry(t *testing.T) {
	inst := newTestApp(t)
	inst.pattern, inst.haystack = "a", "a"
	view := laneView[fnOutcome]{Running: true, Err: eh.Errorf("chlocalbroker: bus request timed out")}
	v, _, _ := verdictOf(inst.analysis(), view)
	assert.Equal(t, verdictUnchecked, v)
}

// Drawing a frame is what asks ClickHouse.
func TestAFrameAsksClickHouse(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newTestApp(t)
	inst.pattern, inst.haystack, inst.patternList = "a", "a", "a"
	inst.RenderWindow()
	assert.Equal(t, inst.singleKey(), inst.fnLane.pendingKey)
	assert.Equal(t, inst.replaceKey(), inst.replaceLane.pendingKey)
	assert.Equal(t, inst.multiKey(), inst.multiLane.pendingKey)
	inst.cancelQueries()

	// Also about what Go rejects, which ClickHouse may read; the replacement
	// waits for its answer.
	inst.pattern = `(?P<é>a)`
	inst.RenderWindow()
	assert.Equal(t, inst.singleKey(), inst.fnLane.pendingKey)
	assert.Empty(t, inst.replaceLane.pendingKey)
	inst.cancelQueries()
	require.False(t, typed.HasErrors(), typed.GetError())
	c.CurrentApplicationState.StateManager.ScriptReset()
}

func TestLinesKeepTheirNumbersAndLoseTheirCarriageReturns(t *testing.T) {
	inst := newTestApp(t)
	inst.patternList, inst.haystack = "ab\r\n\r\n\r\n(x\r\nfoo", "foo bar"
	l := inst.parsedList()
	require.Len(t, l.lines, 3)
	assert.Equal(t, multiLine{Text: "ab", Line: 1}, l.lines[0])
	assert.Equal(t, multiLine{Text: "(x", Line: 4, Invalid: true}, l.lines[1])
	assert.Equal(t, 5, l.lines[2].Line)
	assert.Equal(t, []string{"(?s)ab", "(?s)foo"}, l.sent)
	assert.Equal(t, []int{0, 2}, l.origIdx)

	inst.caseInsensitive = true
	assert.Equal(t, "(?is)ab", inst.parsedList().sent[0], "a flag changes what is sent")
	mr := query[MultiResult](t, ops.Bind(inst), opGetMulti)
	assert.Equal(t, 4, mr.Lines[1].Line)
}

func TestFlagsCanBePutBack(t *testing.T) {
	inst := newTestApp(t)
	h := ops.Bind(inst)
	inst.multiline = true
	before := inst.flagPrefix()
	on, off := true, false
	require.NoError(t, command(t, h, opSetInputs, SetInputsArgs{CaseInsensitive: &on, Multiline: &off, DotAll: &off}))
	require.NotEqual(t, before, inst.flagPrefix())
	assert.True(t, h.Restore(resFlags, before))
	assert.Equal(t, before, inst.flagPrefix())
	assert.False(t, h.Restore(resFlags, "(?x)"))
	assert.Equal(t, before, inst.flagPrefix())
}

func TestClickHouseMessages(t *testing.T) {
	for name, tc := range map[string]struct{ err, want string }{
		"the code is the exception's, not the text's": {
			`DB::Exception: Replacement needs group 9, which has only 1 capturing groups: In scope WITH '(NASA) a' AS haystack SELECT 1. (BAD_ARGUMENTS)`,
			`Replacement needs group 9, which has only 1 capturing groups (BAD_ARGUMENTS)`,
		},
		"too long": {
			`DB::Exception: Max query size exceeded (can be increased with the max_query_size setting): Syntax error. (SYNTAX_ERROR)`,
			`The text is too long to send to ClickHouse: with the pattern it may have 64 MB.`,
		},
		"no program": {
			`execute query: regex_explorer: chlocal exec: chlocalbroker: create pool: chlocalpool: binary: stat /nowhere/clickhouse-local: no such file or directory`,
			`the ClickHouse program was not found on this computer (stat /nowhere/clickhouse-local: no such file or directory)`,
		},
		"transport": {
			`execute query: regex_explorer: chlocal cap request: bus request timed out`,
			`bus request timed out`,
		},
	} {
		assert.Equal(t, tc.want, clickHouseMessage(eh.Errorf("%s", tc.err)), name)
	}
	assert.Equal(t, "takes (NASA) literally", withoutCode("takes (NASA) literally"))
	assert.Equal(t, "bad", withoutCode("bad (BAD_ARGUMENTS)"))
}

// A host without the runtime greys what needs it and says so.
func TestWithoutARuntimeTheCommandsSayWhy(t *testing.T) {
	e := NewEmbedded(1)
	e.SetPattern("a")
	e.state.haystack = "a"
	assert.Equal(t, msgNoBus, e.state.whyNoCopy())
	assert.Equal(t, msgNoBus, e.state.whyNoHandoff())
	_, err := runPatternFnsBlocking(context.Background(), e.state, "a", "a", 0)
	assert.Equal(t, errNoBus.Error(), clickHouseMessage(err))
}

// closedBus is a window's bus after the window closed.
type closedBus struct {
	runtimeapp.NoopBus
	asked chan struct{}
	gone  <-chan struct{}
}

func (inst *closedBus) Request(ctx context.Context, subject string, payload []byte) (reply []byte, err error) {
	inst.asked <- struct{}{}
	<-inst.gone
	err = ctx.Err()
	if err == nil {
		err = eh.Errorf("the client is closed")
	}
	return
}

// The window that started the engine check can close without its failure
// standing for every other window. Not parallel: the run is the process's.
func TestTheEngineCheckOutlivesItsWindow(t *testing.T) {
	sharedTripwire = tripwireRun{}
	t.Cleanup(func() { sharedTripwire = tripwireRun{} })
	ctx, closeWindow := context.WithCancel(context.Background())
	inst := newTestApp(t)
	bus := &closedBus{asked: make(chan struct{}, 1), gone: ctx.Done()}
	inst.setBus(ctx, bus)
	inst.RunTripwire(ctx)
	<-bus.asked
	closeWindow()
	waitFor(t, func() bool { _, started, _ := tripwireSnapshot(); return !started }, "the run to count as never started")
	assert.Equal(t, "not started", engineCheckResult().Status)
}
