package trailviewer

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// Every region renders under the discard channel — controls, verdicts,
// strip, facets, table (flat and grouped) and each detail tab — over the
// fixture rows, without an id-stack mismatch.
func TestTheWindowRendersEveryRegion(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst, _ := opsFixture(t)
	inst.cache.buckets = []Bucket{{Bucket: t0.Unix(), Key: "auditEvent", N: 2}, {Bucket: t0.Unix() + 60, Key: "llmCall", N: 1}}
	inst.cache.step = time.Minute
	inst.cache.facets = [][]FacetValue{{{Value: "auditEvent", N: 2}}, {{Value: "ok", N: 1}}, {{Value: "apps/a", N: 2}}, {{Value: "trail.config", N: 1}}, {{Value: "p-1", N: 1}}}
	inst.applyFilter(Filter{}.with(FacetKind, "auditEvent", false))
	hold(inst, fixtureRows())
	require.True(t, inst.selectById(6))
	prev := judgeAudit(inst.selected.Audit, nil, nil, time.Hour)
	inst.detail.fill, inst.detail.id, inst.detail.has = &detailFill{id: 6, before: fixtureRows()[1:3], previous: &prev}, 6, true
	inst.cache.exceptions = []Exception{{Id: 6, Rule: RuleOutcome, Reason: "denied"}, {Id: 5, Rule: RuleTrailRow, Reason: "trail.config row"}}
	inst.pending = map[uint64]Review{5: {Id: 5, TsNs: t0.UnixNano(), Mark: "reviewed", Principal: "os-x"}}
	inst.compare, inst.hasCompare = fixtureRows()[3], true
	frame := func(msg string) {
		for range c.IdScope(inst.ids.PrepareStr("window")) {
			assert.NotPanics(t, func() { require.NoError(t, inst.render()) }, msg)
		}
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	for _, grouped := range []bool{false, true} {
		inst.setGrouped(grouped)
		for _, tab := range AllTabs {
			inst.applyTab(tab)
			for _, side := range []sideE{sideFacets, sideExceptions, sideRules, sideViews} {
				inst.side = side
				frame(fmt.Sprintf("grouped=%v tab=%s side=%d", grouped, tab, side))
			}
		}
	}
	// A message without text, before and after its reason is read, and more
	// writer runs than the evidence line has badges for.
	inst.tabs, inst.side = defaultTabs, sideFacets
	many := fixtureRows()
	many[0] = Row{Id: 70, TsNs: many[0].TsNs, Run: fixtureRun, Kind: kindLlmMessage, ParentRef: "call-1"}
	for i := range verdictBadges + 2 {
		many = append(many, Row{Id: uint64(100 + i), TsNs: t0.UnixNano(), Run: fmt.Sprintf("run-x%02d", i), Kind: "llmCall"})
	}
	hold(inst, many)
	require.True(t, inst.selectById(70))
	frame("no text, not read")
	inst.detail.fill, inst.detail.id, inst.detail.has = &detailFill{id: 70, body: &BodyState{State: BodyDitched, DitchTs: t0}}, 70, true
	frame("no text, ditched")
	// The entity case's as-of line and section.
	inst.tabs = defaultTabs
	inst.applyCase(Case{Kind: CaseEntity, Value: "attention-level:k"})
	hold(inst, fixtureRows())
	inst.cache.asOf = &AsOf{Entity: "attention-level:k", Bound: t0, Events: []AuditDetail{*fixtureRows()[0].Audit, *fixtureRows()[1].Audit}}
	frame("as of")
	inst.cache.asOf = &AsOf{Entity: "attention-level:k", Bound: t0}
	frame("as of, no event")
}

// The strip and the window's value follow each other: a value set elsewhere
// brings its tab forward, a click on a tab becomes the value, and neither
// answers the other's echo.
func TestAStripFollowsTheValueAndTheClick(t *testing.T) {
	var f dockFollow
	_, ok := f.step(1, 0)
	assert.False(t, ok)
	assert.True(t, f.raising, "nothing is drawn yet: the value's tab is asked for")
	_, ok = f.step(1, 1<<0)
	assert.False(t, ok, "the host's own first tab is no click")
	assert.True(t, f.raising)
	_, ok = f.step(1, 1<<1)
	assert.False(t, ok)
	assert.False(t, f.raising)

	picked, ok := f.step(1, 1<<3)
	assert.True(t, ok, "a click brought tab 3 forward")
	assert.Equal(t, uint8(3), picked)
	_, ok = f.step(1, 1<<3)
	assert.False(t, ok, "asked once, though the value has not moved")
	_, ok = f.step(3, 1<<3)
	assert.False(t, ok)
	assert.False(t, f.raising)

	_, ok = f.step(2, 1<<3)
	assert.False(t, ok, "a command set the value: the tab in front is the old one")
	assert.True(t, f.raising)
	_, ok = f.step(2, 1<<2|1<<3)
	assert.False(t, ok, "a tab dragged beside the value's is no change of it")
	assert.False(t, f.raising)
}

// A row pane's tab and a view are set apart: choosing one leaves the other.
func TestTheRowTabLeavesTheView(t *testing.T) {
	inst, _ := opsFixture(t)
	inst.applyTab(TabMatrix)
	inst.applyTab(TabPrevious)
	assert.Equal(t, tabPair{View: TabMatrix, Detail: TabPrevious}, inst.tabs)
	inst.applyTab(TabTable)
	assert.Equal(t, tabPair{View: TabTable, Detail: TabPrevious}, inst.tabs)
	for _, tab := range AllTabs {
		assert.Contains(t, append(append([]TabE{}, ViewTabs...), DetailTabs...), tab)
		assert.Equal(t, tab.detail(), slices.Contains(DetailTabs, tab), tab)
	}
	// A view saved before the two were apart names one tab.
	old := SavedView{Case: "run", Value: "r", Last: "1h", Tab: "previous"}
	_, _, _, tabs, err := old.parsed()
	require.NoError(t, err)
	assert.Equal(t, tabPair{View: TabTable, Detail: TabPrevious}, tabs)
	inst.applyTab(TabDotted)
	_, _, _, tabs, err = inst.currentView("v").parsed()
	require.NoError(t, err)
	assert.Equal(t, tabPair{View: TabDotted, Detail: TabPrevious}, tabs)
}

// The menus draw in every state, before the first read and with a row.
func TestTheMenusRender(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newInstance(manifest)
	draw := func(msg string) {
		for range c.IdScope(inst.ids.PrepareStr("window")) {
			assert.NotPanics(t, func() { inst.RenderMenus(nil) }, msg)
		}
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	draw("before the first frame")
	inst, _ = opsFixture(t)
	require.True(t, inst.selectById(4))
	inst.startPicking()
	assert.Equal(t, tabPair{View: TabTable, Detail: TabCompare}, inst.tabs)
	draw("with a row")
	inst.clearSelection()
	assert.False(t, inst.picking, "no row to compare with")
}

// Every move of the window is in the Time menu, and one that does nothing
// now says why; the row leaves out the two the menu keeps to itself.
func TestTheWindowMovesSayWhyTheyDoNothing(t *testing.T) {
	now := t0.Add(time.Hour)
	inst, _ := opsFixture(t)
	why := func() (m map[string]string, row []string) {
		m = map[string]string{}
		for _, a := range inst.navActions(now) {
			m[a.label] = a.why
			assert.NotEmpty(t, a.tip, a.label)
			if !a.menu {
				row = append(row, a.label)
			}
		}
		return
	}
	inst.applyWindow(Window{Last: time.Hour})
	m, row := why()
	assert.Equal(t, []string{"Back", "Earlier", "Later", "Zoom out", "Live"}, row)
	assert.Equal(t, whyNoLater, m["Later"])
	assert.Equal(t, whyLive, m["Live"])
	assert.Equal(t, whyNoFit, m["Fit"], "nothing has been read")
	assert.Empty(t, m["Earlier"])
	assert.Empty(t, m["Zoom out"])

	inst.applyWindow(Window{From: now.Add(-2 * time.Hour), To: now.Add(-2*time.Hour + zoomInMin)})
	m, _ = why()
	assert.Equal(t, whyNoIn, m["Zoom in"])
	assert.Empty(t, m["Later"])
	assert.Empty(t, m["Live"])
}

func TestCutHeadKeepsTheEndOfAName(t *testing.T) {
	assert.Equal(t, "runtime.app", cutHead("runtime.app", 11))
	assert.Equal(t, "…time.app", cutHead("runtime.app", 9))
	assert.Equal(t, "…éa", cutHead("xéééa", 3))
}

// With no row selected the band has no playhead. A place on it where the
// table holds no row leaves the selection and is said for a moment.
func TestTheBandWithoutARow(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst, _ := opsFixture(t)
	hold(inst, fixtureRows())
	ch := &inst.cache
	ch.ctxFrom, ch.ctxTo, ch.ctxStep = t0.Add(-time.Hour), t0.Add(time.Hour), time.Minute
	now := t0.Add(time.Hour)
	inst.now = now
	band := func() {
		for range c.IdScope(inst.ids.PrepareStr("window")) {
			inst.renderBand(now)
		}
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	inst.clearSelection()
	band()
	band()
	assert.True(t, inst.band.Opts.Unplaced)
	assert.False(t, now.Before(inst.bandMiss.until), "nobody went anywhere yet")

	inst.band.Transport.Seek(2, len(inst.bandSteps))
	band()
	assert.True(t, now.Before(inst.bandMiss.until))
	assert.Equal(t, t0.Add(-58*time.Minute), inst.bandMiss.at.UTC())
	assert.False(t, inst.hasSelected)

	require.True(t, inst.selectById(6))
	band()
	assert.False(t, inst.band.Opts.Unplaced)
	at := inst.band.Transport.Pos
	inst.band.Transport.Seek(2, len(inst.bandSteps))
	band()
	assert.Equal(t, uint64(6), inst.selectionId(), "the selection stays")
	band()
	assert.Equal(t, at, inst.band.Transport.Pos, "and the playhead is back on it")
}
