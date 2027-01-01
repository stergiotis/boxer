package trailviewer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// A trail row can raise more than one exception: the list lights the one that
// was clicked, and the first when the row was selected elsewhere.
func TestTheExceptionListSelectsItsRow(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst, _ := opsFixture(t)
	hold(inst, fixtureRows())
	inst.cache.exceptions = []Exception{{Id: 6, Rule: RuleOutcome, Reason: "denied"}, {Id: 6, Rule: RuleTrailRow, Reason: "twice"},
		{Id: 5, Rule: RuleTrailRow, Reason: "trail.config row"}}
	inst.cache.gen++
	g := &inst.excGrid
	draw := func() {
		inst.renderExceptions(inst.exceptions())
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	at := func(id uint64, rule string) int64 {
		for i, e := range g.rows {
			if e.Id == id && e.Rule == rule {
				return int64(i)
			}
		}
		t.Fatalf("no exception %s of row %d", rule, id)
		return -1
	}
	draw()
	require.Len(t, g.rows, 3)
	assert.Equal(t, int64(3), g.rec.NumRows())

	require.True(t, inst.selectById(6))
	first := g.selected(6)
	assert.Equal(t, uint64(6), g.rows[first].Id)
	for _, row := range []int64{at(6, RuleTrailRow), at(6, RuleOutcome), at(5, RuleTrailRow)} {
		c.CurrentApplicationState.StateManager.ScriptResponse(recordtable.CellHandle(inst.ids, "trail-exceptions", row, 1), c.PrimaryClickedResponseFlags)
		draw()
		require.True(t, inst.hasSelected)
		assert.Equal(t, g.rows[row].Id, inst.selected.Id)
		assert.Equal(t, int(row), g.selected(inst.selected.Id))
	}
	assert.Equal(t, -1, g.selected(999))
}

// A click on a facet value filters by it and a second click undoes that; a
// secondary click leaves its rows out.
func TestAFacetValueFilters(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst, _ := opsFixture(t)
	click := func(flags c.ResponseFlagsE) string {
		h := widgethandle.Make(inst.ids.PrepareStr("v-llmCall").Derive())
		c.CurrentApplicationState.StateManager.ScriptResponse(h, flags)
		inst.renderFacetValue(FacetKind, FacetValue{Value: "llmCall", N: 3}, false)
		c.CurrentApplicationState.StateManager.ScriptReset()
		return inst.filter.String()
	}
	none := inst.filter.String()
	assert.Equal(t, "kind = llmCall", click(c.PrimaryClickedResponseFlags))
	assert.Equal(t, none, click(c.PrimaryClickedResponseFlags))
	assert.Equal(t, "kind ≠ llmCall", click(c.SecondaryClickedResponseFlags))
	assert.Equal(t, none, click(c.PrimaryClickedResponseFlags))
}
