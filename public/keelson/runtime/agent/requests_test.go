package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/instanceclosed"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// person stands in for the dialog: it decides the oldest pending request.
func (inst *rig) person(approve bool, configure func(r *request)) {
	inst.t.Helper()
	svc := inst.svc
	deadline := time.Now().Add(2 * time.Second)
	for {
		svc.mu.Lock()
		open := svc.pending()
		if len(open) > 0 {
			r := open[0]
			if configure != nil {
				configure(r)
			}
			var route *held
			if approve {
				route = svc.approve(r)
			} else {
				svc.reject(r)
			}
			svc.mu.Unlock()
			if route != nil {
				svc.routeHeld(route)
			}
			return
		}
		svc.mu.Unlock()
		require.True(inst.t, time.Now().Before(deadline), "no request reached the person")
		time.Sleep(10 * time.Millisecond)
	}
}

func coordinatorRig(t *testing.T) *rig {
	return newRigWith(t, func(cfg *Config) { cfg.Coordinators = []string{"test.coordinator"} })
}

func TestOnlyARegisteredCoordinatorMayAsk(t *testing.T) {
	r := newRig(t, false)
	_, _, err := r.cli.RequestKey(context.Background(), GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused))
	assert.Contains(t, refused.Reason, "coordinator")
}

func TestThePersonApprovesAGrant(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	got := make(chan Grant, 1)
	go func() {
		g, err := r.cli.Request(ctx, GrantRequest{Plan: "tidy the doc", Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}},
			Destinations: []string{"clickhouse:localhost:8123"}})
		assert.NoError(t, err)
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	require.NotEmpty(t, g.Handle)
	// The answer carries the task's bounds, which the person may have
	// narrowed: the caller plans by them rather than by its request.
	require.NotNil(t, g.Terms)
	assert.Positive(t, g.Terms.CallsBudget)
	assert.Zero(t, g.Terms.CallsUsed)
	assert.False(t, g.Terms.Deadline.IsZero())
	assert.Equal(t, []string{"clickhouse:localhost:8123"}, g.Terms.Destinations)
	assert.Equal(t, "completed", r.call(g, "q", "get_text", "{}").Phase)
}

func TestThePersonApprovesANarrowOperationSubset(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	got := make(chan Grant, 1)
	go func() {
		g, err := r.cli.Request(ctx, GrantRequest{
			Plan:    "read only one op",
			Entries: []GrantEntry{{Instance: 7, Mode: ModeAct, Operations: []string{"get_text"}}},
		})
		assert.NoError(t, err)
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	require.NotEmpty(t, g.Handle)
	assert.Equal(t, "completed", r.call(g, "q", "get_text", "{}").Phase)
	// set_text was not in Operations, so it must NOT be covered automatically.
	out := r.call(g, "w", "set_text", `{"text":"x"}`)
	assert.Equal(t, "input_required", out.Phase)
	assert.True(t, out.Held, "operations outside the approved subset must require widening")
}

func TestThePersonSharesInTheModeTheyPick(t *testing.T) {
	r := coordinatorRig(t)
	got := make(chan Grant, 1)
	go func() {
		g, _ := r.cli.Request(context.Background(), GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
		got <- g
	}()
	r.person(true, func(req *request) { req.mode[7] = ModeObserve })
	g := <-got
	r.call(g, "q", "get_text", "{}")
	out := r.call(g, "w", "set_text", `{"text":"x"}`)
	assert.Equal(t, "input_required", out.Phase)
	assert.True(t, out.Held, "the call waits on the person")
}

func TestThePersonDeclines(t *testing.T) {
	r := coordinatorRig(t)
	errc := make(chan error, 1)
	go func() {
		_, err := r.cli.Request(context.Background(), GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
		errc <- err
	}()
	r.person(false, nil)
	var refused *RefusedError
	require.True(t, errors.As(<-errc, &refused))
	assert.Contains(t, refused.Reason, "rejected")
}

func TestACallOutsideTheGrantWaitsForAWidening(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	got := make(chan Grant, 1)
	go func() {
		g, _ := r.cli.Request(ctx, GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeObserve}}})
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	r.call(g, "q", "get_text", "{}")
	held := r.call(g, "w", "set_text", `{"text":"agent"}`)
	require.Equal(t, "input_required", held.Phase)
	require.True(t, held.Held)

	r.person(true, nil) // the widening: act in window 7
	var out Outcome
	require.Eventually(t, func() bool {
		var err error
		out, err = r.cli.Status(ctx, g.Handle, "w", 0)
		return err == nil && out.Phase == "accepted"
	}, 2*time.Second, 10*time.Millisecond)
	r.host.frame(7)
	assert.Equal(t, "agent", r.host.docs[7].text)

	r.call(g, "q2", "get_text", "{}")
	// A declined widening ends the call as rejected.
	held = r.call(g, "e", "export", "{}")
	assert.Equal(t, "proposed", held.Phase, "a consequential command is confirmed, not widened")
	assert.False(t, held.Held)
}

func TestADeclinedWideningRejectsTheCall(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	got := make(chan Grant, 1)
	go func() {
		g, _ := r.cli.Request(ctx, GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeObserve}}})
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	r.call(g, "w", "set_text", `{"text":"agent"}`)
	r.person(false, nil)
	out, err := r.cli.Status(ctx, g.Handle, "w", 0)
	require.NoError(t, err)
	assert.Equal(t, "rejected", out.Phase)
	assert.True(t, out.Final())
}

