package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A sub-run's task only narrows its parent's grant (ADR-0412 §SD4).
func TestADerivedTaskOnlyNarrowsItsParent(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	ctx := context.Background()
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "count the words", Calls: 3})
	require.NoError(t, err)
	require.NotEmpty(t, child.Handle)
	call := func(key string, op string, args string) Outcome {
		out, err := r.cli.Call(ctx, CallRequest{Handle: child.Handle, Instance: r.docKey, Operation: op, Args: args, Key: key})
		require.NoError(t, err)
		return out
	}

	ok := call("q1", "peek_text", "{}")
	assert.Equal(t, "completed", ok.Phase, ok.Reason)
	// The real read path: the query's spec marks its result untrusted, and
	// the child's read returns it so (ADR-0269 §SD7).
	read, err := r.cli.Read(ctx, child.Handle, ok.ResultRef)
	require.NoError(t, err)
	assert.True(t, read.Untrusted)
	assert.JSONEq(t, `{"text":"start"}`, read.Text)
	for op, want := range map[string]string{
		"set_text":    "is not a query",
		"branch_text": "is not a query",
		"get_text":    "declared read-shared",
		"export":      "is not a query",
	} {
		args := "{}"
		if op == "set_text" {
			args = `{"text":"x"}`
		}
		out := call("k-"+op, op, args)
		assert.Equal(t, "refused", out.Phase, op)
		assert.Contains(t, out.Reason, want, op)
	}
	assert.Equal(t, "start", r.host.docs[7].text, "nothing changed the parent's window")

	// No launch, capture or widening.
	_, err = r.cli.Launch(ctx, child.Handle, "l1", string(docAppId), "", nil)
	assert.ErrorContains(t, err, "reads only")
	cap, err := r.cli.Capture(ctx, child.Handle, r.docKey, Asked{})
	if err == nil {
		assert.Contains(t, cap.Reason, "reads only")
	} else {
		assert.ErrorContains(t, err, "reads only")
	}
	_, err = r.cli.Request(ctx, GrantRequest{Handle: child.Handle, Plan: "more", Destinations: []string{"llm"}})
	assert.ErrorContains(t, err, "reads only")
	_, err = r.cli.Derive(ctx, DeriveRequest{Handle: child.Handle})
	assert.Error(t, err, "depth is one: a sub-run derives nothing")

	// The grant row names the parent; calls count against both.
	var parentUsed, childUsed int32
	var parentRow string
	for _, row := range r.svc.Grants() {
		switch row.Task {
		case child.Task:
			parentRow, childUsed = row.Parent, row.CallsUsed
		case g.Task:
			parentUsed = row.CallsUsed
		}
	}
	assert.Equal(t, g.Task, parentRow)
	assert.Equal(t, int32(1), childUsed)
	assert.Equal(t, int32(1), parentUsed, "the child's admitted query counts against the parent too")

	// The parent's end ends the child.
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	out := call("q2", "peek_text", "{}")
	assert.Equal(t, "denied", out.Phase, out.Reason)
	for _, row := range r.svc.Grants() {
		if row.Task == child.Task {
			assert.NotEmpty(t, row.Revoked)
		}
	}
}
