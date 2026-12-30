package agent

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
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
	_, err = r.cli.Derive(ctx, DeriveRequest{Handle: child.Handle, Windows: true})
	assert.ErrorContains(t, err, "cannot widen", "a read-only child cannot derive a window-launching grandchild")
	grand, err := r.cli.Derive(ctx, DeriveRequest{Handle: child.Handle, Plan: "narrower", Calls: 1})
	require.NoError(t, err, "arbitrary-depth monotonic derivation succeeds")
	require.NoError(t, r.cli.Stop(ctx, grand.Handle))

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

// framesWhile draws every window of the rig until the test ends, as the
// window host does while a launch waits for a window to load.
// textOf reads a doc's text between frames, which write it.
func (inst *fakeHost) textOf(k uint64) string {
	inst.frameMu.Lock()
	defer inst.frameMu.Unlock()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.docs[k].text
}

func framesWhile(t *testing.T, r *rig) {
	t.Helper()
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
			r.host.mu.Lock()
			keys := slices.Collect(maps.Keys(r.host.engines))
			r.host.mu.Unlock()
			for _, k := range keys {
				r.host.frame(k)
			}
		}
	}()
}

// A sub-run's task derived with Windows opens windows within its parent's
// launches and works in them, and nowhere else (ADR-0412 §SD4, the second
// step).
func TestADerivedTaskOpensWindowsWithinItsParentsLaunches(t *testing.T) {
	r := newRig(t, true)
	framesWhile(t, r)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "work it out",
		Entries:  []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
		Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 2}}})
	require.NoError(t, err)

	plain, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "read"})
	require.NoError(t, err)
	_, err = r.cli.Launch(ctx, plain.Handle, "l0", "doc", "", nil)
	assert.ErrorContains(t, err, "reads only", "without Windows a derived task opens nothing")

	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "work", Windows: true})
	require.NoError(t, err)
	own, err := r.cli.Launch(ctx, child.Handle, "l1", "doc", "", nil)
	require.NoError(t, err)
	call := func(key string, instance uint64, op string, args string) Outcome {
		out, err := r.cli.Call(ctx, CallRequest{Handle: child.Handle, Instance: instance, Operation: op, Args: args, Key: key})
		require.NoError(t, err)
		return out
	}

	// In the window it opened: any query, and a per-instance command.
	assert.Equal(t, "completed", call("q1", own.Instance, "get_text", "{}").Phase)
	out := call("c1", own.Instance, "branch_text", "{}")
	assert.Contains(t, []string{"accepted", "applied", "rendered"}, out.Phase, out.Reason)
	for op, want := range map[string]string{
		"set_text":     "only commands declared per-instance; set_text declares unspecified",
		"export":       "makes no consequential command",
		"publish_text": "makes no consequential command",
	} {
		args := "{}"
		if op == "set_text" {
			args = `{"text":"x"}`
		}
		out := call("own-"+op, own.Instance, op, args)
		assert.Equal(t, "refused", out.Phase, op)
		assert.Contains(t, out.Reason, want, op)
	}
	// In the conversation's window: read-shared queries, as without Windows.
	assert.Equal(t, "completed", call("q2", r.docKey, "peek_text", "{}").Phase)
	out = call("c2", r.docKey, "branch_text", "{}")
	assert.Equal(t, "refused", out.Phase)
	assert.Contains(t, out.Reason, "reads only in its conversation's windows")
	assert.Contains(t, out.Reason, "open a window of your own")
	assert.Equal(t, "start", r.host.textOf(r.docKey))

	// Still no capture and no widening.
	_, err = r.cli.Request(ctx, GrantRequest{Handle: child.Handle, Plan: "more", Destinations: []string{"llm"}})
	assert.ErrorContains(t, err, "opens windows and works in them")
	grand, err := r.cli.Derive(ctx, DeriveRequest{Handle: child.Handle, Plan: "nested-work", Windows: true})
	require.NoError(t, err, "a window-capable child can derive a window-capable grandchild")
	require.NoError(t, r.cli.Stop(ctx, grand.Handle))

	// The launches are the parent's count: two in all, whoever opens.
	_, err = r.cli.Launch(ctx, g.Handle, "p1", "doc", "", nil)
	require.NoError(t, err)
	_, err = r.cli.Launch(ctx, child.Handle, "l2", "doc", "", nil)
	assert.ErrorContains(t, err, "opened every window")
	_, err = r.cli.Launch(ctx, child.Handle, "l3", "notepad", "", nil)
	assert.ErrorContains(t, err, `no app named "notepad"`)

	// The child's end passes its window to the parent, whose call there is
	// taken under the launch's mode; nothing is left to the person yet.
	require.NoError(t, r.cli.Stop(ctx, child.Handle))
	assert.Empty(t, r.svc.leftByTask(own.Instance))
	windows, err := r.cli.List(ctx, g.Handle)
	require.NoError(t, err)
	var keys []uint64
	for _, w := range windows {
		keys = append(keys, w.Instance)
	}
	assert.Contains(t, keys, own.Instance)
	// The parent has not read the window it was left, so it reads before
	// it writes, as in any window (ADR-0269 §SD5).
	pout, err := r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: own.Instance, Operation: "set_text", Args: `{"text":"unread"}`, Key: "p-u"})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		st, err := r.cli.Status(ctx, g.Handle, "p-u", 0)
		return err == nil && st.Phase == "conflict"
	}, 5*time.Second, 5*time.Millisecond, "an unread write ends in a conflict: %s", pout.Phase)
	pout, err = r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: own.Instance, Operation: "get_text", Args: "{}", Key: "p-r"})
	require.NoError(t, err)
	require.Equal(t, "completed", pout.Phase, pout.Reason)
	pout, err = r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: own.Instance, Operation: "set_text", Args: `{"text":"parent"}`, Key: "p-w"})
	require.NoError(t, err)
	assert.Contains(t, []string{"accepted", "applied", "rendered"}, pout.Phase, pout.Reason)
	require.Eventually(t, func() bool {
		return r.host.textOf(own.Instance) == "parent"
	}, 5*time.Second, 5*time.Millisecond, "the parent's write lands in the window it was left")
	// The conversation's own window stayed attached through the child's end.
	pout, err = r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "peek_text", Args: "{}", Key: "p-q"})
	require.NoError(t, err)
	assert.Equal(t, "completed", pout.Phase, pout.Reason)
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	assert.Equal(t, g.Task, r.svc.leftByTask(own.Instance), "with the parent's end it passes to the person")
}

