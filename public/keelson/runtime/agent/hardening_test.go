package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
)

// ADR-0438 §SD3: a moderator lowering on a root task lives in t.lowered and
// survives subsequent coordinator SubjectAuthority and widening SubjectRequest
// calls attempting to raise the ceiling back.
func TestModeratorClampSurvivesCoordinatorAuthorityAndWideningOnRootTask(t *testing.T) {
	r := newRig(t, true)
	ctx := context.Background()
	act := Ceiling{Mode: ModeAct, Effect: app.OperationEffectDocument}
	g, err := r.cli.Request(ctx, GrantRequest{Plan: "edit the doc", Ceiling: &act,
		Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}})
	require.NoError(t, err)
	mod := r.moderator(true)

	// Moderator clamps root task to Observe.
	_, err = mod.ModerateCeiling(ctx, ModerateTarget{Task: g.Task}, Ceiling{Mode: ModeObserve}, "loop detected")
	require.NoError(t, err)

	// Coordinator calls SubjectAuthority with Unlimited(): clamp must hold.
	unlim := Unlimited()
	a, err := r.cli.Authority(ctx, g.Handle, &unlim)
	require.NoError(t, err)
	assert.Equal(t, ModeObserve, a.Ceiling.Mode, "coordinator SubjectAuthority must not erase moderator clamp")

	// Coordinator sends a widening SubjectRequest carrying Unlimited(): must be refused above moderator clamp.
	_, err = r.cli.Request(ctx, GrantRequest{Handle: g.Handle, Plan: "widen past clamp", Ceiling: &unlim,
		Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}})
	assert.Error(t, err, "widening request with higher ceiling must not bypass moderator clamp")

	// Effective ceiling remains clamped at ModeObserve.
	a, err = r.cli.Authority(ctx, g.Handle, nil)
	require.NoError(t, err)
	assert.Equal(t, ModeObserve, a.Ceiling.Mode)
}

// ADR-0438 §SD3: lowering a window's mode to ModeObserve discards pending
// proposals on that window, and acceptAs independently re-checks entry mode.
func TestSetModeObserveDiscardsProposalsAndAcceptRefuses(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "q", "get_text", "{}")
	out := r.call(g, "w", "set_text", `{"text":"proposed"}`)
	require.Equal(t, "proposed", out.Phase)

	r.svc.mu.Lock()
	tk := r.svc.tasks[g.Handle]
	rec := tk.keys["w"]
	r.svc.mu.Unlock()
	require.NotNil(t, rec)

	// Lower window mode to Observe: pending proposal must be discarded.
	r.svc.setMode(tk, r.docKey, ModeObserve)
	r.svc.mu.Lock()
	assert.NotEqual(t, opwire.PhaseProposed, rec.outcome.Phase, "setMode(Observe) must discard pending proposals")
	r.svc.mu.Unlock()

	// Defense in depth: even if a proposal were still PhaseProposed under ModeObserve, acceptAs must refuse.
	r.svc.mu.Lock()
	rec.outcome = phaseOutcome(opwire.PhaseProposed, "re-injected")
	rec.proposal.taken = false
	r.svc.mu.Unlock()
	why := r.svc.accept(proposalRef{t: tk, rec: rec})
	assert.NotEmpty(t, why, "acceptAs must refuse proposals when window mode is below ModeSuggest")
}

