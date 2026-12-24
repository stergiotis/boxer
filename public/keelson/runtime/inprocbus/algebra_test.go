package inprocbus

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/audit"
)

// ADR-0438 §SD2: exact bitmask direction algebra, concrete-publish wildcard
// rejection, invalid direction rejection, and wildcard-safe _INBOX Sub guard.
func TestSubjectAllowed_AlgebraicProperties(t *testing.T) {
	// Separate Pub + Sub caps combine as an exact bitmask union for Both.
	split := []app.SubjectFilter{
		{Pattern: "runtime.fs.dialog.read", Direction: app.CapDirectionPub},
		{Pattern: "runtime.fs.dialog.read", Direction: app.CapDirectionSub},
	}
	assert.True(t, SubjectAllowed(split, "runtime.fs.dialog.read", app.CapDirectionPub))
	assert.True(t, SubjectAllowed(split, "runtime.fs.dialog.read", app.CapDirectionSub))
	assert.True(t, SubjectAllowed(split, "runtime.fs.dialog.read", app.CapDirectionBoth))

	// CapDirectionUnspecified and out-of-range directions are always rejected.
	full := []app.SubjectFilter{{Pattern: ">", Direction: app.CapDirectionBoth}}
	assert.False(t, SubjectAllowed(full, "runtime.fs.dialog.read", app.CapDirectionUnspecified))
	assert.False(t, SubjectAllowed(full, "runtime.fs.dialog.read", app.CapDirectionE(4)))
	assert.False(t, SubjectAllowed(full, "runtime.fs.dialog.read", app.CapDirectionE(255)))

	// Unspecified cap in slice grants nothing.
	unspec := []app.SubjectFilter{{Pattern: ">", Direction: app.CapDirectionUnspecified}}
	assert.False(t, SubjectAllowed(unspec, "runtime.fs.dialog.read", app.CapDirectionPub))
	assert.False(t, SubjectAllowed(unspec, "runtime.fs.dialog.read", app.CapDirectionSub))

	// Concrete publish rejects wildcards even under ">".
	assert.False(t, SubjectAllowed(full, "runtime.fs.>", app.CapDirectionPub))
	assert.False(t, SubjectAllowed(full, "runtime.fs.*", app.CapDirectionPub))
	assert.False(t, SubjectAllowed(full, "*", app.CapDirectionPub))
	assert.False(t, SubjectAllowed(full, ">", app.CapDirectionPub))

	// Subscribing to any pattern overlapping _INBOX (including ">" and "*") is always refused.
	for _, pat := range []string{"_INBOX", "_INBOX.>", "_INBOX.*", "_INBOX.abc.1", ">", "*", "*.*", "*.>"} {
		assert.False(t, SubjectAllowed(full, pat, app.CapDirectionSub), "pattern=%q must never be subscribable", pat)
	}
}

// Property test: PatternCovers is a reflexive, transitive preorder and sound
// with respect to Match over all generated concrete subjects.
func TestPatternCovers_PreorderAndSoundness_Rapid(t *testing.T) {
	toks := []string{"runtime", "app", "fs", "dialog", "read", "write", "*", ">"}
	genPattern := rapid.Custom(func(t *rapid.T) string {
		n := rapid.IntRange(1, 5).Draw(t, "len")
		parts := make([]string, 0, n)
		for i := range n {
			var tok string
			if i == n-1 {
				tok = rapid.SampledFrom(toks).Draw(t, "tok")
			} else {
				tok = rapid.SampledFrom(toks[:len(toks)-1]).Draw(t, "tok")
			}
			parts = append(parts, tok)
		}
		return strings.Join(parts, ".")
	})
	genSubject := rapid.Custom(func(t *rapid.T) string {
		n := rapid.IntRange(1, 5).Draw(t, "slen")
		parts := make([]string, 0, n)
		for range n {
			parts = append(parts, rapid.SampledFrom(toks[:len(toks)-2]).Draw(t, "stok"))
		}
		return strings.Join(parts, ".")
	})

	rapid.Check(t, func(t *rapid.T) {
		p1 := genPattern.Draw(t, "p1")
		p2 := genPattern.Draw(t, "p2")
		p3 := genPattern.Draw(t, "p3")
		s := genSubject.Draw(t, "s")

		// Reflexivity.
		if !PatternCovers(p1, p1) {
			t.Fatalf("PatternCovers not reflexive on %q", p1)
		}
		// Transitivity.
		if PatternCovers(p1, p2) && PatternCovers(p2, p3) && !PatternCovers(p1, p3) {
			t.Fatalf("PatternCovers not transitive: %q covers %q covers %q", p1, p2, p3)
		}
		// Soundness w.r.t. Match: if p1 covers p2 and p2 matches s, then p1 matches s.
		if PatternCovers(p1, p2) && Match(p2, s) && !Match(p1, s) {
			t.Fatalf("PatternCovers unsound: %q covers %q, %q matches %q, but %q does not", p1, p2, p2, s, p1)
		}
		// Exact bitmask union law for SubjectAllowed.
		c1 := app.SubjectFilter{Pattern: p1, Direction: rapid.SampledFrom(app.AllCapDirections).Draw(t, "d1")}
		c2 := app.SubjectFilter{Pattern: p2, Direction: rapid.SampledFrom(app.AllCapDirections).Draw(t, "d2")}
		caps := []app.SubjectFilter{c1, c2}
		both := SubjectAllowed(caps, s, app.CapDirectionBoth)
		wantBoth := SubjectAllowed(caps, s, app.CapDirectionPub) && SubjectAllowed(caps, s, app.CapDirectionSub)
		if both != wantBoth {
			t.Fatalf("SubjectAllowed Both law violated for caps=%+v subject=%q: got %v want %v", caps, s, both, wantBoth)
		}
	})
}

