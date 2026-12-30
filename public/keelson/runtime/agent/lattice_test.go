package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

func genRawCeiling(t *rapid.T, label string) Ceiling {
	return Ceiling{
		Mode:    ModeE(rapid.IntRange(int(ModeUnspecified), int(ModeAct)).Draw(t, label+"_mode")),
		Effect:  app.OperationEffectE(rapid.IntRange(int(app.OperationEffectNone), int(app.OperationEffectConsequential)).Draw(t, label+"_effect")),
		Launch:  rapid.Bool().Draw(t, label+"_launch"),
		Desktop: rapid.Bool().Draw(t, label+"_desktop"),
		Reach:   ReachE(rapid.IntRange(int(ReachHost), int(ReachNetwork)).Draw(t, label+"_reach")),
		Unpaced: rapid.Bool().Draw(t, label+"_unpaced"),
	}
}

func ceilingLeq(a, b Ceiling) bool {
	return a.Mode <= b.Mode &&
		a.Effect <= b.Effect &&
		(!a.Launch || b.Launch) &&
		(!a.Desktop || b.Desktop) &&
		a.Reach <= b.Reach &&
		(!a.Unpaced || b.Unpaced)
}

// Verifies that (Ceiling/normal, lowerOf) forms a bounded meet-semilattice and
// enforces ObserveIsPureRead (ADR-0438 §SD3).
func TestCeilingLatticeAxioms(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		a := genRawCeiling(rt, "a")
		b := genRawCeiling(rt, "b")
		c := genRawCeiling(rt, "c")

		// Projection idempotence.
		na := a.normal()
		if na.normal() != na {
			rt.Fatalf("normal not idempotent: %+v -> %+v", na, na.normal())
		}
		// ObserveIsPureRead: ModeObserve never carries side effects, launch,
		// desktop arrangement, wider reach, or unpaced execution.
		if na.Mode == ModeObserve {
			if na.Effect != app.OperationEffectNone || na.Launch || na.Desktop || na.Reach != ReachHost || na.Unpaced {
				rt.Fatalf("ObserveIsPureRead violated: %+v", na)
			}
			if na.Level() != LevelRead {
				rt.Fatalf("ModeObserve level = %v, want LevelRead", na.Level())
			}
		}
		// Commutativity, associativity, idempotence, bounds, monotonicity.
		ab := lowerOf(a, b)
		ba := lowerOf(b, a)
		if ab != ba {
			rt.Fatalf("lowerOf not commutative: %+v != %+v", ab, ba)
		}
		if lowerOf(ab, c) != lowerOf(a, lowerOf(b, c)) {
			rt.Fatalf("lowerOf not associative")
		}
		if lowerOf(a, a) != na {
			rt.Fatalf("lowerOf not idempotent: %+v != %+v", lowerOf(a, a), na)
		}
		if lowerOf(a, Ceiling{}) != (Ceiling{}) {
			rt.Fatalf("bottom element violated")
		}
		if lowerOf(a, Unlimited()) != na {
			rt.Fatalf("top element violated: %+v != %+v", lowerOf(a, Unlimited()), na)
		}
		if !ceilingLeq(ab, na) || !ceilingLeq(ab, b.normal()) {
			rt.Fatalf("meet not lower bound: %+v not <= %+v, %+v", ab, na, b.normal())
		}
	})
}

