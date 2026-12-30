package configview

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func names(rows []varRow) (out []string) {
	for i := range rows {
		out = append(out, rows[i].spec.Name)
	}
	return
}

func TestShownValue(t *testing.T) {
	secret := env.Spec{Sensitive: true}
	for _, tc := range []struct {
		name     string
		spec     env.Spec
		value    string
		reveal   bool
		want     string
		withheld bool
	}{
		{"nothing to hide in a secret that is not set", secret, "", false, "", false},
		{"a secret is masked", secret, "hunter2", false, masked, true},
		{"a revealed secret", secret, "hunter2", true, "hunter2", false},
		{"plain", env.Spec{}, "info", false, "info", false},
		{"the password in an address", env.Spec{}, "http://alice:pw@h:1/", false, "http://alice:xxxxx@h:1/", true},
		{"the address revealed", env.Spec{}, "http://alice:pw@h:1/", true, "http://alice:pw@h:1/", false},
	} {
		got, withheld := shownValue(&tc.spec, tc.value, tc.reveal)
		assert.Equal(t, tc.want, got, tc.name)
		assert.Equal(t, tc.withheld, withheld, tc.name)
	}
}

func TestFilterVars(t *testing.T) {
	rows := []varRow{
		{spec: env.Spec{Name: "CLICKHOUSE_ENDPOINT", Category: env.CategoryDatabase, Description: "CH HTTP URL"}, source: env.ValueSourceFlag},
		{spec: env.Spec{Name: "BOXER_LOG_LEVEL", Category: env.CategoryObservability, Description: "zerolog level", CliFlagName: "logLevel"}},
		{spec: env.Spec{Name: "BOXER_RUN_ID", Category: "runinfo", Description: "per-process run id"}, set: true, invalid: "x"},
	}
	for _, tc := range []struct {
		query    string
		onlySet  bool
		category string
		want     []string
	}{
		{"", false, "", []string{"CLICKHOUSE_ENDPOINT", "BOXER_LOG_LEVEL", "BOXER_RUN_ID"}},
		{"log", false, "", []string{"BOXER_LOG_LEVEL"}},
		{"run process", false, "", []string{"BOXER_RUN_ID"}}, // both words, in any order
		{"^boxer_ id$", false, "", []string{"BOXER_RUN_ID"}},
		{"LOGLEVEL", false, "", []string{"BOXER_LOG_LEVEL"}}, // the flag
		{"xyzzy", false, "", nil},
		{"", true, "", []string{"CLICKHOUSE_ENDPOINT", "BOXER_RUN_ID"}}, // a flag's, and one set to no effect
		{"", false, "database", []string{"CLICKHOUSE_ENDPOINT"}},
	} {
		assert.Equal(t, tc.want, names(filterVars(rows, matcherOf(tc.query), tc.onlySet, tc.category)), "%q", tc.query)
	}
	assert.Equal(t, counts{all: 2, set: 1}, countMatches(rows, matcherOf("boxer_")))
	assert.True(t, matcherOf("a (").literal())
	assert.False(t, matcherOf("a b").literal())
}

func TestGroupBySection(t *testing.T) {
	rows := []varRow{
		{spec: env.Spec{Name: "P", Category: "boxer-play"}, set: true},
		{spec: env.Spec{Name: "Q", Category: "boxer-play"}},
		{spec: env.Spec{Name: "D", Category: env.CategoryDatabase}},
		{spec: env.Spec{Name: "L", Category: env.CategoryLLM}},
	}
	sortVars(rows)
	got := groupBySection(rows)
	require.Len(t, got, 3)
	assert.Equal(t, []string{"Database", "Language models", "Play"}, []string{got[0].title, got[1].title, got[2].title})
	assert.Equal(t, []string{"P", "Q"}, names(got[2].rows))
	assert.Equal(t, counts{all: 2, set: 1}, got[2].n)
	assert.NotNil(t, groupBySection(nil))
}

func TestWording(t *testing.T) {
	assert.Equal(t, "Test integration thing", sectionTitle("test-integration-thing"))
	assert.Equal(t, "Other", sectionTitle(""))
	assert.Equal(t, "2 set", sectionCount(counts{all: 2, set: 2}))
	assert.Equal(t, "none of 2 set", sectionCount(counts{all: 2}))
	assert.Equal(t, "1 of 2 set", sectionCount(counts{all: 2, set: 1}))
	assert.Equal(t, "Path of a file.", sentence("path of a file"))
	assert.Equal(t, "clickhouse_url overrides it.", sentence("clickhouse_url overrides it."))
	assert.Empty(t, sentence(""))

	assert.Equal(t, "A=true", exampleOf(&env.Spec{Name: "A", Type: env.TypeBool, Default: "false"}))
	assert.Equal(t, "A=false", exampleOf(&env.Spec{Name: "A", Type: env.TypeBool, Default: "true"}))
	assert.Equal(t, "A=b", exampleOf(&env.Spec{Name: "A", Type: env.TypeCategorialString, Default: "a", Allowed: []string{"a", "b"}}))
	assert.Equal(t, "A='it'\\''s two'", exampleOf(&env.Spec{Name: "A", Type: env.TypeString, Default: "it's two"}))
	assert.Equal(t, "A=text", exampleOf(&env.Spec{Name: "A", Type: env.TypeString, Default: "hunter2", Sensitive: true}))
}

