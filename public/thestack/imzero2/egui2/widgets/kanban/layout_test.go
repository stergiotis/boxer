package kanban

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestLaneWidthSharesThePaneWithinBounds(t *testing.T) {
	const margin, gap = 16, 8
	for _, tc := range []struct {
		name  string
		paneW float32
		n     int
		want  float32
	}{
		{"four lanes fill the pane", 1000, 4, 228},
		{"two lanes stop at the widest", 1000, 2, maxColumnWidth},
		{"too many keep the default and scroll", 600, 8, defaultColumnWidth},
		{"no pane yet", 0, 4, defaultColumnWidth},
		{"no lanes", 1000, 0, defaultColumnWidth},
	} {
		assert.Equal(t, tc.want, laneWidth(tc.paneW, tc.n, margin, gap), tc.name)
	}
}

// Lanes that share the pane fit in it, and the ones that do not leave room for
// the scroll bar under them.
func TestPlanBoardOverflow(t *testing.T) {
	d := styletokens.ActiveDensity()
	fits := planBoard(1000, 600, 0, 4, d)
	assert.False(t, fits.overflows(), "%v wide in 1000", fits.boardW())
	assert.Equal(t, float32(600), fits.laneH())
	wide := planBoard(600, 600, 0, 8, d)
	assert.True(t, wide.overflows())
	assert.Equal(t, 600-boardBarH, wide.laneH())
	assert.Equal(t, float32(300), planBoard(1000, 600, 300, 4, d).colW, "the caller's width stands")
}

func TestScrollPointMovesAsLittleAsItHasTo(t *testing.T) {
	for _, tc := range []struct {
		name           string
		offset, lo, hi float32
		centre         float32
		ok             bool
	}{
		{"in view", 100, 120, 180, 0, false},
		{"below", 100, 280, 340, 240, true},
		{"above", 100, 40, 90, 140, true},
		{"taller than the view shows its start", 0, 300, 700, 400, true},
	} {
		centre, ok := scrollPoint(tc.offset, 200, tc.lo, tc.hi)
		assert.Equal(t, tc.ok, ok, tc.name)
		assert.Equal(t, tc.centre, centre, tc.name)
	}
}

func TestTallyAndItsWords(t *testing.T) {
	m := &Model{DotLegend: []DotKind{{ID: 1, Label: "Blocked"}, {ID: 2, Label: "Needs review"}}}
	kinds, counts, total := m.tally([]DotTally{{ID: 1, Count: 1200}, {ID: 9, Count: 4}, {ID: 2, Count: 2}, {ID: 1, Count: 5}})
	assert.Equal(t, 1202, total, "an unknown kind and a fourth entry do not count")
	assert.Equal(t, "1,200 Blocked · 2 Needs review", tallyText(kinds, counts))
	_, _, total = m.tally([]DotTally{{ID: 1}, {ID: 2, Count: -1}})
	assert.Zero(t, total)
}

func TestLaneShareText(t *testing.T) {
	assert.Equal(t, "No cards in this lane", laneShareText(0, 400))
	assert.Equal(t, "1 card in this lane, under 1% of 400", laneShareText(1, 400))
	assert.Equal(t, "1,500 cards in this lane, 75% of 2,000", laneShareText(1500, 2000))
	assert.Equal(t, "3 cards in this lane", laneShareText(3, 3), "a share of all says nothing")
}

// tallBoard is one lane of n cards whose heights the state already knows, with
// the lane's viewport at offset.
func tallBoard(n int, offset float32) (m *Model, st *State) {
	cards := make([]Card, n)
	for i := range cards {
		cards[i] = Card{ID: uint64(i + 1), ColumnID: 1, Title: "card " + strconv.Itoa(i)}
	}
	m = NewModel([]Column{{ID: 1, Title: "Lane"}}, cards)
	st = &State{views: []laneView{{offset: offset, height: 500, ok: true}}}
	d := styletokens.ActiveDensity()
	st.heights = cardHeights{model: m, colW: planBoard(0, boardMinHeight, 0, 1, d).colW, density: d, byID: map[uint64]float32{}}
	for i := range cards {
		st.heights.byID[cards[i].ID] = 50
	}
	return
}

func drawnCards(m *Model, st *State, whole bool) (ids []uint64) {
	c.CurrentApplicationState.StateManager.ScriptReset()
	Render(Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Model: m, State: st, FillHost: true, Whole: whole})
	for _, d := range st.heights.drawn {
		ids = append(ids, d.id)
	}
	return
}

// A lane of a thousand cards draws the ones near its viewport.
func TestRenderDrawsCardsNearTheViewport(t *testing.T) {
	t.Cleanup(egui2test.Install())
	m, st := tallBoard(1000, 20_000)
	drawn := drawnCards(m, st, false)
	require.NotEmpty(t, drawn)
	assert.Less(t, len(drawn), 40)
	assert.Greater(t, drawn[0], uint64(300))

	m, st = tallBoard(1000, 20_000)
	assert.Len(t, drawnCards(m, st, true), 1000, "a captured board is drawn whole")

	m, st = tallBoard(1000, 20_000)
	st.drag = &dragState{cardID: 1}
	assert.Len(t, drawnCards(m, st, false), 1000, "a drop is measured against every card")
}

// Heights belong to one model at one width: another model starts over.
func TestHeightsAreForgottenWithTheirModel(t *testing.T) {
	t.Cleanup(egui2test.Install())
	m, st := tallBoard(10, 0)
	drawnCards(m, st, false)
	assert.Len(t, st.heights.byID, 10)
	other, _ := tallBoard(10, 0)
	drawnCards(other, st, false)
	assert.Empty(t, st.heights.byID)
}

func TestRenderWithoutLanes(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var st State
	for _, m := range []*Model{nil, NewModel(nil, nil)} {
		res := Render(Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Model: m, State: &st})
		assert.NoError(t, res.Err)
	}
}