// ADR-0438 §SD4 (ADR-0307 law L15): once a task reads untrusted content,
// standing consent destinations no longer waive human confirmation for
// consequential commands, and unattended autoDecides refuses widenings.
func TestTaintedTaskGatesStandingConsequentialConsentAndUnattendedWidening(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	go func() { r.person(true, nil) }()
	g, err := r.cli.Request(ctx, GrantRequest{
		Plan:         "read and publish",
		Entries:      []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
		Destinations: []string{"publish:report_"},
	})
	require.NoError(t, err)

	// Before reading untrusted content, standing consent admits publish_text directly.
	out := r.call(g, "p0", "publish_text", `{"name":"report_clean"}`)
	require.NotEqual(t, "proposed", out.Phase, "untainted standing consent runs without proposal")

	// Read untrusted content (get_text is Untrusted: true in dispatch_test rig) -> taints conversation.
	q := r.call(g, "q", "get_text", "{}")
	require.Equal(t, "completed", q.Phase)
	_, err = r.cli.Read(ctx, g.Handle, q.ResultRef)
	require.NoError(t, err)

	// After taint, standing consent must NOT bypass human confirmation (Law L15).
	out = r.call(g, "p1", "publish_text", `{"name":"report_after_taint"}`)
	assert.Equal(t, "proposed", out.Phase, "tainted consequential command must require human confirmation")
	assert.Contains(t, out.Reason, "untrusted")

	// And autoDecides must return false on a tainted task even when unattended is configured.
	r.svc.mu.Lock()
	tk := r.svc.tasks[g.Handle]
	c := Unlimited()
	req := &request{state: reqStatePending, task: tk, ceiling: &c}
	r.svc.cfg.Unattended = true
	auto := r.svc.autoDecides(req)
	why := r.svc.leftToPerson(req)
	r.svc.mu.Unlock()
	assert.False(t, auto, "unattended mode must never auto-approve widening on a tainted task")
	if Unattended {
		assert.Contains(t, why, "untrusted")
	}
}

// ADR-0438 §SD3: widening an op-scoped window entry with empty wantedOps clears
// the op restriction, and addLaunches preserves mode upgrades.
func TestWideningClearsOpRestrictionAndUpgradesLaunchMode(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	go func() { r.person(true, nil) }()
	g, err := r.cli.Request(ctx, GrantRequest{
		Plan:     "scoped",
		Entries:  []GrantEntry{{Instance: r.docKey, Mode: ModeAct, Operations: []string{"get_text"}}},
		Launches: []GrantLaunch{{App: string(docAppId), Count: 1, Mode: ModeObserve}},
	})
	require.NoError(t, err)

	// Widen same window with no Operations filter (all ops) and upgrade launch mode to ModeAct.
	go func() { r.person(true, nil) }()
	_, err = r.cli.Request(ctx, GrantRequest{
		Handle:   g.Handle,
		Plan:     "widen all ops and act launch",
		Entries:  []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
		Launches: []GrantLaunch{{App: string(docAppId), Count: 1, Mode: ModeAct}},
	})
	require.NoError(t, err)

	r.svc.mu.Lock()
	tk := r.svc.tasks[g.Handle]
	assert.Empty(t, tk.entries[r.docKey].ops, "widening to all operations must clear prior op filter")
	assert.Equal(t, ModeAct, tk.launches[docAppId].mode, "widening launches must upgrade mode")
	assert.Equal(t, 2, tk.launches[docAppId].count)
	r.svc.mu.Unlock()
}

// ADR-0438 §SD3: linkRecord derives AuthorLevel from task taint and raises
// AuthorTier from task call history.
func TestLinkRecordDerivesAuthorLevelFromTaintAndTierFromTask(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)

	r.svc.mu.Lock()
	tk := r.svc.tasks[g.Handle]
	tk.keys["high-tier"] = &callRec{key: "high-tier", tier: 3, created: time.Now()}
	recClean, _, _, why := r.svc.linkRecord(tk, wireMakeLink{Target: LinkTargetWindow, Window: r.docKey, Tier: 1})
	require.Empty(t, why)
	assert.Equal(t, applink.LevelOwnModel, recClean.AuthorLevel)
	assert.Equal(t, uint8(3), recClean.AuthorTier, "AuthorTier must be at least the highest tier seen on the task")
	r.svc.mu.Unlock()

	r.svc.taint(tk)
	r.svc.mu.Lock()
	recTainted, _, _, why := r.svc.linkRecord(tk, wireMakeLink{Target: LinkTargetWindow, Window: r.docKey, Tier: 0})
	require.Empty(t, why)
	assert.Equal(t, applink.LevelOtherModel, recTainted.AuthorLevel, "tainted task must mint links with LevelOtherModel (less trusted than LevelOwnModel)")
	assert.Equal(t, uint8(3), recTainted.AuthorTier)
	r.svc.mu.Unlock()
}
