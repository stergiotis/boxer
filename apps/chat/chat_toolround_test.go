package chat

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// appendLog is a store that records the kinds of each append it takes.
type appendLog struct {
	agentrun.StoreI
	mu      sync.Mutex
	appends []string
}

func (inst *appendLog) Append(ctx context.Context, entries []agentrun.Entry) (err error) {
	kinds := make([]string, 0, len(entries))
	for _, e := range entries {
		kinds = append(kinds, e.Kind.String())
	}
	inst.mu.Lock()
	inst.appends = append(inst.appends, strings.Join(kinds, "+"))
	inst.mu.Unlock()
	return inst.StoreI.Append(ctx, entries)
}

// toolAppends are the appends that hold an intent or an outcome.
func (inst *appendLog) toolAppends() (out []string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, a := range inst.appends {
		if strings.Contains(a, "intent") || strings.Contains(a, "outcome") {
			out = append(out, a)
		}
	}
	return
}

// A reply of three calls is recorded in four appends, not six: each
// outcome goes with the next call's intent. The entries and their order
// are those of one append per entry, so an intent is still recorded before
// its call and an outcome before the call after it.
func TestARepliesCallsShareTheirAppends(t *testing.T) {
	store := &appendLog{StoreI: agentrun.NewMemStore()}
	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		{FinishReason: "tool_calls", ToolCalls: []openaichat.ToolCall{
			{Id: "w1", Name: "artefact_write", Arguments: `{"title":"Drafting the plan","base_revision":0,"text":"# Plan\n"}`},
			{Id: "o1", Name: "artefact_outline", Arguments: `{"title":"Checking the outline"}`},
			{Id: "l1", Name: "artefact_lint", Arguments: `{"title":"Linting"}`}}},
		{Content: "written", FinishReason: "stop"},
	}}
	inst := appOver(t, model, store)
	inst.artefact = true
	require.True(t, inst.startTurn("draft a plan"))
	drainUntil(t, inst)
	settleTitle(t, inst)

	// The title job, started by the answer, records a call of its own
	// after the turn's.
	appends := store.toolAppends()
	require.GreaterOrEqual(t, len(appends), 4)
	assert.Equal(t, []string{"intent", "outcome+intent", "outcome+intent", "outcome"}, appends[:4])
	var kinds, names []string
	for _, e := range inst.coord.journalNow().Entries() {
		if e.Kind == agentrun.KindIntent || e.Kind == agentrun.KindOutcome {
			kinds = append(kinds, e.Kind.String())
			names = append(names, e.Name)
		}
	}
	require.GreaterOrEqual(t, len(kinds), 6)
	assert.Equal(t, []string{"intent", "outcome", "intent", "outcome", "intent", "outcome"}, kinds[:6])
	assert.Equal(t, []string{"artefact_write", "w1", "artefact_outline", "o1", "artefact_lint", "l1"}, names[:6])
	head, _ := inst.conv.art.head()
	assert.Equal(t, 1, head, "the write was made")
}