func TestSourceText(t *testing.T) {
	for _, tc := range []struct {
		r    varRow
		want string
	}{
		{varRow{}, "nothing sets it"},
		{varRow{set: true}, "not valid"},
		{varRow{source: env.ValueSourceFlag, spec: env.Spec{CliFlagName: "level"}}, "--level"},
		{varRow{source: env.ValueSourceFile, file: "A_FILE"}, "A_FILE"},
		{varRow{source: env.ValueSourceOverride}, "The program itself"},
		{varRow{source: env.ValueSourceEnv, set: true}, "environment"},
	} {
		assert.Contains(t, sourceText(&tc.r), tc.want)
	}
}

func TestTheBoardSaysWhatHasNoEffect(t *testing.T) {
	board := problems.NewBoard(ManifestId, 0, zerolog.Nop())
	publishProblems(board, []varRow{
		{spec: env.Spec{Name: "A", Default: "7"}, invalid: `"x" is not a valid int64`},
		{spec: env.Spec{Name: "B"}},
	}, []env.EnvFinding{
		{Kind: env.EnvFindingRetired, Name: "OLD", Retired: env.Retired{ReplacedBy: "NEW"}},
		{Kind: env.EnvFindingUnregistered, Name: "BOXER_TYPO"},
	})
	found := board.Snapshot()
	_, warnings, _ := found.Counts()
	assert.Equal(t, 3, warnings)
	assert.Contains(t, found.Anchored("A").WorstMessage(problems.SeverityWarning), "The default, 7, is used.")
	assert.Contains(t, found.Anchored("OLD").WorstMessage(problems.SeverityWarning), "Set NEW instead.")
	assert.Contains(t, found.Anchored("BOXER_TYPO").WorstMessage(problems.SeverityWarning), "Check its spelling.")
	publishProblems(board, nil, nil)
	assert.True(t, board.Snapshot().Empty())
}

func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}

// TestThePanesDraw: the tour's window draws with no id used twice, and so do
// the list of every variable, an empty one and a page of nothing; choosing
// another variable hides a revealed secret.
func TestThePanesDraw(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	t.Cleanup(func() { c.OnIdViolation(prev) })
	ids := c.NewWidgetIdStack()
	state := tourInit(ids)
	inst := state.(*App)
	draw := func() {
		for range 3 {
			c.CurrentApplicationState.StateManager.ScriptReset()
			tourRenderStateful(ids, state)
		}
	}
	draw()
	inst.reveal = true
	draw()
	assert.True(t, inst.reveal)
	inst.selectVar("EXAMPLE_LOG_LEVEL")
	draw()
	assert.False(t, inst.reveal)
	inst.applyFilter(filterState{})
	draw()
	assert.Equal(t, counts{all: 6, set: 5}, inst.matched)
	inst.applyFilter(filterState{Query: "autorun", OnlySet: true})
	inst.selectVar("")
	draw()
	assert.Equal(t, counts{all: 1}, inst.matched)
	assert.Empty(t, inst.sections())
	assert.Empty(t, violations)
}

// TestTheMarkMayRestOnASection: the arrow keys leave the selection on a section
// row on their way to the next variable, and the next frame does not take it
// back; choosing a variable moves it there.
func TestTheMarkMayRestOnASection(t *testing.T) {
	inst := tourInit(c.NewWidgetIdStack()).(*App)
	inst.buildOutline(inst.sections())
	at, ok := inst.nodeOf(inst.selected)
	require.True(t, ok)
	assert.True(t, inst.navState.IsSelected(at))
	require.Nil(t, inst.navRows[0].v)
	inst.navState.SelectOnly(0)
	inst.buildOutline(inst.sections())
	assert.True(t, inst.navState.IsSelected(0))
	inst.selectVar("EXAMPLE_LOG_LEVEL")
	inst.buildOutline(inst.sections())
	at, _ = inst.nodeOf("EXAMPLE_LOG_LEVEL")
	assert.True(t, inst.navState.IsSelected(at))
	assert.False(t, inst.navState.IsSelected(0))
}