func TestTheTaskEndsWithItsCoordinator(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	payload, err := buscodec.Encode(instanceclosed.InstanceClosed{AppId: "test.coordinator", InstanceKey: 0})
	require.NoError(t, err)
	closer := r.bus.NewClient("test.closer", []app.SubjectFilter{{Pattern: app.SubjectInstanceClosed, Direction: app.CapDirectionPub}})
	require.NoError(t, closer.Publish(app.SubjectInstanceClosed, payload))
	assert.Equal(t, "denied", r.call(g, "q", "get_text", "{}").Phase)
}

// approvedRig is a rig with a person-approved grant over window 7 in mode.
func approvedRig(t *testing.T, mode ModeE) (*rig, Grant) {
	r := coordinatorRig(t)
	got := make(chan Grant, 1)
	go func() {
		g, _ := r.cli.Request(context.Background(), GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: mode}}})
		got <- g
	}()
	r.person(true, nil)
	return r, <-got
}

func (inst *rig) decideProposal(accept bool, confirm bool) {
	inst.t.Helper()
	inst.svc.mu.Lock()
	ps := inst.svc.proposals(0, confirm)
	inst.svc.mu.Unlock()
	require.NotEmpty(inst.t, ps)
	if accept {
		inst.svc.accept(ps[0])
	} else {
		inst.svc.rejectProposal(ps[0])
	}
}

func TestSuggestModeProposesAndThePersonAccepts(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	ctx := context.Background()
	r.call(g, "q", "get_text", "{}")
	out := r.call(g, "w", "set_text", `{"text":"suggested"}`)
	require.Equal(t, "proposed", out.Phase)
	assert.False(t, out.Final())
	r.host.frame(7)
	assert.Equal(t, "start", r.host.docs[7].text, "a proposal changes nothing")
	r.decideProposal(true, false)
	require.Eventually(t, func() bool {
		st, _ := r.cli.Status(ctx, g.Handle, "w", 0)
		return st.Phase == "accepted"
	}, 2*time.Second, 10*time.Millisecond)
	r.host.frame(7)
	assert.Equal(t, "suggested", r.host.docs[7].text)
}

func TestAProposalGoesStaleWhenItsResourceMoves(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "q", "get_text", "{}")
	r.call(g, "w", "set_text", `{"text":"suggested"}`)
	r.host.person(7, func(d *doc) { d.text = "the person moved on" })
	r.host.frame(7)
	r.decideProposal(true, false)
	st, err := r.cli.Status(context.Background(), g.Handle, "w", 0)
	require.NoError(t, err)
	assert.Equal(t, "stale", st.Phase)
	assert.Equal(t, "the person moved on", r.host.docs[7].text)
}

func TestARejectedProposalIsFinal(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "q", "get_text", "{}")
	r.call(g, "w", "set_text", `{"text":"suggested"}`)
	r.decideProposal(false, false)
	st, _ := r.cli.Status(context.Background(), g.Handle, "w", 0)
	assert.Equal(t, "rejected", st.Phase)
	assert.True(t, st.Final())
}

