package logviewer

import (
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/errorview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fieldview"
)

func sampleRows() (rows []factsstore.LogRow) {
	t0 := time.Date(2026, 5, 12, 12, 0, 0, 0, time.UTC)
	rows = []factsstore.LogRow{
		{AppId: "github.com/example/play", Level: "debug", Message: "starting", Ts: t0},
		{AppId: "github.com/example/play", Level: "info", Message: "query ok", Ts: t0.Add(time.Second)},
		{AppId: "github.com/example/imztop", Level: "warn", Message: "high cpu", Ts: t0.Add(2 * time.Second)},
		{AppId: "github.com/example/play", Level: "error", Message: "connection refused", Ts: t0.Add(3 * time.Second)},
	}
	return
}

// kept is the messages filterEntries keeps of the sample lines.
func kept(rows []factsstore.LogRow, level zerolog.Level, app, msg string) (messages []string) {
	entries := make([]Entry, len(rows))
	for i, r := range rows {
		entries[i] = Entry{Row: r}
	}
	for _, e := range filterEntries(entries, level, app, msg) {
		messages = append(messages, e.Row.Message)
	}
	return
}

func TestFilterEntries(t *testing.T) {
	all := []string{"starting", "query ok", "high cpu", "connection refused"}
	cases := []struct {
		name     string
		level    zerolog.Level
		app, msg string
		want     []string
	}{
		{"trace keeps every line", zerolog.TraceLevel, "", "", all},
		{"a floor drops what is under it", zerolog.WarnLevel, "", "", all[2:]},
		{"an app, upper and lower case the same", zerolog.TraceLevel, "PLAY$", "", []string{all[0], all[1], all[3]}},
		{"every token has to match", zerolog.TraceLevel, "", "conn re.used", all[3:]},
		{"one token of two is not enough", zerolog.TraceLevel, "", "conn cpu", nil},
		{"alternatives", zerolog.TraceLevel, "", "cpu|ok$", all[1:3]},
		{"a token that is no pattern matches as it is written", zerolog.TraceLevel, "", "cpu(", nil},
		{"the filters add up", zerolog.WarnLevel, "play", "connection", all[3:]},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, kept(sampleRows(), tc.level, tc.app, tc.msg), tc.name)
	}
	odd := []factsstore.LogRow{{AppId: "x", Message: "no level"}}
	assert.Len(t, kept(odd, zerolog.TraceLevel, "", ""), 1, "a line without a level passes the filter that keeps every level")
	assert.Empty(t, kept(odd, zerolog.WarnLevel, "", ""))
}

func TestPatternsOf(t *testing.T) {
	assert.Empty(t, patternsOf("  "))
	assert.Equal(t, []string{"(?i)play$", `(?i)cpu\(`}, patternsOf("play$ cpu("))
	assert.True(t, hasLiteral("play cpu("))
	assert.False(t, hasLiteral("play$ a|b"))
	assert.Equal(t, "/play$", appPattern("github.com/example/play"), "the end of the id, so that display is not play")
	assert.Equal(t, `org\.test$`, appPattern("org.test"))
	assert.Empty(t, appPattern(""))
}

// TestCovers: the cache answers only what is as narrow as the filter it was
// read under.
func TestCovers(t *testing.T) {
	scope := filterState{Level: zerolog.WarnLevel, AppId: "play", Message: `a|b`}
	assert.True(t, covers(scope, zerolog.ErrorLevel, "play$ play", `x a|b`))
	assert.True(t, covers(filterState{AppId: "Pl"}, zerolog.DebugLevel, "display", ""), "plain text inside plain text")
	assert.False(t, covers(scope, zerolog.InfoLevel, "play", `a|b`), "a lower floor")
	assert.False(t, covers(scope, zerolog.ErrorLevel, "", `a|b`), "a filter dropped")
	assert.False(t, covers(scope, zerolog.ErrorLevel, "play", `a|b|c`), "a wider pattern that contains the text")
	assert.False(t, covers(filterState{Message: `\s`}, zerolog.DebugLevel, "", `\S`), "the same letters in another case are another pattern")
}

// TestShortAppId trims the github.com/<org>/<repo>/.../ prefix to the
// last segment when present; leaves other shapes intact.
func TestShortAppId(t *testing.T) {
	assert.Equal(t, "play",
		shortAppId("github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/play"))
	assert.Equal(t, "play", shortAppId("github.com/example/foo/bar/play"))
	assert.Equal(t, "org.test.foo", shortAppId("org.test.foo"))
	assert.Equal(t, "", shortAppId(""))
}