// A derived task cannot have a change accepted for it: where the grant
// lets windows of an app be opened to observe, its command is refused, not
// held for the person.
func TestADerivedTasksCommandIsNeverHeldForThePerson(t *testing.T) {
	r := newRig(t, true)
	framesWhile(t, r)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "look", Launches: []GrantLaunch{{App: "doc", Mode: ModeObserve, Count: 1}}})
	require.NoError(t, err)
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Windows: true})
	require.NoError(t, err)
	own, err := r.cli.Launch(ctx, child.Handle, "l1", "doc", "", nil)
	require.NoError(t, err)
	out, err := r.cli.Call(ctx, CallRequest{Handle: child.Handle, Instance: own.Instance, Operation: "branch_text", Args: "{}", Key: "c1"})
	require.NoError(t, err)
	assert.Equal(t, "refused", out.Phase)
	assert.Contains(t, out.Reason, "a sub-run cannot ask the person")
	assert.False(t, out.Held)
}

// A window a derived task opens brings it the destinations the app
// declares for a launch, of those the parent holds, and no other; and the
// parent's ceiling binds the child as it stands, not as it stood.
func TestADerivedTasksReachIsItsWindowsAndItsCeilingIsItsParents(t *testing.T) {
	r := newRig(t, true)
	framesWhile(t, r)
	ctx := context.Background()
	const sql = app.AppIdT("github.com/x/apps/sql")
	require.NoError(t, r.svc.cfg.Registry.RegisterFactory(app.Manifest{Id: sql, Display: "Sql", Summary: "run sql",
		Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}, Operations: docOps.Catalog(),
		LaunchDestinations: func() []string { return []string{"clickhouse:db.example:8123"} }},
		func() (app.AppI, error) { return nil, nil }))
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "query",
		Destinations: []string{"clickhouse:db.example:8123", "llm"},
		Launches:     []GrantLaunch{{App: string(sql), Mode: ModeAct, Count: 1}}})
	require.NoError(t, err)
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Windows: true})
	require.NoError(t, err)
	epoch := func() uint64 {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		return r.svc.tasks[child.Handle].epoch
	}
	ok, _ := r.svc.AllowDestination(child.Task, epoch(), "clickhouse:db.example:8123")
	assert.False(t, ok, "before it opens a window the child reaches nothing")
	own, err := r.cli.Launch(ctx, child.Handle, "l1", string(sql), "", nil)
	require.NoError(t, err)
	ok, why := r.svc.AllowDestination(child.Task, epoch(), "clickhouse:db.example:8123")
	assert.True(t, ok, why)
	ok, _ = r.svc.AllowDestination(g.Task, func() uint64 {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		return r.svc.tasks[g.Handle].epoch
	}(), "llm")
	require.True(t, ok, "the parent holds llm")
	ok, _ = r.svc.AllowDestination(child.Task, epoch(), "llm")
	assert.False(t, ok, "the parent holds it, the app does not declare it for a launch: the child does not get it")

	// The person lowers the ceiling on the parent: the child's next command
	// is above it.
	r.svc.mu.Lock()
	r.svc.setCeiling(r.svc.tasks[g.Handle], Ceiling{Mode: ModeObserve, Effect: app.OperationEffectNone, Launch: false, Reach: ReachHost})
	r.svc.mu.Unlock()
	out, err := r.cli.Call(ctx, CallRequest{Handle: child.Handle, Instance: own.Instance, Operation: "branch_text", Args: "{}", Key: "c1"})
	require.NoError(t, err)
	assert.Equal(t, "refused", out.Phase, out.Reason)
	ok, _ = r.svc.AllowDestination(child.Task, epoch(), "clickhouse:db.example:8123")
	assert.False(t, ok, "the ceiling's reach binds the child's destinations too")
}