// ADR-0438 §SD2: membrane revocation — RemoveCap / RemoveCapDir atomically
// unsubscribes active subscriptions no longer covered, while keeping
// subscriptions still covered by another remaining cap.
func TestClient_MembraneRevocation(t *testing.T) {
	inst := NewInst(zerolog.Nop())
	pub := inst.NewClient("test.pub", []app.SubjectFilter{
		{Pattern: "runtime.fs.handle.>", Direction: app.CapDirectionPub},
	})
	sub := inst.NewClient("test.sub", []app.SubjectFilter{
		{Pattern: "runtime.fs.handle.h1.event", Direction: app.CapDirectionSub},
		{Pattern: "runtime.fs.handle.h2.>", Direction: app.CapDirectionBoth},
		{Pattern: "runtime.fs.handle.h2.event", Direction: app.CapDirectionSub},
	})

	var h1Count, h2Count atomic.Int32
	_, err := sub.Subscribe("runtime.fs.handle.h1.event", func(*app.Msg) { h1Count.Add(1) })
	require.NoError(t, err)
	_, err = sub.Subscribe("runtime.fs.handle.h2.event", func(*app.Msg) { h2Count.Add(1) })
	require.NoError(t, err)
	require.Equal(t, 2, sub.SubscriptionCount())

	require.NoError(t, pub.Publish("runtime.fs.handle.h1.event", []byte("a")))
	require.NoError(t, pub.Publish("runtime.fs.handle.h2.event", []byte("b")))
	assert.Equal(t, int32(1), h1Count.Load())
	assert.Equal(t, int32(1), h2Count.Load())

	// Removing h1's sole cap immediately tears down its subscription.
	assert.Equal(t, 1, sub.RemoveCap("runtime.fs.handle.h1.event"))
	assert.Equal(t, 1, sub.SubscriptionCount())
	require.NoError(t, pub.Publish("runtime.fs.handle.h1.event", []byte("after-revoke")))
	assert.Equal(t, int32(1), h1Count.Load(), "revoked subscription must receive zero messages")

	// Removing only Sub from h2.> downgrades h2.> to Pub; h2.event stays alive via its overlapping cap.
	assert.Equal(t, 1, sub.RemoveCapDir("runtime.fs.handle.h2.>", app.CapDirectionSub))
	assert.True(t, sub.canPublish("runtime.fs.handle.h2.read"), "Pub bit must survive Sub-only revocation")
	assert.Equal(t, 1, sub.SubscriptionCount(), "overlapping cap keeps h2.event alive")
	require.NoError(t, pub.Publish("runtime.fs.handle.h2.event", []byte("still-covered")))
	assert.Equal(t, int32(2), h2Count.Load())

	// Removing the last covering cap tears down h2.event too.
	assert.Equal(t, 1, sub.RemoveCapDir("runtime.fs.handle.h2.event", app.CapDirectionSub))
	assert.Equal(t, 0, sub.SubscriptionCount())
	require.NoError(t, pub.Publish("runtime.fs.handle.h2.event", []byte("gone")))
	assert.Equal(t, int32(2), h2Count.Load())
}