// Only what went wrong stands out.
func TestLevelTone(t *testing.T) {
	cases := []struct {
		level string
		want  badge.ToneE
	}{
		{"trace", badge.ToneNeutral},
		{"debug", badge.ToneNeutral},
		{"info", badge.ToneNeutral},
		{"warn", badge.ToneWarning},
		{"error", badge.ToneError},
		{"fatal", badge.ToneError},
		{"panic", badge.ToneError},
		{"", badge.ToneNeutral},
		{"not-a-level", badge.ToneNeutral},
	}
	for _, tc := range cases {
		assert.Equalf(t, tc.want, levelTone(tc.level), "levelTone(%q)", tc.level)
	}
}

func TestLevelLabel(t *testing.T) {
	assert.Equal(t, "warn", levelLabel("warn"))
	assert.Equal(t, noLevel, levelLabel(""))
	for _, lvl := range levelOptions {
		assert.NotEmpty(t, floorLabel(lvl))
	}
}

func TestLineTexts(t *testing.T) {
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.Local)
	assert.Equal(t, "11:59:58.250", lineTime(now.Add(-1750*time.Millisecond), now))
	assert.Equal(t, "2026-05-13 12:00:00.000", lineTime(now.AddDate(0, 0, -1), now), "another day is said")
	assert.Equal(t, "failed · dial tcp: refused", lineText(&factsstore.LogRow{Message: "failed", Error: "dial tcp: refused\nmore"})[:len("failed · dial tcp: refused")])
	assert.Equal(t, "refused by db", lineText(&factsstore.LogRow{Message: "refused by db", Error: "refused"}), "an error the message has already is not repeated")
	assert.Equal(t, "one …", lineText(&factsstore.LogRow{Message: "one\ntwo"}))
	assert.Equal(t, "play/run.go:12", shortCaller("/src/apps/play/run.go:12"))
	assert.Equal(t, "run.go:12", shortCaller("run.go:12"))
}

func TestStatusText(t *testing.T) {
	now := time.Now()
	cur := filterState{Level: zerolog.TraceLevel}
	assert.Equal(t, "Reading the log…", statusText(0, &logCache{}, cur, 10, now))
	assert.Equal(t, "No lines read so far", statusText(0, &logCache{lastErr: errors.New("x")}, cur, 10, now))
	filled := &logCache{filled: true, scope: cur, refreshedAt: now.Add(-3 * time.Second), rows: make([]Entry, 10)}
	assert.Contains(t, statusText(1, filled, cur, 11, now), "1 line shown, read ")
	assert.Contains(t, statusText(7, filled, cur, 10, now), "7 lines shown (only the newest 10 are read), read ")
	assert.Contains(t, statusText(7, filled, filterState{}, 11, now), "reading for the changed filter")
}

// The table scrolls by itself for a few frames where something calls for it,
// and otherwise leaves the scrolling to the person.
func TestTheTableFollowsAndLetsGo(t *testing.T) {
	const rows = 100
	tab := lineTable{}
	settle := func(from, to int64) {
		for tab.scrolling() {
			tab.drawn(from, to, rows)
		}
	}
	tab.note(true, true, "")
	assert.EqualValues(t, rows-1, tab.target(rows, -1), "new lines")
	settle(80, 100)
	tab.note(false, true, "")
	assert.EqualValues(t, -1, tab.target(rows, -1), "nothing new")
	assert.False(t, tab.drawn(80, 100, rows))

	// The person scrolls up.
	tab.from = 80
	assert.True(t, tab.drawn(60, 80, rows))
	// A shorter pane shows fewer lines from the same first one: no scroll.
	tab.from = 60
	assert.False(t, tab.drawn(60, 70, rows))
	// Down again, and up while the newest stays in view.
	assert.False(t, tab.drawn(80, 100, rows))
	assert.False(t, tab.drawn(79, 100, rows))

	// Follow off: new lines do not move the table.
	tab.note(false, false, "")
	tab.note(true, false, "")
	assert.False(t, tab.scrolling())
	// On again: to the newest.
	tab.note(false, true, "")
	assert.EqualValues(t, rows-1, tab.target(rows, -1))
	settle(80, 100)

	// A selected line is brought into view only when it is not.
	tab.note(false, true, "k")
	assert.EqualValues(t, -1, tab.target(rows, 90))
	assert.EqualValues(t, 12, tab.target(rows, 12))
	assert.EqualValues(t, -1, tab.target(rows, -1), "a line the read no longer holds")
	settle(80, 100)
	// New lines do not take it away while it is read, nor does scrolling
	// around it switch follow off.
	tab.note(true, true, "k")
	assert.EqualValues(t, -1, tab.target(rows, 90))
	tab.from = 80
	assert.False(t, tab.drawn(60, 80, rows))
	// Closing it takes a followed table back to the newest.
	tab.note(false, true, "")
	assert.EqualValues(t, rows-1, tab.target(rows, -1))
}