// Verifies DestinationCap parsing, validation, conservative unknown reach, and
// symmetric delimiter-bounded prefix matching.
func TestDestinationCapProperties(t *testing.T) {
	// Malformed known classes are rejected.
	for _, bad := range []string{"", "clickhouse:", "clickhouse:  ", "clickhouse-session:", "publish:", "publish:1abc", "expose:a-b", "notify:", "keelson:", "git:", "http:", "git:../etc/passwd", "publish:ok..bad"} {
		_, err := ParseDestination(bad)
		assert.Error(t, err, "expected refusal for %q", bad)
	}
	// Unknown classes parse conservatively as ReachNetwork.
	dc, err := ParseDestination("future:something")
	require.NoError(t, err)
	assert.Equal(t, DestKindUnknown, dc.Kind)
	assert.Equal(t, ReachNetwork, dc.Reach())
	assert.True(t, dc.Matches("future:something"))
	assert.False(t, dc.Matches("future:something_else"))

	// Symmetric delimiter-bounded consent prefix matching.
	pub, err := ParseDestination("publish:pub")
	require.NoError(t, err)
	assert.Equal(t, DestKindConsent, pub.Kind)
	assert.Equal(t, ReachHost, pub.Reach())
	assert.True(t, pub.Matches("publish:pub"))
	assert.True(t, pub.Matches("publish:pub_report"))
	assert.True(t, pub.Matches("publish:pub__items"))
	assert.False(t, pub.Matches("publish:public_secrets"), "mid-token prefix match must be rejected")
	assert.False(t, pub.Matches("publish:pub2"), "mid-token digit continuation must be rejected")
	assert.False(t, pub.Matches("expose:pub_report"), "wrong class must not match")

	// Property: a consent prefix never matches a mid-token alphanumeric continuation.
	rapid.Check(t, func(rt *rapid.T) {
		head := rapid.StringMatching(`[a-z]{2,8}`).Draw(rt, "head")
		cont := rapid.StringMatching(`[a-z0-9]{1,6}`).Draw(rt, "cont")
		cap, perr := ParseDestination("publish:" + head)
		if perr != nil {
			rt.Fatalf("unexpected parse error: %v", perr)
		}
		if cap.Matches("publish:" + head + cont) {
			rt.Fatalf("mid-token continuation matched: %q matched %q", cap.String(), "publish:"+head+cont)
		}
		if !cap.Matches("publish:" + head + "_" + cont) {
			rt.Fatalf("underscore-delimited extension did not match: %q vs %q", cap.String(), "publish:"+head+"_"+cont)
		}
	})
}

// Verifies arbitrary-depth (d = 1, 2, 3) monotonic derivation: budget counts up
// the full ancestor chain, widening is refused at every depth, ceiling and op
// masks narrow strictly, and revoking root atomically revokes every descendant
// (including under concurrent calls with -race).
func TestArbitraryDepthDeriveMonotonicity(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{
		Plan:         "root task",
		Calls:        10,
		Entries:      []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
		Destinations: []string{"keelson:windows", "clickhouse:127.0.0.1:8123"},
	})
	require.NoError(t, err)

	// Depth 1: restrict to peek_text and keelson:windows, 5 calls.
	d1, err := r.cli.Derive(ctx, DeriveRequest{
		Handle:       g.Handle,
		Plan:         "depth-1",
		Calls:        5,
		Instances:    []uint64{r.docKey},
		Operations:   []string{"peek_text"},
		Destinations: []string{"keelson:windows"},
	})
	require.NoError(t, err)

	// Depth 2 cannot widen operations, instances, destinations, or windows.
	_, err = r.cli.Derive(ctx, DeriveRequest{Handle: d1.Handle, Operations: []string{"get_text"}})
	assert.ErrorContains(t, err, "outside the parent")
	_, err = r.cli.Derive(ctx, DeriveRequest{Handle: d1.Handle, Instances: []uint64{999}})
	assert.ErrorContains(t, err, "parent task does not hold")
	_, err = r.cli.Derive(ctx, DeriveRequest{Handle: d1.Handle, Destinations: []string{"clickhouse:127.0.0.1:8123"}})
	assert.ErrorContains(t, err, "not in the parent")
	_, err = r.cli.Derive(ctx, DeriveRequest{Handle: d1.Handle, Windows: true})
	assert.ErrorContains(t, err, "cannot widen")

	// Depth 2 valid narrowing: 3 calls, shorter duration, same op.
	d2, err := r.cli.Derive(ctx, DeriveRequest{
		Handle:     d1.Handle,
		Plan:       "depth-2",
		Calls:      3,
		Operations: []string{"peek_text"},
		Duration:   5 * time.Minute,
	})
	require.NoError(t, err)

	// Depth 3 valid narrowing: 2 calls.
	d3, err := r.cli.Derive(ctx, DeriveRequest{
		Handle: d2.Handle,
		Plan:   "depth-3",
		Calls:  2,
	})
	require.NoError(t, err)

	// Call at depth 3 counts against d3, d2, d1, and root.
	out, err := r.cli.Call(ctx, CallRequest{Handle: d3.Handle, Instance: r.docKey, Operation: "peek_text", Args: "{}", Key: "d3-q1"})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)

	r.svc.mu.Lock()
	assert.Equal(t, 1, r.svc.tasks[d3.Handle].callsUsed)
	assert.Equal(t, 1, r.svc.tasks[d2.Handle].callsUsed)
	assert.Equal(t, 1, r.svc.tasks[d1.Handle].callsUsed)
	assert.Equal(t, 1, r.svc.tasks[g.Handle].callsUsed)
	r.svc.mu.Unlock()

	// Concurrent root Stop racing against depth-3 calls must be race-free and
	// leave every descendant revoked.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = r.cli.Stop(ctx, g.Handle)
	}()
	go func() {
		defer wg.Done()
		_, _ = r.cli.Call(ctx, CallRequest{Handle: d3.Handle, Instance: r.docKey, Operation: "peek_text", Args: "{}", Key: "d3-race"})
	}()
	wg.Wait()

	after, err := r.cli.Call(ctx, CallRequest{Handle: d3.Handle, Instance: r.docKey, Operation: "peek_text", Args: "{}", Key: "d3-after"})
	require.NoError(t, err)
	assert.Equal(t, "denied", after.Phase, "stopping root must end depth-3 grandchild")
}