// What a derived task holds of its parent's follows the parent: a window
// the parent loses the child loses, a lowering made on the child stays on
// top of the parent's ceiling, and every task gives back exactly the
// attachments it made (ADR-0412 §SD4).
func TestADerivedTaskFollowsItsParent(t *testing.T) {
	r := newRig(t, true)
	framesWhile(t, r)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "work it out",
		Entries:  []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
		Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 3}}})
	require.NoError(t, err)
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "work", Windows: true})
	require.NoError(t, err)
	call := func(key string, instance uint64, op string) Outcome {
		out, err := r.cli.Call(ctx, CallRequest{Handle: child.Handle, Instance: instance, Operation: op, Args: "{}", Key: key})
		require.NoError(t, err)
		return out
	}
	own, err := r.cli.Launch(ctx, child.Handle, "l1", "doc", "", nil)
	require.NoError(t, err)

	// A moderator's lowering of the child holds at its next call, though
	// the child's ceiling is read from its parent at every call.
	_, err = r.moderator(true).ModerateCeiling(ctx, ModerateTarget{Task: child.Task}, Ceiling{Mode: ModeObserve}, "watch only")
	require.NoError(t, err)
	out := call("c1", own.Instance, "branch_text")
	assert.Equal(t, "refused", out.Phase, out.Reason)
	_, err = r.cli.Launch(ctx, child.Handle, "l2", "doc", "", nil)
	assert.Error(t, err, "a child lowered to observe opens nothing")
	pout, err := r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "peek_text", Args: "{}", Key: "p1"})
	require.NoError(t, err)
	assert.Equal(t, "completed", pout.Phase, "the parent was not lowered")

	// The parent loses its window: so does the child, whose own stays.
	assert.Equal(t, "completed", call("q1", r.docKey, "peek_text").Phase)
	require.NoError(t, r.cli.Detach(ctx, g.Handle, r.docKey))
	out = call("q2", r.docKey, "peek_text")
	assert.Equal(t, "refused", out.Phase, out.Reason)
	assert.Equal(t, "completed", call("q3", own.Instance, "get_text").Phase)
	assert.False(t, r.host.eng(r.docKey).Busy(), "parent and child gave back one attachment each")

	// The child's attachment to its own window becomes the parent's, and
	// goes with the parent.
	require.NoError(t, r.cli.Stop(ctx, child.Handle))
	assert.True(t, r.host.eng(own.Instance).Busy(), "the window passed on stays attached")
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	assert.False(t, r.host.eng(own.Instance).Busy())
}

