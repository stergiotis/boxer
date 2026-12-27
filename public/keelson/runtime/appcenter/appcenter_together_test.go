package appcenter

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pairsOf writes each pair from both sides, as the table does.
func pairsOf(operator string, own map[string]uint64, both map[[2]string]uint64) (pc pairCols) {
	add := func(a, b string, n uint64) {
		pc.Operator, pc.App, pc.With = append(pc.Operator, operator), append(pc.App, a), append(pc.With, b)
		pc.Sessions, pc.AppSessions, pc.LastMs = append(pc.Sessions, n), append(pc.AppSessions, own[a]), append(pc.LastMs, textNow.Add(-time.Hour).UnixMilli())
	}
	for a, n := range own {
		add(a, a, n)
	}
	for k, n := range both {
		add(k[0], k[1], n)
		add(k[1], k[0], n)
	}
	return
}

// The matrix has the apps used with another, the most used first, reads the
// same from either side, and says what it leaves out.
func TestBuildMatrix(t *testing.T) {
	pc := pairsOf(operatorPerson, map[string]uint64{"x/a": 9, "x/b": 4, "x/c": 4, "x/d": 1, "x/alone": 20},
		map[[2]string]uint64{{"x/a", "x/b"}: 3, {"x/a", "x/c"}: 2, {"x/a", "x/d"}: 1})
	m := buildMatrix(&pc, operatorPerson, 3, shortApp)
	require.Len(t, m.apps, 3)
	assert.Equal(t, []matrixApp{{"x/a", "a", 9}, {"x/b", "b", 4}, {"x/c", "c", 4}}, m.apps)
	assert.Equal(t, [][]uint64{{9, 3, 2}, {3, 4, 0}, {2, 0, 4}}, m.both)
	assert.EqualValues(t, 3, m.max, "the shade is of the pairs, not of an app's own sessions")
	assert.Equal(t, "The 3 most used of 4 apps used with another; 1 more only ever on their own.", m.summary())
	one, many := sessionWords(operatorPerson)
	assert.Equal(t, "b and a: together in 3 runs of the desktop, last 1 h ago\n3 of the 4 with b, 3 of the 9 with a", m.cellHover(1, 0, one, many, textNow))
	assert.Equal(t, "b and c: never in one run of the desktop", m.cellHover(1, 2, one, many, textNow))
	assert.Equal(t, "a: used in 9 runs of the desktop", m.cellHover(0, 0, one, many, textNow))

	cols := matrixColumns(&m, one, many)
	require.Len(t, cols, 4)
	i := 1
	cx := &cellCtx{now: textNow}
	assert.Equal(t, " 2  b", cols[0].cell(&i, cx).Text)
	assert.True(t, cols[1].cell(&i, cx).Filled)
	assert.False(t, cols[2].cell(&i, cx).Filled, "the diagonal is the app itself")
	assert.Empty(t, cols[3].cell(&i, cx).Text, "never together is blank")

	none := buildMatrix(&pc, operatorAgent, 3, shortApp)
	assert.Empty(t, none.apps)
	assert.Zero(t, none.alone)
}

// Without a choice the tab shows whoever has sessions, the person first.
func TestTogetherShowsWhoeverHasSessions(t *testing.T) {
	var st togetherState
	agents := pairsOf(operatorAgent, map[string]uint64{"a": 1}, nil)
	assert.Equal(t, operatorAgent, st.shownOperator(&agents))
	assert.Equal(t, operatorPerson, st.shownOperator(&pairCols{}))
	both := pairsOf(operatorAgent, map[string]uint64{"a": 1}, nil)
	both.Operator = append(both.Operator, operatorPerson)
	assert.Equal(t, operatorPerson, st.shownOperator(&both))
	st.operator = operatorPerson
	assert.Equal(t, operatorPerson, st.shownOperator(&agents), "a choice stands")
}

func TestLaunchesAndPartnersSections(t *testing.T) {
	var p page
	p.launches.state, p.partners.state = lensStateOk, lensStateOk
	assert.NotEmpty(t, launchesSection(&p).why)
	assert.NotEmpty(t, partnersSection(&p).why)
	p.launches.cols = launchCols{By: []string{"person", "app", "unknown"}, From: []string{"", "x/chat", ""}, Today: []uint64{1, 0, 0}, Week: []uint64{2, 1, 0},
		Month: []uint64{5, 1, 3}, LastMs: []int64{textNow.UnixMilli(), textNow.UnixMilli(), textNow.UnixMilli()}}
	s := launchesSection(&p)
	require.Equal(t, 3, s.n)
	text := func(s *section, col, row int) string { return s.cols[col].cell(&row, &cellCtx{now: textNow}).Text }
	assert.Equal(t, []string{"a person", "from chat", "not known"}, []string{text(&s, 0, 0), text(&s, 0, 1), text(&s, 0, 2)})
	assert.Equal(t, []string{"1", "2", "5"}, []string{text(&s, 1, 0), text(&s, 2, 0), text(&s, 3, 0)})
	assert.Empty(t, text(&s, 1, 1))

	p.partners.cols = partnerCols{With: []string{"x/play"}, Person: []uint64{3}, PersonAll: []uint64{7}, Agent: []uint64{0}, AgentAll: []uint64{2}, LastUsedMs: []int64{textNow.UnixMilli()}}
	s = partnersSection(&p)
	assert.Equal(t, []string{"play", "3 of 7", ""}, []string{text(&s, 0, 0), text(&s, 1, 0), text(&s, 2, 0)})
}