// Verifies coordinator event isolation: a coordinator holds a bus subscription
// cap only for its own alias (runtime.agent.event.<alias>.*) and is refused by
// the bus if it attempts to subscribe to another coordinator's task events.
func TestCoordinatorEventIsolation(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)

	// Owning coordinator subscribes cleanly on its own alias-scoped subject.
	unsub, err := r.cli.SubscribeEvents(g.Task, func(Event) {})
	require.NoError(t, err)
	defer unsub()

	// Another coordinator with ClientCaps("test.other", ...) cannot subscribe to
	// test.coordinator's task event subject.
	otherBus := r.bus.NewClient("test.other", ClientCaps("test.other", "other coordinator"))
	_, err = otherBus.Subscribe(EventSubjectFor("test.coordinator", g.Task), func(*app.Msg) {})
	assert.ErrorIs(t, err, inprocbus.ErrPermissionViolation)
}

// Verifies unified dual-lattice DIFC label propagation across derived task
// hierarchies (ADR-0438 §SD4): when a depth-2 derived child reads untrusted
// content at TierAmber, both integrity (LevelExternal) and confidentiality
// (TierAmber) propagate monotonically up through every ancestor to root, gating
// root's standing consequential consent (Law L15) and raising minted link labels.
func TestDerivedTaskLabelPropagatesToAncestors(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	root, err := r.cli.Request(ctx, GrantRequest{
		Plan:         "root-label",
		Conversation: "conv-label-prop",
		Calls:        20,
		Destinations: []string{"publish:report_"},
		Entries:      []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
	})
	require.NoError(t, err)

	mid, err := r.cli.Derive(ctx, DeriveRequest{Handle: root.Handle, Plan: "mid", Calls: 10})
	require.NoError(t, err)
	leaf, err := r.cli.Derive(ctx, DeriveRequest{Handle: mid.Handle, Plan: "leaf", Calls: 5})
	require.NoError(t, err)

	// Leaf executes peek_text (Untrusted=true, Fork=ReadShared) at TierAmber and reads result.
	out, err := r.cli.Call(ctx, CallRequest{
		Handle: leaf.Handle, Instance: r.docKey, Operation: "peek_text", Args: "{}", Key: "leaf-q1",
		Tier: uint8(agentrun.TierAmber),
	})
	require.NoError(t, err)
	require.Equal(t, "completed", out.Phase, out.Reason)
	_, err = r.cli.Read(ctx, leaf.Handle, out.ResultRef)
	require.NoError(t, err)

	// Verify TaskLabel on leaf, mid, and root all carry LevelExternal and TierAmber.
	for _, id := range []string{leaf.Task, mid.Task, root.Task} {
		lbl, ok := r.svc.TaskLabel(id)
		require.True(t, ok, "task %s should be live", id)
		assert.GreaterOrEqual(t, lbl.Level, agentrun.LevelExternal, "task %s must inherit taint", id)
		assert.Equal(t, agentrun.TierAmber, lbl.Tier, "task %s must inherit AMBER tier", id)
	}

	// Standing consequential consent on root is now gated by propagated taint (Law L15),
	// and linkRecord on root inherits both LevelExternal and TierAmber.
	r.svc.mu.Lock()
	rootTask := r.svc.tasks[root.Handle]
	assert.True(t, r.svc.tainted(rootTask))
	rec, _, _, why := r.svc.linkRecord(rootTask, wireMakeLink{Target: LinkTargetWindow, Window: r.docKey, Tier: 0})
	r.svc.mu.Unlock()
	require.Empty(t, why)
	assert.Equal(t, applink.LevelOtherModel, rec.AuthorLevel)
	assert.Equal(t, uint8(agentrun.TierAmber), rec.AuthorTier)
}