func TestAConsequentialCommandIsConfirmedEachTime(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	out := r.call(g, "x1", "export", "{}")
	require.Equal(t, "proposed", out.Phase, "act mode still asks for a consequential command")
	r.decideProposal(true, true)
	require.Eventually(t, func() bool {
		st, _ := r.cli.Status(context.Background(), g.Handle, "x1", 0)
		return st.Phase == "accepted"
	}, 2*time.Second, 10*time.Millisecond)
	out = r.call(g, "x2", "export", "{}")
	assert.Equal(t, "proposed", out.Phase, "every time")
}

// widen adds destinations to the rig's task, as the person approves them.
func (inst *rig) widen(g Grant, destinations ...string) {
	inst.t.Helper()
	got := make(chan Grant, 1)
	go func() {
		w, err := inst.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Plan: "publish", Destinations: destinations})
		assert.NoError(inst.t, err)
		got <- w
	}()
	inst.person(true, nil)
	<-got
}

// ADR-0288 §SD4: a publish:<prefix> destination the person
// approved is standing consent for a consequential call whose argument
// starts with the prefix; the call applies as a document command would,
// and its record names the destination that admitted it.
func TestAPublishGrantIsStandingConsent(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	out := r.call(g, "p0", "publish_text", `{"name":"report_q3"}`)
	require.Equal(t, "proposed", out.Phase, "without the grant, the person confirms")
	assert.Contains(t, out.Reason, "unless the grant lists publish:report_q3 or a shorter prefix of it", "the proposal names what would cover it")
	r.decideProposal(false, true)

	r.widen(g, "publish:report_")
	out = r.call(g, "p1", "publish_text", `{"name":"report_q3"}`)
	assert.Contains(t, []string{"accepted", "applied"}, out.Phase, out.Reason)
	out = r.call(g, "p2", "publish_text", `{"name":"other"}`)
	assert.Equal(t, "proposed", out.Phase, "a name outside the prefix is confirmed; an empty prefix covers nothing")
	r.decideProposal(false, true)

	var admitted []string
	for _, a := range r.svc.Actions() {
		if a.Key == "p1" {
			admitted = append(admitted, a.Consent)
		}
		if a.Key == "p2" {
			assert.Empty(t, a.Consent)
		}
	}
	require.NotEmpty(t, admitted)
	assert.Equal(t, "publish:report_", admitted[0])

	// Suggest mode still proposes, but the person accepts rather than
	// confirms: consent waives the confirmation, not the mode.
	r.svc.mu.Lock()
	var t0 *task
	for _, cand := range r.svc.tasks {
		t0 = cand
	}
	r.svc.mu.Unlock()
	r.svc.setMode(t0, 7, ModeSuggest)
	out = r.call(g, "p3", "publish_text", `{"name":"report_q4"}`)
	require.Equal(t, "proposed", out.Phase)
	r.svc.mu.Lock()
	confirm := t0.keys["p3"].proposal.confirm
	r.svc.mu.Unlock()
	assert.False(t, confirm)
}

// A call held for a widening is checked again when the person approves it,
// consent included: approved, it applies under the standing consent rather
// than turning into a confirmation.
func TestAHeldCallIsCheckedForConsentWhenRouted(t *testing.T) {
	r := coordinatorRig(t)
	got := make(chan Grant, 1)
	go func() {
		g, err := r.cli.Request(context.Background(), GrantRequest{Plan: "read and publish",
			Entries: []GrantEntry{{Instance: 7, Mode: ModeObserve}}, Destinations: []string{"publish:report_"}})
		assert.NoError(t, err)
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	out := r.call(g, "p", "publish_text", `{"name":"report_q3"}`)
	require.Equal(t, "input_required", out.Phase, "observe mode holds a command for the person to raise the mode")
	r.person(true, nil)
	require.Eventually(t, func() bool {
		st, _ := r.cli.Status(context.Background(), g.Handle, "p", 0)
		return st.Phase != "input_required"
	}, 2*time.Second, 10*time.Millisecond)
	st, _ := r.cli.Status(context.Background(), g.Handle, "p", 0)
	assert.NotEqual(t, "proposed", st.Phase, "the routed call applies under the consent: %s", st.Reason)
}

// A test grant has nobody to consent: a publish: destination does not let
// a consequential command through it.
func TestATestGrantNeverAppliesAConsequentialCommand(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	_, err := r.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Plan: "publish", Destinations: []string{"publish:report_"}})
	require.NoError(t, err)
	out := r.call(g, "p", "publish_text", `{"name":"report_q3"}`)
	assert.Equal(t, "input_required", out.Phase, out.Reason)
}