// A window still opening when its sub-run ends goes where the sub-run's end
// would have sent it: to the parent's task, not to nobody.
func TestAWindowOpeningAsItsDerivedTaskEndsPassesToTheParent(t *testing.T) {
	r := newRig(t, true)
	framesWhile(t, r)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "work it out", Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 1}}})
	require.NoError(t, err)
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "work", Windows: true})
	require.NoError(t, err)
	r.host.mu.Lock()
	r.host.openAs = opwire.LoadOpening
	r.host.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := r.cli.Launch(ctx, child.Handle, "l1", "doc", "", nil)
		done <- err
	}()
	// The launch waits for the window to load; the child ends meanwhile.
	require.Eventually(t, func() bool {
		r.host.mu.Lock()
		defer r.host.mu.Unlock()
		return len(r.host.loads) > 0
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, r.cli.Stop(ctx, child.Handle))
	assert.Error(t, <-done, "the launch is not the ended task's")

	windows, err := r.cli.List(ctx, g.Handle)
	require.NoError(t, err)
	require.Len(t, windows, 1, "the window is the parent's")
	key := windows[0].Instance
	assert.Empty(t, r.svc.leftByTask(key))
	assert.True(t, r.host.eng(key).Busy(), "attached once, for the parent")
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	assert.Equal(t, g.Task, r.svc.leftByTask(key))
	assert.False(t, r.host.eng(key).Busy())
}

// The classes a derived task's call is judged by, without a host: reads in
// a window it opened, reads of its conversation's windows, and what the
// fork class none keeps back (ADR-0315 §SD5).
func TestWhatADerivedTaskMayCallByClass(t *testing.T) {
	parent := &task{callsBudget: 10, entries: map[uint64]*entry{7: {instance: 7}}}
	child := &task{parent: parent, windows: true, launched: map[uint64]bool{9: true}}
	theirs, own := &entry{instance: 7}, &entry{instance: 9}
	ok := phaseOutcome(opwire.PhaseAccepted, "")
	spec := func(class app.OperationClassE, fork app.OperationForkE) app.OperationSpec {
		return app.OperationSpec{Name: "op", Class: class, Fork: fork}
	}
	for _, c := range []struct {
		name   string
		spec   app.OperationSpec
		e      *entry
		reason string
	}{
		{"own window, query, no class", spec(app.OperationClassQuery, app.OperationForkUnspecified), own, ""},
		{"own window, external read", spec(app.OperationClassExternalRead, app.OperationForkReadShared), own, ""},
		{"own window, external read, no class", spec(app.OperationClassExternalRead, app.OperationForkUnspecified), own, ""},
		{"own window, query kept back", spec(app.OperationClassQuery, app.OperationForkNone), own, "declares the fork class none"},
		{"own window, external read kept back", spec(app.OperationClassExternalRead, app.OperationForkNone), own, "declares the fork class none"},
		{"their window, read-shared query", spec(app.OperationClassQuery, app.OperationForkReadShared), theirs, ""},
		{"their window, query, no class", spec(app.OperationClassQuery, app.OperationForkUnspecified), theirs, "only queries declared read-shared"},
		{"their window, external read", spec(app.OperationClassExternalRead, app.OperationForkReadShared), theirs, "reads outside the window; open a window of your own"},
		{"a window the parent lost", spec(app.OperationClassQuery, app.OperationForkReadShared), &entry{instance: 8}, "no longer holds this window"},
	} {
		out, _ := derivedCallOutcome(child, c.spec, c.e, ok, 0)
		if c.reason == "" {
			assert.Equal(t, opwire.PhaseAccepted, out.Phase, "%s: %s", c.name, out.Reason)
			continue
		}
		assert.Equal(t, opwire.PhaseRefused, out.Phase, c.name)
		assert.Contains(t, out.Reason, c.reason, c.name)
	}
}

