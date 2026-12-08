package harness

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unfrozen lets a test register, and puts the registry back after it.
func unfrozen(t *testing.T) {
	laneRules.mu.Lock()
	saved, frozen := laneRules.reg, laneRules.frozen
	laneRules.reg = Registry[LaneRuleT]{}
	for _, id := range saved.Ids() {
		r, _ := saved.Lookup(id)
		_ = laneRules.reg.Add(id, r)
	}
	laneRules.frozen = false
	laneRules.mu.Unlock()
	t.Cleanup(func() {
		laneRules.mu.Lock()
		laneRules.reg, laneRules.frozen = saved, frozen
		laneRules.mu.Unlock()
	})
}

func question(purpose string, farConfigured bool, farClears bool) LaneQuestion {
	return LaneQuestion{Purpose: purpose, Lanes: []LaneView{
		{Id: "near", Configured: true, Local: true, Clears: true},
		{Id: "far", Configured: farConfigured, Clears: farClears},
	}}
}

func TestTheLaneRuleRegistryRefusesDuplicatesAndLateRegistration(t *testing.T) {
	unfrozen(t)
	assert.Equal(t, []string{LaneRuleFarPlans, LaneRuleFarTurns, LaneRuleNear, LaneRuleNearAsksFar}, LaneRuleIds())
	mine := func(LaneQuestion) (LaneAnswer, error) { return LaneAnswer{Lane: "far"}, nil }
	require.NoError(t, RegisterLaneRule("mine", mine))
	assert.Error(t, RegisterLaneRule("mine", mine), "a duplicate id")
	assert.Error(t, RegisterLaneRule(LaneRuleNear, mine), "a built-in's id")
	assert.Error(t, RegisterLaneRule("", mine))
	FreezeLaneRules()
	err := RegisterLaneRule("late", mine)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "before the harness builds its profile")
	_, ok := LookupLaneRule("late")
	assert.False(t, ok)
	_, ok = LookupLaneRule("mine")
	assert.True(t, ok)
}

func TestTheBuiltInRules(t *testing.T) {
	near, _ := LookupLaneRule(LaneRuleNear)
	a, err := near(question("chat/turn", true, true))
	require.NoError(t, err)
	assert.Equal(t, "near", a.Lane)

	farTurns, _ := LookupLaneRule(LaneRuleFarTurns)
	for _, c := range []struct {
		purpose          string
		configured, clrs bool
		want             string
	}{
		{"chat/turn", true, true, "far"},
		{"chat/subrun", true, true, "far"},
		{"chat/title", true, true, "near"},
		{"chat/summariser", true, true, "near"},
		{"chat/turn", false, false, "near"},
		{"chat/turn", true, false, "near"},
	} {
		q := question(c.purpose, c.configured, c.clrs)
		a, err = farTurns(q)
		require.NoError(t, err)
		assert.Equal(t, c.want, a.Lane, "%+v", c)
		assert.NotEmpty(t, a.Reason)
		assert.NoError(t, CheckLaneAnswer(q, a), "a built-in answers only a lane it may")
	}
}

func TestAnAnswerOutsideTheAdmittedLanesIsRefused(t *testing.T) {
	assert.Error(t, CheckLaneAnswer(question("chat/turn", false, false), LaneAnswer{Lane: "far"}), "not configured")
	assert.Error(t, CheckLaneAnswer(question("chat/turn", true, false), LaneAnswer{Lane: "far"}), "does not clear")
	assert.Error(t, CheckLaneAnswer(question("chat/turn", true, true), LaneAnswer{Lane: "mid"}), "no such lane")
	assert.NoError(t, CheckLaneAnswer(question("chat/turn", true, true), LaneAnswer{Lane: "far"}))
}

// Where each built-in rule sends each kind of call with both lanes
// configured and clearing, and that none answers a lane it may not when far
// is missing or does not clear.
func TestTheRulesByPurpose(t *testing.T) {
	want := map[string]map[string]string{
		LaneRuleNear:        {LanePurposeTurn: "near", LanePurposeSubrun: "near", LanePurposeConsult: "near", LanePurposeVerify: "near", "chat/title": "near"},
		LaneRuleFarTurns:    {LanePurposeTurn: "far", LanePurposeSubrun: "far", LanePurposeConsult: "far", LanePurposeVerify: "near", "chat/title": "near"},
		LaneRuleFarPlans:    {LanePurposeTurn: "far", LanePurposeSubrun: "near", LanePurposeConsult: "far", LanePurposeVerify: "near", "chat/title": "near"},
		LaneRuleNearAsksFar: {LanePurposeTurn: "near", LanePurposeSubrun: "near", LanePurposeConsult: "far", LanePurposeVerify: "far", "chat/title": "near"},
	}
	for id, byPurpose := range want {
		rule, ok := LookupLaneRule(id)
		require.True(t, ok, id)
		// The lane the rule gives the turn is the lane a sub-run's question
		// names as its turn's.
		turn, err := rule(question(LanePurposeTurn, true, true))
		require.NoError(t, err)
		for purpose, lane := range byPurpose {
			q := question(purpose, true, true)
			if purpose != LanePurposeTurn && purpose != "chat/title" {
				q.Depth, q.Turn = 1, turn.Lane
			}
			a, err := rule(q)
			require.NoError(t, err)
			assert.Equal(t, lane, a.Lane, "%s %s", id, purpose)
			assert.NotEmpty(t, a.Reason)
			for _, far := range [][2]bool{{false, false}, {true, false}} {
				q2 := question(purpose, far[0], far[1])
				q2.Depth, q2.Turn = q.Depth, "near"
				a2, err := rule(q2)
				require.NoError(t, err)
				assert.Equal(t, "near", a2.Lane, "%s %s without a far lane that clears", id, purpose)
				assert.NoError(t, CheckLaneAnswer(q2, a2))
			}
		}
	}
}

// A verifier checks another model's work when there is one: the lane its
// conversation's turn is not on, and that turn's own lane only when the
// other is missing or walled off.
func TestAVerifierGoesToTheOtherLane(t *testing.T) {
	rule, _ := LookupLaneRule(LaneRuleFarTurns)
	q := question(LanePurposeVerify, true, true)
	q.Depth, q.Turn = 1, "far"
	a, err := rule(q)
	require.NoError(t, err)
	assert.Equal(t, "near", a.Lane)

	q.Turn = "near"
	a, err = rule(q)
	require.NoError(t, err)
	assert.Equal(t, "far", a.Lane)

	q = question(LanePurposeVerify, true, false)
	q.Depth, q.Turn = 1, "near"
	a, err = rule(q)
	require.NoError(t, err)
	assert.Equal(t, "near", a.Lane, "far does not clear, so the turn's own lane checks")
	assert.Contains(t, a.Reason, "does not clear")
}
