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
	assert.Equal(t, []string{LaneRuleFarTurns, LaneRuleNear}, LaneRuleIds())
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