// A moderator's lowering of a derived task is kept as given: it holds
// whatever its parent's ceiling was when it was made, and it takes nothing
// more from the child than it named (ADR-0300 §SD8, ADR-0412 §SD4).
func TestAModeratorsLoweringOfADerivedTaskOutlivesItsParentsCeiling(t *testing.T) {
	r := newRig(t, true)
	framesWhile(t, r)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "work it out",
		Entries:  []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
		Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 4}}})
	require.NoError(t, err)
	mod := r.moderator(true)
	watch, free := Ceiling{Mode: ModeObserve}, Unlimited()
	branch := func(handle string, key string, instance uint64) Outcome {
		out, err := r.cli.Call(ctx, CallRequest{Handle: handle, Instance: instance, Operation: "branch_text", Args: "{}", Key: key})
		require.NoError(t, err)
		return out
	}

	// Lowered to what its parent's ceiling already was: nothing changed
	// for the child then, and the lowering is kept all the same.
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "work", Windows: true})
	require.NoError(t, err)
	own, err := r.cli.Launch(ctx, child.Handle, "l1", "doc", "", nil)
	require.NoError(t, err)
	_, err = r.cli.Authority(ctx, g.Handle, &watch)
	require.NoError(t, err)
	_, err = mod.ModerateCeiling(ctx, ModerateTarget{Task: child.Task}, watch, "watch only")
	require.NoError(t, err)
	_, err = r.cli.Authority(ctx, g.Handle, &free)
	require.NoError(t, err)
	out := branch(child.Handle, "c1", own.Instance)
	assert.Equal(t, "refused", out.Phase, "the parent rose, the child's lowering stayed: %s", out.Reason)
	var ceiling string
	for _, row := range r.svc.Grants() {
		if row.Task == child.Task {
			ceiling = row.Ceiling
		}
	}
	assert.Equal(t, watch.Level().Code(), ceiling, "the grants table shows the child's ceiling as it stands")

	// A lowering that names only launches takes only launches, though the
	// parent was at observe when it was made.
	second, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "work", Windows: true})
	require.NoError(t, err)
	mine, err := r.cli.Launch(ctx, second.Handle, "l2", "doc", "", nil)
	require.NoError(t, err)
	_, err = r.cli.Authority(ctx, g.Handle, &watch)
	require.NoError(t, err)
	noLaunch := Unlimited()
	noLaunch.Launch = false
	_, err = mod.ModerateCeiling(ctx, ModerateTarget{Task: second.Task}, noLaunch, "no more windows")
	require.NoError(t, err)
	_, err = r.cli.Authority(ctx, g.Handle, &free)
	require.NoError(t, err)
	out = branch(second.Handle, "c2", mine.Instance)
	assert.Contains(t, []string{"accepted", "applied", "rendered"}, out.Phase, out.Reason)
	_, err = r.cli.Launch(ctx, second.Handle, "l3", "doc", "", nil)
	assert.Error(t, err, "it opens no more windows")
}

