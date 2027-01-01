package jackstay

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	jk "github.com/stergiotis/boxer/public/db/clickhouse/jackstay"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// diffedPlan has a table in every state the comparison can leave it in, and
// one that cannot be synced at all.
func diffedPlan() (p jk.Plan) {
	some := table("shop", "some")
	some.Diff = &jk.TableDiff{Chunks: 8, Missing: 3, Changed: 9, Differing: []jk.ChunkDiff{{Display: "a"}, {Display: "b"}}}
	large := table("shop", "large")
	large.Diff = &jk.TableDiff{Chunks: 2, UnresolvedLeaves: 4, Differing: []jk.ChunkDiff{{Display: "a"}}}
	same := table("shop", "same")
	same.Diff = &jk.TableDiff{Chunks: 5}
	pending := table("shop", "pending")
	pending.Verdict = jk.VerdictCreate
	view := table("shop", "view")
	view.Verdict = jk.VerdictUnsupported
	return testPlan(view, some, table("shop", "unread"), same, pending, large)
}

func gridNames(g *planGrid, order []int64) (names []string) {
	for _, r := range order {
		names = append(names, g.table(r).Source.Name)
	}
	return
}

func TestTheDifferencesSortByHowMuchDiffers(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	inst.ids = c.NewWidgetIdStack()
	p := diffedPlan()
	inst.adoptPlan(&p, planSaved{})
	inst.renderDiffTables()
	g := &inst.diffGrid
	assert.Equal(t, []int{1, 2, 3, 4, 5}, g.rows, "a table that cannot be synced is not compared")
	g.sort.Apply(recordtable.Result{SortClicked: 1})
	assert.Equal(t, []string{"pending", "unread", "same", "large", "some"}, gridNames(g, g.sort.Order(g.rec)))

	text := map[string]string{}
	for i := range g.rows {
		tb := g.table(int64(i))
		text[tb.Source.Name] = diffCell(tb).Text + " | " + diffChunks(tb)
	}
	assert.Equal(t, map[string]string{
		"some":    "3 missing, 0 extra, 9 changed | 2 of 8 differ",
		"large":   "0 missing, 0 extra, 0 changed (+4 leaves not compared row by row) | 1 of 2 differ",
		"same":    "identical | 5",
		"unread":  "not compared | ",
		"pending": "apply the DDL first | ",
	}, text)
}

// A click selects a table for both pages, and the grids follow the plan.
func TestAClickInAPlanGridSelectsTheTable(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	inst.ids = c.NewWidgetIdStack()
	p := diffedPlan()
	inst.adoptPlan(&p, planSaved{})
	sm := c.CurrentApplicationState.StateManager
	inst.renderStructureTables()
	sm.ScriptResponse(recordtable.CellHandle(inst.ids, "tables", 3, 1), c.PrimaryClickedResponseFlags)
	inst.renderStructureTables()
	assert.Equal(t, "same", inst.selected.Name)
	sm.ScriptReset()
	sm.ScriptResponse(recordtable.CellHandle(inst.ids, "diffs", 0, 0), c.PrimaryClickedResponseFlags)
	inst.renderDiffTables()
	assert.Equal(t, "some", inst.selected.Name, "row 0 is the first table that can be synced")
	sm.ScriptReset()

	q := testPlan(table("shop", "other"))
	inst.adoptPlan(&q, planSaved{})
	inst.renderStructureTables()
	inst.renderDiffTables()
	require.Equal(t, int64(1), inst.structureGrid.rec.NumRows())
	assert.Equal(t, "other", inst.diffGrid.table(0).Source.Name)
	assert.Empty(t, inst.selected.Name, "nothing is selected in a new plan")
}