// Regression tests for independent adversarial review findings:
//  1. Two coordinators sharing the same DerivedAlias ("chat") have disjoint event patterns.
//  2. DestinationCap rejects whitespace, empty class, "llm:<val>", classifies "git:" as
//     DestKindConsent, and requires DestKindConsent in MatchesConsentValue.
//  3. Fresh grant requests (r.task == nil) on an already-tainted conversation are recognized
//     as tainted by requestTainted.
//  4. Held-call mode/budget widenings do NOT clear e.ops restrictions.
//  5. Talk-only Ceiling{} refuses list and turn.
func TestAgentReviewHardeningRegressions(t *testing.T) {
	// 1. Disjoint event namespaces for colliding DerivedAlias().
	assert.NotEqual(t, EventsPatternFor("github.com/orgA/chat"), EventsPatternFor("github.com/orgB/chat"))
	assert.NotEqual(t, EventSubjectFor("github.com/orgA/chat", "t1"), EventSubjectFor("github.com/orgB/chat", "t1"))
	assert.Empty(t, EventsPatternFor("bad*app"))

	// 2. DestinationCap strict validation and kind checking.
	for _, bad := range []string{"", "   ", " llm", "llm:extra", ":val", "publish:bad..path"} {
		_, err := ParseDestination(bad)
		assert.Error(t, err, "expected ParseDestination(%q) to fail", bad)
	}
	gitCap, err := ParseDestination("git:/srv/repo")
	require.NoError(t, err)
	assert.Equal(t, DestKindConsent, gitCap.Kind)
	assert.True(t, gitCap.MatchesConsentValue("git", "/srv/repo/sub"))
	httpCap, err := ParseDestination("http:maps")
	require.NoError(t, err)
	assert.Equal(t, DestKindExact, httpCap.Kind)
	assert.False(t, httpCap.MatchesConsentValue("http", "maps"), "DestKindExact must not match consent values")

	// 3. Fresh grant request (r.task == nil) on tainted conversation reports tainted.
	r := newRig(t, true)
	ctx := context.Background()
	g, err := r.cli.Request(ctx, GrantRequest{
		Plan:         "taint-conv",
		Conversation: "conv-tainted",
		Entries:      []GrantEntry{{Instance: r.docKey, Mode: ModeObserve, Operations: []string{"get_text"}}},
	})
	require.NoError(t, err)
	r.svc.mu.Lock()
	tk := r.svc.tasks[g.Handle]
	r.svc.joinLabelLocked(tk, agentrun.Label{Level: agentrun.LevelExternal})
	freshReq := &request{actor: tk.actor, actorInstance: tk.actorInstance, conversation: "conv-tainted"}
	assert.True(t, r.svc.requestTainted(freshReq), "fresh request on tainted conversation must report tainted")

	// 4. Held-call mode widening does NOT wipe e.ops.
	heldReq := &request{
		state:  reqStatePending,
		task:   tk,
		held:   &held{need: needMode},
		share:  map[uint64]bool{r.docKey: true},
		mode:   map[uint64]ModeE{r.docKey: ModeAct},
		wanted: map[uint64]ModeE{r.docKey: ModeAct},
	}
	r.svc.approveAs(heldReq, "person", "test")
	assert.Equal(t, []string{"get_text"}, tk.entries[r.docKey].ops, "held-call mode widening must preserve e.ops")
	r.svc.mu.Unlock()

	// 5. Talk-only ceiling refuses list and turn.
	talk := Ceiling{}
	_, err = r.cli.Authority(ctx, g.Handle, &talk)
	require.NoError(t, err)
	_, err = r.cli.List(ctx, g.Handle)
	require.Error(t, err)
	_, err = r.cli.Turn(ctx, g.Handle)
	require.Error(t, err)
}