// TestRowTint picks tints only for warn-and-above; clean rows return
// ok=false so the per-cell renderer can skip the Frame entirely (the
// fast path that keeps unstyled rows cheap).
func TestRowTint(t *testing.T) {
	for _, lvl := range []string{"trace", "debug", "info", "", "garbage"} {
		_, ok := rowTint(lvl)
		assert.Falsef(t, ok, "rowTint(%q) must be a no-op", lvl)
	}
	for _, lvl := range []string{"warn", "error", "fatal", "panic"} {
		tint, ok := rowTint(lvl)
		require.Truef(t, ok, "rowTint(%q) must return a tint", lvl)
		// Sanity: the tint must be a literal colour value (alpha != 0
		// after the bitwise OR).
		assert.NotZerof(t, tint.Literal(), "tint literal for %q must be non-zero", lvl)
	}
}

// TestRowKey is stable across two snapshots that contain the same
// row, and distinct for rows that share a Ts but differ in Caller,
// Message or store id. The selection-highlight comparison hangs off
// this — a flaky key would make the highlight blink frame to frame, and
// a shared one lights up every row of a burst of one log line.
func TestRowKey(t *testing.T) {
	t0 := time.Date(2026, 5, 14, 12, 0, 0, 12345, time.UTC)
	e := Entry{Id: 7, Row: factsstore.LogRow{Ts: t0, Caller: "x.go:1", Message: "hello"}}
	assert.Equal(t, rowKey(e), rowKey(e), "key must be stable for equal rows")

	eDifferentCaller := e
	eDifferentCaller.Row.Caller = "x.go:2"
	assert.NotEqual(t, rowKey(e), rowKey(eDifferentCaller), "caller must distinguish coincident-Ts rows")

	eDifferentMsg := e
	eDifferentMsg.Row.Message = "world"
	assert.NotEqual(t, rowKey(e), rowKey(eDifferentMsg), "message must distinguish coincident-Ts rows")

	eNextEvent := e
	eNextEvent.Id = 8
	assert.NotEqual(t, rowKey(e), rowKey(eNextEvent), "the store id must distinguish two events of one log line")
}

// TestToFieldviewKind: the adapter that bridges the factsstore enum
// to the fieldview enum must map every primitive kind onto its
// counterpart and route Unknown to KindUnknown (fieldview falls
// back to the Str slot). A future kind added on either side without
// a matching arm here would silently land at KindUnknown — the
// table below guards against that drift.
//
// Per-kind value formatting + bytes truncation now live inside the
// fieldview package and are covered by its own viewer_test.
func TestToFieldviewKind(t *testing.T) {
	cases := map[factsstore.LogFieldKindE]fieldview.KindE{
		factsstore.LogFieldKindString:  fieldview.KindString,
		factsstore.LogFieldKindInt:     fieldview.KindInt,
		factsstore.LogFieldKindUint:    fieldview.KindUint,
		factsstore.LogFieldKindFloat:   fieldview.KindFloat,
		factsstore.LogFieldKindBool:    fieldview.KindBool,
		factsstore.LogFieldKindBytes:   fieldview.KindBytes,
		factsstore.LogFieldKindTime:    fieldview.KindTime,
		factsstore.LogFieldKindUnknown: fieldview.KindUnknown,
	}
	for src, want := range cases {
		assert.Equalf(t, want, toFieldviewKind(src),
			"toFieldviewKind(%d)", src)
	}
}