// ADR-0438 §SD2: NewServiceClient + capability-bound Reply answers requests
// without holding any _INBOX.> cap, refuses non-inbox Reply targets, and
// Publish/Subscribe denials are audited.
func TestClient_ServiceClientReplyAndDenialAudit(t *testing.T) {
	inst := NewInst(zerolog.Nop())
	sink := audit.NewInMemoryAuditSink()
	inst.SetAuditSink(sink)

	svc := inst.NewServiceClient("runtime.echo", nil, "runtime.echo.ping")
	defer func() { _ = svc.Close() }()
	// Service holds no _INBOX.> publish cap.
	assert.False(t, svc.canPublish("_INBOX.fake.1"))

	_, err := svc.Subscribe("runtime.echo.ping", func(msg *app.Msg) {
		assert.NoError(t, svc.Reply(msg, append([]byte("echo:"), msg.Payload...)))
	})
	require.NoError(t, err)

	caller := inst.NewClient("app.caller", []app.SubjectFilter{
		{Pattern: "runtime.echo.ping", Direction: app.CapDirectionPub},
	})
	defer func() { _ = caller.Close() }()

	got, err := caller.Request(t.Context(), "runtime.echo.ping", []byte("hi"))
	require.NoError(t, err)
	assert.Equal(t, "echo:hi", string(got))

	// Reply refuses non-inbox targets with ErrPermissionViolation.
	err = svc.Reply(&app.Msg{Reply: "runtime.fs.dialog.read"}, []byte("spoof"))
	require.ErrorIs(t, err, ErrPermissionViolation)

	// Publish and Subscribe denials land in the audit sink.
	err = caller.Publish("runtime.fs.dialog.read", []byte("nope"))
	require.ErrorIs(t, err, ErrPermissionViolation)
	_, err = caller.Subscribe("runtime.fs.dialog.read", func(*app.Msg) {})
	require.ErrorIs(t, err, ErrPermissionViolation)

	var denied int
	for _, r := range sink.Records() {
		if r.Result == audit.AuditResultDenied {
			denied++
		}
	}
	assert.Equal(t, 3, denied, "Reply spoof, Publish denial, and Subscribe denial must all be audited")
}

// Reply enforces responder binding and one-shot semantics: an uninvolved zero-cap
// client cannot inject into another client's in-flight Request or SubscribeInbox,
// a wildcard inbox fails with ErrPermissionViolation, and a responder cannot
// replay a second Reply after the first answer.
func TestClient_ReplyEnforcesResponderAndOneShot(t *testing.T) {
	inst := NewInst(zerolog.Nop())
	sink := audit.NewInMemoryAuditSink()
	inst.SetAuditSink(sink)

	attacker := inst.NewClient("app.attacker", nil)
	defer func() { _ = attacker.Close() }()

	// 1. Wildcard _INBOX.* target returns ErrPermissionViolation and audits denial.
	err := attacker.Reply(&app.Msg{Reply: "_INBOX.*"}, []byte("wild"))
	require.ErrorIs(t, err, ErrPermissionViolation)

	// 2. SubscribeInbox stream is NOT writable via Client.Reply by a zero-cap client.
	victim := inst.NewClient("app.victim", nil)
	defer func() { _ = victim.Close() }()
	var streamHits atomic.Int32
	streamInbox, unsubStream, err := victim.SubscribeInbox(func(*app.Msg) { streamHits.Add(1) })
	require.NoError(t, err)
	defer unsubStream()
	err = attacker.Reply(&app.Msg{Reply: streamInbox}, []byte("inject"))
	require.ErrorIs(t, err, ErrPermissionViolation)
	assert.Equal(t, int32(0), streamHits.Load())

	// 3. In-flight Request inbox rejects uninvolved attacker and rejects second Reply from responder.
	svc := inst.NewServiceClient("runtime.target", nil, "runtime.target.echo")
	defer func() { _ = svc.Close() }()
	var secondReplyErr atomic.Pointer[error]
	var attackerErr atomic.Pointer[error]
	_, err = svc.Subscribe("runtime.target.echo", func(msg *app.Msg) {
		aErr := attacker.Reply(&app.Msg{Reply: msg.Reply}, []byte("forged"))
		attackerErr.Store(&aErr)
		assert.NoError(t, svc.Reply(msg, []byte("legit")))
		r2Err := svc.Reply(msg, []byte("replay"))
		secondReplyErr.Store(&r2Err)
	})
	require.NoError(t, err)

	caller := inst.NewClient("app.caller", []app.SubjectFilter{
		{Pattern: "runtime.target.echo", Direction: app.CapDirectionPub},
	})
	defer func() { _ = caller.Close() }()

	got, err := caller.Request(t.Context(), "runtime.target.echo", []byte("req"))
	require.NoError(t, err)
	assert.Equal(t, "legit", string(got))
	require.NotNil(t, attackerErr.Load())
	assert.ErrorIs(t, *attackerErr.Load(), ErrPermissionViolation)
	require.NotNil(t, secondReplyErr.Load())
	assert.ErrorIs(t, *secondReplyErr.Load(), ErrPermissionViolation)
}
