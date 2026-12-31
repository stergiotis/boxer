package regex_explorer

import (
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens/data_encoding"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// Changing the mode changes what is offered and never what was entered.
func TestModesKeepTheInputs(t *testing.T) {
	inst := newTestApp(t)
	assert.Equal(t, modeRegex, inst.mode, "a window opens on the pattern alone")
	assert.False(t, inst.offers(resultTabFunctions))
	assert.True(t, inst.offers(resultTabSyntax))

	inst.pattern, inst.haystack, inst.replacement, inst.patternList = `\d`, "a1", `\0`, "a\nb"
	inst.setMode(modeAdvanced)
	assert.Equal(t, resultTabFunctions, inst.tab, "the advanced mode opens on its first tab")
	inst.lastFocusedInput = inputFieldReplacement
	inst.setMode(modeRegex)
	assert.Equal(t, resultTabMatches, inst.tab, "the tab that went is replaced")
	assert.Equal(t, inputFieldPattern, inst.lastFocusedInput, "a token goes to a field that is shown")
	assert.Equal(t, []string{`\d`, "a1", `\0`, "a\nb"}, []string{inst.pattern, inst.haystack, inst.replacement, inst.patternList})

	inst.showTab(resultTabMulti)
	assert.Equal(t, modeAdvanced, inst.mode, "a tab of the advanced mode turns it on")
	inst.showTab(resultTabSyntax)
	inst.setMode(modeRegex)
	assert.Equal(t, resultTabSyntax, inst.tab, "a tab both modes have stays")
}

// The dock says which tab the person chose; a request to change it is not
// undone by the dock's report from before the change.
func TestTheTabIsReadBackFromTheDock(t *testing.T) {
	inst := newTestApp(t)
	inst.layout.seen[resultTabSyntax] = true
	inst.readTab()
	assert.Equal(t, resultTabSyntax, inst.tab)

	inst.showTab(resultTabFunctions)
	inst.layout.seen[resultTabSyntax] = true
	inst.readTab()
	assert.Equal(t, resultTabFunctions, inst.tab, "last frame's tab does not win over the request")
	inst.layout.seen[resultTabFunctions] = true
	inst.readTab()
	assert.Zero(t, inst.layout.waiting)

	inst.layout.seen[resultTabMatches], inst.layout.seen[resultTabFunctions] = true, true
	inst.readTab()
	assert.Equal(t, resultTabFunctions, inst.tab, "of two tabs side by side the one shown before stays")
}

func TestSetModeOperation(t *testing.T) {
	inst := newTestApp(t)
	h := ops.Bind(inst)
	assert.Equal(t, "regex", query[State](t, h, opGetState).Mode)
	require.NoError(t, command(t, h, opSetMode, SetModeArgs{Mode: "Advanced"}))
	st := query[State](t, h, opGetState)
	assert.Equal(t, "advanced", st.Mode)
	assert.Equal(t, "functions", st.Tab)
	assert.Error(t, command(t, h, opSetMode, SetModeArgs{Mode: "expert"}))
}

// The overlay tints exactly the matches, and the job is split at each of
// their edges, or a tint would spread over the text around them.
func TestMatchSectionsSplitAtTheMatches(t *testing.T) {
	styled, cuts := matchSections([][]int{{0, 2}, {2, 3}, {5, 6}}, 8)
	require.Len(t, styled, 3)
	assert.Equal(t, []uint32{2, 3, 5, 6, 8}, cuts)
	assert.NotEqual(t, styled[0].Color.Literal(), styled[1].Color.Literal(), "neighbours differ")
	assert.Equal(t, uint32(5), styled[2].Start)

	many := make([][]int, maxHighlightedMatches+10)
	for i := range many {
		many[i] = []int{i, i + 1}
	}
	styled, cuts = matchSections(many, len(many))
	assert.Len(t, styled, maxHighlightedMatches)
	assert.Equal(t, uint32(len(many)), cuts[len(cuts)-1], "the text past the marks is still in the job")
}

func TestMultiSummaryAndReasons(t *testing.T) {
	lines := []multiLine{{Hit: true}, {}, {Invalid: true}, {Rejected: "x"}}
	assert.Equal(t, "1 of 4 patterns match · 1 refused by VectorScan · 1 not valid", multiSummary(lines, true))
	assert.Equal(t, "asking ClickHouse…", multiSummary(lines, false))
	assert.Equal(t, "0 of 1 pattern matches", multiSummary(lines[1:2], true))
	m := vectorScanReason.FindStringSubmatch("Pattern '(?U)a+' failed with error 'Unrecognised character after (? at index 0.' (BAD_ARGUMENTS)")
	require.NotNil(t, m)
	assert.Equal(t, "Unrecognised character after (? at index 0", m[1])
}

func TestMatchPlaceNamesGroupsAndGaps(t *testing.T) {
	assert.Equal(t, "Match 2 is at bytes 3–5, group key at 3–4, group 2 is not set.",
		matchPlace([]int{3, 5, 3, 4, -1, -1}, []string{"", "key", ""}, 1))
}

// Every tab and menu draws in each state a window can be in, in both modes
// and in a pane too narrow for two columns.
func TestEveryStateDraws(t *testing.T) {
	failed := &laneError{err: assert.AnError, final: true}
	for name, set := range map[string]func(inst *App){
		"empty":    func(*App) {},
		"invalid":  func(inst *App) { inst.pattern, inst.haystack = "(", "a" },
		"no text":  func(inst *App) { inst.pattern = "a" },
		"no match": func(inst *App) { inst.pattern, inst.haystack = "b", "a" },
		"pending":  func(inst *App) { inst.pattern, inst.haystack = `(a)(b)?`, "a ab" },
		"answered": func(inst *App) {
			inst.pattern, inst.haystack, inst.patternList = `(a)(b)?`, "a ab", "a\n("
			inst.fnLane.serve(inst.singleKey(), predictFunctions(inst.analysis()))
			inst.replaceLane.serve(inst.replaceKey(), replaceOutcome{})
			inst.multiLane.serve(inst.multiKey(), []multiLine{{Text: "a", Hit: true}, {Text: "(", Invalid: true}})
		},
		"failed": func(inst *App) {
			inst.pattern, inst.haystack, inst.patternList = `a`, "a", "a"
			inst.fnLane.err, inst.fnLane.errKey = failed, inst.singleKey()
			inst.replaceLane.err, inst.replaceLane.errKey = failed, inst.replaceKey()
			inst.multiLane.err, inst.multiLane.errKey = failed, inst.multiKey()
		},
		"empty matches": func(inst *App) { inst.pattern, inst.haystack = `\w*`, "ab cd" },
	} {
		for _, mode := range []modeE{modeRegex, modeAdvanced} {
			t.Run(name+"/"+modeNames[mode], func(t *testing.T) {
				t.Cleanup(egui2test.Install())
				inst := newTestApp(t)
				set(inst)
				inst.setMode(mode)
				sm := c.CurrentApplicationState.StateManager
				mc := app.NewStaticMountContext("test/regex_explorer", zerolog.Nop(), nil, nil, nil)
				(&AppInstance{state: inst}).RenderMenus(app.NewStaticFrameContext(mc))
				inst.renderExamplesMenu()
				inst.renderInsertMenu()
				inst.renderSQLMenu()
				inst.renderViewMenu()
				inst.renderPattern()
				inst.renderStatusRow()
				inst.renderDock()
				for _, w := range []float32{420, 860} {
					for _, tab := range dockTabs {
						for range c.IdScope(inst.ids.PrepareStr(tabNames[tab])) {
							inst.renderResult(tab, w)
						}
					}
				}
				require.False(t, typed.HasErrors(), typed.GetError())
				sm.ScriptReset()
			})
		}
	}
}

func TestHelpCorpus(t *testing.T) {
	apptest.HelpCorpus(t, manifest.Id)
}

// The operations page names every operation and resource of the catalog.
func TestHelpBookNamesEveryOperation(t *testing.T) {
	help.SyncFromRegistry()
	b, ok := help.Book(manifest.Id)
	require.True(t, ok)
	require.Empty(t, b.Validate())
	var corpus strings.Builder
	for _, d := range b.Docs() {
		src, found := b.Source(d.Path)
		require.True(t, found, d.Path)
		corpus.Write(src)
	}
	catalog := ops.Catalog()
	for _, spec := range catalog.Operations {
		assert.Contains(t, corpus.String(), "`"+spec.Name+"`")
	}
	for _, r := range catalog.Resources {
		assert.Contains(t, corpus.String(), "`"+r.Name+"`")
	}
}

// Text keeps WCAG's 4.5:1 on every capture group's tint and on both match
// tints, over the grounds they are drawn on.
func TestTintsKeepBodyTextContrast(t *testing.T) {
	over := func(ground, tint styletokens.RGBA8, alpha uint32) uint32 {
		mix := func(g, c uint8) uint8 { return uint8((uint32(g)*(255-alpha) + uint32(c)*alpha) / 255) }
		return styletokens.RGBA8{R: mix(ground.R, tint.R), G: mix(ground.G, tint.G), B: mix(ground.B, tint.B), A: 255}.AsHex()
	}
	text := styletokens.NeutralTextPrimary.AsHex()
	for _, ground := range []styletokens.RGBA8{styletokens.NeutralBgExtreme, styletokens.NeutralBgFaint, styletokens.NeutralBgSurface} {
		for i := range len(data_encoding.OkabeIto) {
			assert.GreaterOrEqual(t, implot.ContrastRatio(text, over(ground, styletokens.QualitativeCycle(i), groupTintAlpha)), 4.5, "group %d", i+1)
		}
		for _, alpha := range matchTintAlphas {
			assert.GreaterOrEqual(t, implot.ContrastRatio(text, over(ground, styletokens.AccentDefault, uint32(alpha))), 4.5, "match tint %#x", alpha)
		}
	}
}