// TestToFieldviewFields: the per-row adapter must preserve every
// typed slot through the conversion (no information loss) and
// produce a fieldview.Field whose Kind drives downstream rendering.
// Length must match input — the adapter pre-sizes; future filtering
// would need its own test.
func TestToFieldviewFields(t *testing.T) {
	in := []factsstore.LogField{
		{Name: "method", Kind: factsstore.LogFieldKindString, Str: "GET"},
		{Name: "status", Kind: factsstore.LogFieldKindUint, Uint: 200},
		{Name: "ratio", Kind: factsstore.LogFieldKindFloat, Float: 1.5},
		{Name: "ok", Kind: factsstore.LogFieldKindBool, Bool: true},
		{Name: "blob", Kind: factsstore.LogFieldKindBytes, Bytes: []byte{0x01, 0x02}},
		{Name: "ts", Kind: factsstore.LogFieldKindTime, Time: time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)},
	}
	out := toFieldviewFields(in)
	require.Len(t, out, len(in), "adapter must not drop fields silently")
	assert.Equal(t, "GET", out[0].Str)
	assert.Equal(t, fieldview.KindString, out[0].Kind)
	assert.Equal(t, uint64(200), out[1].Uint)
	assert.Equal(t, fieldview.KindUint, out[1].Kind)
	assert.Equal(t, 1.5, out[2].Float)
	assert.True(t, out[3].Bool)
	assert.Equal(t, []byte{0x01, 0x02}, out[4].Bytes)
	assert.False(t, out[5].Time.IsZero())
}

// TestToErrorviewContext: the bridge → errorview adapter must
// preserve every fact field through the conversion (no information
// loss) and translate a nil input into the zero Context (which the
// renderer short-circuits via IsEmpty). A regression in the field-
// mapping arm would silently drop structured-data diagnostics or
// stack frame info from the detail-pane tree.
func TestToErrorviewContext(t *testing.T) {
	t.Run("nil input maps to zero Context", func(t *testing.T) {
		got := toErrorviewContext(nil)
		assert.True(t, got.IsEmpty(), "nil ErrorContext must yield an empty errorview.Context")
	})

	t.Run("preserves every fact field", func(t *testing.T) {
		in := &factsstore.LogErrorContext{
			Streams: []factsstore.LogErrorStream{
				{Name: "no-stack", Facts: []factsstore.LogErrorFact{
					{Msg: "stackless error", Id: 1},
				}},
				{Name: "stack-0", Facts: []factsstore.LogErrorFact{
					{Msg: "outer", Id: 2, ParentId: 1},
					{Source: "x.go", Line: "42", Function: "DoThing", Id: 3, ParentId: 2},
					{Msg: "leaf", Data: []byte{0xa1, 0x63}, DataDiag: `{"k":"v"}`, Id: 4, ParentId: 2},
				}},
			},
		}
		out := toErrorviewContext(in)
		require.Len(t, out.Streams, 2)

		assert.Equal(t, "no-stack", out.Streams[0].Name)
		require.Len(t, out.Streams[0].Facts, 1)
		assert.Equal(t, "stackless error", out.Streams[0].Facts[0].Msg)
		assert.Equal(t, uint64(1), out.Streams[0].Facts[0].Id)

		st := out.Streams[1]
		assert.Equal(t, "stack-0", st.Name)
		require.Len(t, st.Facts, 3)
		assert.Equal(t, "outer", st.Facts[0].Msg)
		assert.Equal(t, uint64(1), st.Facts[0].ParentId)
		assert.Equal(t, "x.go", st.Facts[1].Source)
		assert.Equal(t, "42", st.Facts[1].Line)
		assert.Equal(t, "DoThing", st.Facts[1].Function)
		assert.Equal(t, "leaf", st.Facts[2].Msg)
		assert.Equal(t, []byte{0xa1, 0x63}, st.Facts[2].Data)
		assert.Equal(t, `{"k":"v"}`, st.Facts[2].DataDiag)
	})

	t.Run("output type is errorview.Context", func(t *testing.T) {
		var _ errorview.Context = toErrorviewContext(nil)
	})
}

// TestManifestRegistered confirms the init() side-effect actually
// landed the AppI in DefaultRegistry. A renamed Id (or a missing init
// in a refactor) would silently make the widget unreachable from the
// launcher; the test guards that drift.
func TestManifestRegistered(t *testing.T) {
	m, ok := runtimeapp.LookupManifest("github.com/stergiotis/boxer/public/keelson/runtime/logviewer")
	require.True(t, ok, "logviewer AppI must be registered via init()")
	assert.Equal(t, "Log viewer", m.Display)
	assert.Equal(t, runtimeapp.SurfaceWindowed, m.Surface)
}