// Detaching a window from a task that queued nothing there leaves what the
// other tasks queued in it alone.
func TestADetachExpiresOnlyTheDetachedTasksCommands(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "edit", Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}})
	require.NoError(t, err)
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "read"})
	require.NoError(t, err)
	// No frame runs after the read: the parent's command stays queued.
	r.host.frame(r.docKey)
	out, err := r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "get_text", Args: "{}", Key: "r1"})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	out, err = r.cli.Call(ctx, CallRequest{Handle: g.Handle, Instance: r.docKey, Operation: "set_text", Args: `{"text":"kept"}`, Key: "w1"})
	require.NoError(t, err)
	require.Equal(t, "accepted", out.Phase, out.Reason)
	r.svc.mu.Lock()
	c := r.svc.tasks[child.Handle]
	r.svc.mu.Unlock()
	r.svc.detachEntry(c, r.docKey, "the person detached it", "person")
	r.host.frame(r.docKey)
	out, err = r.cli.Status(ctx, g.Handle, "w1", 0)
	require.NoError(t, err)
	assert.NotEqual(t, "expired", out.Phase, out.Reason)
	assert.Equal(t, "kept", r.host.textOf(r.docKey))
	assert.True(t, r.host.eng(r.docKey).Busy(), "the parent still holds the window")
	// An ended task's detach gives nothing back a second time.
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	r.svc.mu.Lock()
	p := r.svc.tasks[g.Handle]
	r.svc.mu.Unlock()
	other, err := r.cli.Request(ctx, GrantRequest{Plan: "another", Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeObserve}}})
	require.NoError(t, err)
	r.svc.detachEntry(p, r.docKey, "late", "person")
	assert.True(t, r.host.eng(r.docKey).Busy(), "the other task's attachment stays")
	require.NoError(t, r.cli.Stop(ctx, other.Handle))
	assert.False(t, r.host.eng(r.docKey).Busy())
}

// A launch that waits its turn opens nothing once its task has ended, and
// a derived task takes no call from the moment its parent ended.
func TestNothingOpensOrLandsForATaskThatEnded(t *testing.T) {
	const pace = 400 * time.Millisecond
	r := newRigWith(t, func(cfg *Config) { cfg.TestGrants, cfg.Pace = true, pace })
	framesWhile(t, r)
	ctx := context.Background()
	paced := Ceiling{Mode: ModeAct, Effect: app.OperationEffectRun, Launch: true}
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "work it out", Ceiling: &paced,
		Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 3}}})
	require.NoError(t, err)
	child, err := r.cli.Derive(ctx, DeriveRequest{Handle: g.Handle, Plan: "work", Windows: true})
	require.NoError(t, err)
	own, err := r.cli.Launch(ctx, child.Handle, "l1", "doc", "", nil)
	require.NoError(t, err)
	windows := func() int {
		r.host.mu.Lock()
		defer r.host.mu.Unlock()
		return len(r.host.engines)
	}
	before := windows()
	done := make(chan error, 1)
	go func() {
		_, err := r.cli.Launch(ctx, child.Handle, "l2", "doc", "", nil)
		done <- err
	}()
	// The second launch waits for its pace; the conversation's task ends.
	time.Sleep(pace / 4)
	require.NoError(t, r.cli.Stop(ctx, g.Handle))
	assert.Error(t, <-done)
	assert.Equal(t, before, windows(), "no window opened after the stop")

	// Between a parent's end and its children's, a child is not live.
	g2, err := r.cli.Request(ctx, GrantRequest{Plan: "again", Entries: []GrantEntry{{Instance: own.Instance, Mode: ModeAct}}})
	require.NoError(t, err)
	child2, err := r.cli.Derive(ctx, DeriveRequest{Handle: g2.Handle, Plan: "read"})
	require.NoError(t, err)
	r.svc.mu.Lock()
	r.svc.tasks[g2.Handle].revoked = "stopped"
	r.svc.mu.Unlock()
	out, err := r.cli.Call(ctx, CallRequest{Handle: child2.Handle, Instance: own.Instance, Operation: "peek_text", Args: "{}", Key: "q"})
	require.NoError(t, err)
	assert.Equal(t, "denied", out.Phase, out.Reason)
	assert.Contains(t, out.Reason, "its parent task ended")
	r.svc.mu.Lock()
	r.svc.tasks[g2.Handle].revoked = ""
	r.svc.mu.Unlock()
	require.NoError(t, r.cli.Stop(ctx, g2.Handle))
}
