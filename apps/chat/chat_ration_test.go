package chat

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/ration"
	"github.com/stergiotis/boxer/public/keelson/runtime/moderator"
)

// refusingModel refuses its first calls with the given errors, then passes
// them on.
type refusingModel struct {
	completerI
	refusals []error
	calls    int
}

func (inst *refusingModel) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	inst.calls++
	if inst.calls <= len(inst.refusals) {
		return llm.Response{}, inst.refusals[inst.calls-1]
	}
	return inst.completerI.Complete(ctx, req)
}

func slowed(after time.Duration) error {
	return &llm.RefusedError{Reason: "slow", Rule: moderator.RulePrefix + "slow/3", Refusal: ration.RefusalWait, RetryAfter: after}
}

// A call the moderator slows is sent again after the wait the refusal
// names, in the same round and the same step.
func TestTurnWaitsOutARateRule(t *testing.T) {
	coord, cli, req := questionsRig(t, &scriptedModel{})
	model := &refusingModel{completerI: cli, refusals: []error{slowed(20 * time.Millisecond), slowed(20 * time.Millisecond)}}
	res, err := runTurn(context.Background(), model, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, "nothing more", res.final.Content)
	assert.Equal(t, 3, model.calls)
	require.Len(t, res.steps, 1)
	s := res.steps[0]
	assert.GreaterOrEqual(t, s.heldFor, 40*time.Millisecond)
	assert.Empty(t, s.held)
	assert.False(t, s.failed)
}

// A refusal that says to stop, one whose wait is too long, one without a
// time and the last of too many in a row end the turn.
func TestTurnDoesNotWaitOutOtherRefusals(t *testing.T) {
	stop := &llm.RefusedError{Reason: "spent", Rule: "b", Refusal: ration.RefusalStop, RetryAfter: time.Millisecond}
	many := make([]error, rationWaitsMax+1)
	for i := range many {
		many[i] = slowed(time.Millisecond)
	}
	for name, c := range map[string]struct {
		refusals []error
		calls    int
	}{
		"stop":     {[]error{stop}, 1},
		"too long": {[]error{slowed(rationWaitMax + time.Second)}, 1},
		"no time":  {[]error{&llm.RefusedError{Reason: "queue", Rule: "lane", Refusal: ration.RefusalWait}}, 1},
		"no rule":  {[]error{&llm.RefusedError{Reason: "no model"}}, 1},
		"too many": {many, rationWaitsMax + 1},
	} {
		t.Run(name, func(t *testing.T) {
			coord, cli, req := questionsRig(t, &scriptedModel{})
			model := &refusingModel{completerI: cli, refusals: c.refusals}
			_, err := runTurn(context.Background(), model, coord, req, nil)
			var refused *llm.RefusedError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, c.calls, model.calls)
		})
	}
}

// The moderator's rule spent by calls still in flight names no time; the
// call waits all the same.
func TestRationWaitWithoutATime(t *testing.T) {
	account := ration.Selector{Kind: ration.AccountKindInstance, Key: "3"}
	l := ration.NewLedger()
	require.NoError(t, l.Set(ration.Rule{Id: moderator.RulePrefix + "slow/3", Select: account, Kind: ration.RuleKindRate,
		Quantity: ration.QuantityCalls, Limit: 1, Window: time.Minute, Author: "m"}))
	r := ration.Request{Chain: ration.Chain{App: "chat", Instance: 3}}
	d, _ := l.Admit(context.Background(), r)
	require.Equal(t, ration.OutcomeAdmitted, d.Outcome)
	d, _ = l.Admit(context.Background(), r)
	require.Equal(t, ration.RefusalWait, d.Refusal)
	require.Zero(t, d.RetryAfter)
	wait, _, ok := rationWait(&llm.RefusedError{Reason: d.Reason, Refusal: d.Refusal, Rule: d.Rule, RetryAfter: d.RetryAfter})
	assert.True(t, ok)
	assert.Equal(t, rationWaitUntimed, wait)
}