// TestInstancesAreDistinct guards the multi-instance fix: two Open()
// calls must yield independent LogViewerApp values with disjoint seeds
// and disjoint filter state. Without this, two dock tiles of the
// logviewer would push identical Go-side widget ids into the same
// frame and trip the duplicate-id warning (the bug that motivated
// the per-instance refactor).
func TestInstancesAreDistinct(t *testing.T) {
	a1, err := runtimeapp.DefaultRegistry.Open("github.com/stergiotis/boxer/public/keelson/runtime/logviewer")
	require.NoError(t, err)
	a2, err := runtimeapp.DefaultRegistry.Open("github.com/stergiotis/boxer/public/keelson/runtime/logviewer")
	require.NoError(t, err)

	lv1, ok := a1.(*LogViewerApp)
	require.True(t, ok, "factory must yield *LogViewerApp")
	lv2, ok := a2.(*LogViewerApp)
	require.True(t, ok)

	assert.NotSame(t, lv1, lv2, "factory must allocate a fresh instance per Open")
	assert.NotSame(t, lv1.ids, lv2.ids, "each instance owns its own WidgetIdStack")

	// Filter state must be independent.
	lv1.filterAppId = "alpha"
	assert.Empty(t, lv2.filterAppId, "filter state must not leak between instances")

	// Selection state must be independent — clicking a row in tile 1
	// must not light up the same row in tile 2.
	lv1.hasSelected = true
	lv1.selected = Entry{Row: factsstore.LogRow{Message: "in-tile-1"}}
	assert.False(t, lv2.hasSelected, "selection must not leak between instances")
}

// TestSelectionSurvivesARefresh is the load-bearing claim of the
// detail pane: the selected row is stored by value, so a refresh whose
// read no longer holds it does not blank the pane. We simulate this
// by snapshotting → selecting → discarding the slice.
func TestSelectionSurvivesARefresh(t *testing.T) {
	rows := sampleRows()
	app := &LogViewerApp{}
	app.hasSelected = true
	app.selected = Entry{Row: rows[2]} // the warn row
	originalKey := rowKey(app.selected)

	// Drop the rows — a refresh does this when the next read no longer
	// holds the selected row.
	rows = nil
	_ = rows

	// Selection must still resolve to the same key.
	assert.Equal(t, originalKey, rowKey(app.selected))
	assert.True(t, app.hasSelected)
	assert.Equal(t, "high cpu", app.selected.Row.Message)
}

// TestConforms runs the conformance kit (apptest, ADR-0396 §8): the manifest
// registers as it is, the help book is sound and names every operation and
// resource, an instance serves the declared catalog, and the window mounts,
// draws two frames headless with no id used twice, and unmounts, with and
// without a stored log.
func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, runtimeapp.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, runtimeapp.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
	opsFixture(t)
	apptest.FrameHeadless(t, runtimeapp.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}

// TestASelectedLineDraws: the tour's window, whose selected line has a message,
// an error and fields, draws twice with no id used twice.
func TestASelectedLineDraws(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	t.Cleanup(func() { c.OnIdViolation(prev) })
	ids := c.NewWidgetIdStack()
	state := tourInit(ids)
	require.True(t, state.(*LogViewerApp).hasSelected)
	for range 3 {
		c.CurrentApplicationState.StateManager.ScriptReset()
		tourRenderStateful(ids, state)
	}
	assert.Empty(t, violations)
}

// The menu's item for warnings and errors is a checked item: a click sets the
// level, and a second one takes it back to every line.
func TestTheTroubleItemTicksAndUnticks(t *testing.T) {
	opsFixture(t)
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	inst := tourInit(ids).(*LogViewerApp)
	inst.applyFilter(noFilter)
	sm := c.CurrentApplicationState.StateManager
	click := func() {
		sm.ScriptReset()
		for range c.IdScope(ids.PrepareStr("menu-list")) {
			sm.ScriptResponse(widgethandle.Make(ids.PrepareStr("trouble").Derive()), c.PrimaryClickedResponseFlags)
		}
		inst.RenderMenus(nil)
	}
	click()
	assert.Equal(t, zerolog.WarnLevel, inst.filterLevel)
	click()
	assert.Equal(t, noFilter.Level, inst.filterLevel)
}