func TestLoweringToSuggestTurnsQueuedCommandsIntoProposals(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	r.call(g, "q", "get_text", "{}")
	require.Equal(t, "accepted", r.call(g, "w", "set_text", `{"text":"queued"}`).Phase)
	r.svc.mu.Lock()
	var t0 *task
	for _, cand := range r.svc.tasks {
		t0 = cand
	}
	r.svc.mu.Unlock()
	r.svc.setMode(t0, 7, ModeSuggest)
	r.host.frame(7)
	assert.Equal(t, "start", r.host.docs[7].text, "the queued command did not apply")
	st, _ := r.cli.Status(context.Background(), g.Handle, "w", 0)
	assert.Equal(t, "proposed", st.Phase)
}

// destinationsOf reads a task's destinations under the service's lock.
func (inst *rig) destinationsOf(handle string) (ds []string) {
	inst.svc.mu.Lock()
	defer inst.svc.mu.Unlock()
	if t := inst.svc.tasks[handle]; t != nil {
		ds = append(ds, t.destinations...)
	}
	return
}

// A widening's destinations join the task when the person approves it.
func TestAnApprovedWideningAddsItsDestinations(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	got := make(chan Grant, 1)
	go func() {
		w, err := r.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Plan: "run it", Destinations: []string{"keelson:apps"}})
		assert.NoError(t, err)
		got <- w
	}()
	r.person(true, nil)
	assert.Equal(t, g.Handle, (<-got).Handle)
	assert.Contains(t, r.destinationsOf(g.Handle), "keelson:apps")
}

// ADR-0269 §SD6: under test grants a widening is approved at once, since
// nobody answers the dialog in a scene.
func TestATestGrantApprovesAWidening(t *testing.T) {
	r := newRig(t, true)
	g := r.grant(ModeAct)
	w, err := r.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Plan: "run it", Destinations: []string{"clickhouse:ch.example:8123"}})
	require.NoError(t, err)
	assert.Equal(t, g.Handle, w.Handle)
	assert.Equal(t, g.Task, w.Task)
	assert.Contains(t, r.destinationsOf(g.Handle), "clickhouse:ch.example:8123")
	_, err = r.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Entries: []GrantEntry{{Instance: 7, Mode: ModeSuggest}}})
	assert.Error(t, err, "suggest needs the person's proposal surface")
}

// A request the person leaves past the configured timeout expires, and the
// coordinator waiting on it hears so.
func TestARequestExpiresAfterTheConfiguredTimeout(t *testing.T) {
	r := newRigWith(t, func(cfg *Config) {
		cfg.Coordinators, cfg.RequestTimeout = []string{"test.coordinator"}, 50*time.Millisecond
	})
	_, err := r.cli.Request(context.Background(), GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused))
	assert.Contains(t, refused.Reason, "the person did not decide in time")
}

// A deadline that passes between the person's approval and the re-check of
// the held call holds the call for more time, as a call arriving late is.
func TestAHeldCallRoutedPastTheDeadlineWaitsForMoreTime(t *testing.T) {
	r := coordinatorRig(t)
	ctx := context.Background()
	got := make(chan Grant, 1)
	go func() {
		g, _ := r.cli.Request(ctx, GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeObserve}}})
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	r.call(g, "q", "get_text", "{}")
	require.True(t, r.call(g, "w", "set_text", `{"text":"late"}`).Held)

	svc := r.svc
	svc.mu.Lock()
	open := svc.pending()
	require.Len(t, open, 1)
	route := svc.approve(open[0])
	open[0].task.deadline = time.Now().Add(-time.Second)
	svc.mu.Unlock()
	svc.routeHeld(route)

	require.Eventually(t, func() bool {
		st, err := r.cli.Status(ctx, g.Handle, "w", 0)
		return err == nil && st.Phase == "input_required" && st.Held
	}, 2*time.Second, 10*time.Millisecond, "the call waits for more time")
	r.host.frame(7)
	assert.Equal(t, "start", r.host.docs[7].text, "nothing landed past the deadline")
}