// Cancel ends the wait, and the turn reads as cancelled, not refused.
func TestCancelEndsTheWait(t *testing.T) {
	coord, cli, req := questionsRig(t, &scriptedModel{})
	model := &refusingModel{completerI: cli, refusals: []error{slowed(time.Minute)}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		var ver uint64
		for ctx.Err() == nil {
			steps, now, changed := coord.steps.snapshot(ver)
			ver = now
			if changed && len(steps) == 1 && steps[0].held != "" {
				cancel()
			}
			time.Sleep(time.Millisecond)
		}
	}()
	_, err := runTurn(ctx, model, coord, req, nil)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, "cancelled", failureOf(err).kind)
	assert.Equal(t, 1, model.calls)
}

func TestHeldStepLines(t *testing.T) {
	s := &turnStep{kind: stepModel, started: time.Now(), held: "slowed by the moderator", resumeAt: time.Now().Add(43 * time.Second)}
	for _, line := range []string{modelPhase(s), stepLine(s), readerStepLine(s)} {
		assert.Contains(t, line, "slowed by the moderator, resuming in 43 s")
	}
	c := &turnStep{kind: stepCompact, name: "summarising", started: time.Now(), held: s.held, resumeAt: s.resumeAt}
	assert.Contains(t, readerStepLine(c), "slowed by the moderator, resuming in 43 s")
	done := &turnStep{kind: stepModel, done: true, took: 50 * time.Second, heldFor: 43 * time.Second}
	for _, line := range []string{stepLine(done), readerStepLine(done)} {
		assert.Contains(t, line, "held back by the host for 43")
	}
}

// The words are read from refusals as the ledger writes them for the rules
// the moderator sets, so a change of either wording shows here.
func TestRefusalWords(t *testing.T) {
	now := time.Now()
	account := ration.Selector{Kind: ration.AccountKindInstance, Key: "3"}
	refuse := func(r ration.Rule) *llm.RefusedError {
		l := ration.NewLedger()
		require.NoError(t, l.Set(r))
		for range 3 {
			d, ticket := l.Admit(context.Background(), ration.Request{Chain: ration.Chain{App: "chat", Instance: 3}})
			if d.Outcome == ration.OutcomeRefused {
				return &llm.RefusedError{Reason: d.Reason, Refusal: d.Refusal, Rule: d.Rule, RetryAfter: d.RetryAfter}
			}
			l.Settle(ticket, ration.Usage{ration.QuantityCalls: 1})
		}
		t.Fatal("nothing was refused")
		return nil
	}
	reason := moderator.SignalRepeat.String() + ": list on window 0 with the same arguments 3 times within 10m0s"
	slow := refuse(ration.Rule{Id: moderator.RulePrefix + "slow/3", Select: account, Kind: ration.RuleKindRate, Quantity: ration.QuantityCalls,
		Limit: 1, Window: time.Minute, Author: "m", Reason: reason})
	assert.Equal(t, "the host's moderator, which watches for loops, slowed this window's model calls because the model made the same call several times; the next call may go out at "+
		now.Add(slow.RetryAfter).Format("15:04:05"), refusalWords(slow, now))

	deny := refuse(ration.Rule{Id: moderator.RulePrefix + "deny/3", Select: account, Kind: ration.RuleKindDeny, Author: "m", Reason: reason})
	assert.Equal(t, "the host's moderator, which watches for loops, stopped this window's model calls for a while because the model made the same call several times",
		refusalWords(deny, now))

	other := refuse(ration.Rule{Id: "daily", Select: account, Kind: ration.RuleKindBudget, Quantity: ration.QuantityCalls, Limit: 1, Window: time.Hour, Author: "person"})
	assert.Contains(t, refusalWords(other, now), "a usage rule of this host held the model call back; the next call may go out at ")
	assert.Contains(t, refusalWords(other, now), other.Reason, "a rule the chat does not know is quoted")

	plain := &llm.RefusedError{Reason: "no model is configured"}
	assert.Equal(t, plain.Reason, failureReason(fmt.Errorf("call: %w", plain)))
	assert.Contains(t, failureOf(errors.Join(slow)).detail, `"moderator/slow/3"`, "the details keep the rule")
}