// The app's sentence reaches the request the dialog draws, as its own field
// and apart from the model's plan.
func TestAPurposeReachesTheDialogApartFromThePlan(t *testing.T) {
	r := coordinatorRig(t)
	got := make(chan Grant, 1)
	go func() {
		g, err := r.cli.Request(context.Background(), GrantRequest{Plan: "the model's words", Purpose: "the app's words",
			Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
		assert.NoError(t, err)
		got <- g
	}()
	var plan, purpose string
	r.person(true, func(req *request) { plan, purpose = req.plan, req.purpose })
	<-got
	assert.Equal(t, "the model's words", plan)
	assert.Equal(t, "the app's words", purpose)
}

// A publish:<prefix> no published name can start with is refused when it is
// requested, with the prefix to ask for instead; granted, it would cover
// nothing.
func TestAPublishPrefixNoNameCanMatchIsRefusedAtRequest(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	for dest, want := range map[string]string{
		"publish:wolfram-":  "ask for publish:wolfram instead",
		"publish:":          "no name starts with \"\"",
		"publish:2024_runs": "no name starts with \"2024_runs\"",
	} {
		_, err := r.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Plan: "publish", Destinations: []string{"keelson:tables", dest}})
		require.Error(t, err, dest)
		assert.Contains(t, err.Error(), dest+" can never cover a publish", dest)
		assert.Contains(t, err.Error(), want, dest)
	}
	assert.Empty(t, unmatchableConsents([]string{"publish:wolfram", "publish:_x", "keelson-bundle:a-b", "clickhouse:127.0.0.1:8123"}))
}

// An exposure destination is a name prefix as a publish destination is:
// one no published name starts with is refused at the request.
func TestAnExposeDestinationNoNameStartsWithIsRefused(t *testing.T) {
	assert.Contains(t, unmatchableConsents([]string{"expose:2024_runs"}), "expose:2024_runs can never cover an exposure")
	assert.Contains(t, unmatchableConsents([]string{"expose:res-ult"}), "ask for expose:res instead")
	assert.Contains(t, unmatchableConsents([]string{"expose:"}), "can never cover an exposure")
	assert.Empty(t, unmatchableConsents([]string{"expose:result", "expose:bundle__result"}))
}

// A ClickHouse destination without a host covers no run, so a request for
// one is refused with the shape to ask for instead.
func TestADestinationWithoutAHostIsRefusedAtRequest(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	for _, dest := range []string{"clickhouse:", "clickhouse-session:", "clickhouse: "} {
		_, err := r.cli.Request(context.Background(), GrantRequest{Handle: g.Handle, Plan: "query", Destinations: []string{"clickhouse:127.0.0.1:8123", dest}})
		require.Error(t, err, dest)
		assert.Contains(t, err.Error(), "names no endpoint", dest)
	}
	assert.Empty(t, unmatchableConsents([]string{"clickhouse-session:127.0.0.1:8123"}))
}

// Unattended, a consequential call a publish destination could cover is
// refused with that destination as the remedy rather than left for a person
// nobody is there to be; without a named value it says what to name.
func TestUnattendedRefusesAnUnconsentedPublishWithItsDestination(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	r.svc.mu.Lock()
	for _, cand := range r.svc.tasks {
		c := Ceiling{Mode: ModeAct, Effect: app.OperationEffectConsequential, Reach: ReachOf("publish:x")}
		cand.ceiling = &c
	}
	r.svc.mu.Unlock()
	spec := app.OperationSpec{Name: "publish_text", Effect: app.OperationEffectConsequential, Consent: app.OperationConsent{Class: app.ConsentClassPublish, Arg: "name"}}
	var t0 *task
	r.svc.mu.Lock()
	for _, cand := range r.svc.tasks {
		t0 = cand
	}
	r.svc.mu.Unlock()
	if !Unattended {
		out := r.svc.unconsented(t0, spec, `{"name":"report_q3"}`)
		assert.Equal(t, "proposed", out.Phase.String())
		assert.Contains(t, out.Reason, "publish:report_q3")
		return
	}
	r.svc.cfg.Unattended = true
	out := r.svc.unconsented(t0, spec, `{"name":"report_q3"}`)
	assert.Equal(t, "refused", out.Phase.String())
	require.NotNil(t, out.Remedy)
	assert.Equal(t, []string{"publish:report_q3"}, out.Remedy.Destinations)
	out = r.svc.unconsented(t0, spec, `{}`)
	assert.Equal(t, "refused", out.Phase.String())
	assert.Contains(t, out.Reason, "name name in the call")
	_ = g
}
