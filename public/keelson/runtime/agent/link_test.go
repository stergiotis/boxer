package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
)

type captureMinter struct {
	mu   sync.Mutex
	recs []applink.Record
}

func (inst *captureMinter) MintTask(rec applink.Record) (link string, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.recs = append(inst.recs, rec)
	return "boxer:l/minted", nil
}

func (inst *captureMinter) last() applink.Record {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.recs[len(inst.recs)-1]
}

func linkRig(t *testing.T) (*rig, *captureMinter) {
	r := newRig(t, true)
	m := &captureMinter{}
	r.svc.SetLinks(m)
	return r, m
}

func (inst *rig) makeLink(g Grant, key string, op string, args string) (string, error) {
	return inst.cli.MakeLink(context.Background(), MakeLinkRequest{CallRequest: CallRequest{Handle: g.Handle, Key: key, Operation: op, Args: args},
		Target: LinkTargetWindow, Window: inst.docKey})
}

// followFramed follows a click while the window keeps drawing frames, as
// the window host would.
func (inst *rig) followFramed(c LinkClick) LinkFollowed {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				inst.host.frame(inst.docKey)
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	out := inst.svc.FollowLink(context.Background(), c)
	close(stop)
	<-done
	return out
}

func TestMakeLink_ChecksTheCallWithoutRunningIt(t *testing.T) {
	r, m := linkRig(t)
	g := r.grant(ModeAct)
	require.Equal(t, "completed", r.call(g, "k1", "get_text", "{}").Phase)
	used := r.svc.tasks[g.Handle].callsUsed

	link, err := r.makeLink(g, "k2", "set_text", `{"text":"linked"}`)
	require.NoError(t, err)
	assert.Equal(t, "boxer:l/minted", link)
	rec := m.last()
	assert.Equal(t, g.Task, rec.Task)
	assert.Equal(t, uint64(7), rec.Window)
	assert.Equal(t, "set_text", rec.Operation)
	assert.Equal(t, applink.LevelOwnModel, rec.AuthorLevel)
	assert.Contains(t, rec.Expects, "text", "the revision the task read")
	assert.Equal(t, "start", r.host.docs[7].text, "minting runs nothing")
	assert.Equal(t, used, r.svc.tasks[g.Handle].callsUsed, "minting spends no call")
}

func TestMakeLink_RefusesWhatTheGrantDoesNotRun(t *testing.T) {
	r, _ := linkRig(t)
	g := r.grant(ModeObserve)
	_, err := r.makeLink(g, "k1", "set_text", `{"text":"x"}`)
	assert.Error(t, err, "observe mode does not run a document command")

	g = r.grant(ModeAct)
	_, err = r.makeLink(g, "k2", "export", `{}`)
	assert.Error(t, err, "a consequential command")
	_, err = r.makeLink(g, "k3", "get_text", `{}`)
	assert.Error(t, err, "a query")
	_, err = r.makeLink(g, "k4", "set_text", `{"nope":1}`)
	assert.Error(t, err, "arguments outside the schema")
	_, err = r.makeLink(g, "k5", "wipe", `{}`)
	assert.Error(t, err, "an operation not exposed to agents")
}

func TestFollowLink_RunsUnderTheGrant(t *testing.T) {
	r, m := linkRig(t)
	g := r.grant(ModeAct)
	require.Equal(t, "completed", r.call(g, "k1", "get_text", "{}").Phase)
	_, err := r.makeLink(g, "k2", "set_text", `{"text":"linked"}`)
	require.NoError(t, err)

	out := r.followFramed(LinkClick{Record: m.last(), Surface: "test.surface", Click: 1})
	require.True(t, out.Authorised, out.Reason)
	assert.Equal(t, uint64(7), out.Window)
	assert.True(t, out.Outcome.Phase == opwire.PhaseApplied || out.Outcome.Phase == opwire.PhaseRendered, out.Outcome.Phase.String())
	assert.Equal(t, "linked", r.host.docs[7].text)

	// The first click moved the text past the revision the link recorded.
	out = r.followFramed(LinkClick{Record: m.last(), Surface: "test.surface", Click: 2})
	require.True(t, out.Authorised, out.Reason)
	assert.Equal(t, opwire.PhaseConflict, out.Outcome.Phase, "the window changed since the link was made")
}

// A followed link's call is a call of the task: it comes off the budget, and
// with the budget spent the link is followed as an authorless one.
func TestFollowLink_SpendsACallOfTheBudget(t *testing.T) {
	r, m := linkRig(t)
	g := r.grant(ModeAct)
	require.Equal(t, "completed", r.call(g, "k1", "get_text", "{}").Phase)
	_, err := r.makeLink(g, "k2", "set_text", `{"text":"linked"}`)
	require.NoError(t, err)
	used := func() (n int) {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		return r.svc.tasks[g.Handle].callsUsed
	}
	before := used()

	out := r.followFramed(LinkClick{Record: m.last(), Surface: "test.surface", Click: 1})
	require.True(t, out.Authorised, out.Reason)
	require.Equal(t, "linked", r.host.docs[7].text)
	assert.Equal(t, before+1, used(), "the followed call is counted")

	require.Equal(t, "completed", r.call(g, "k3", "get_text", "{}").Phase)
	_, err = r.makeLink(g, "k4", "set_text", `{"text":"again"}`)
	require.NoError(t, err)
	r.svc.mu.Lock()
	r.svc.tasks[g.Handle].callsBudget = r.svc.tasks[g.Handle].callsUsed
	r.svc.mu.Unlock()
	spent := used()
	out = r.followFramed(LinkClick{Record: m.last(), Surface: "test.surface", Click: 1})
	assert.False(t, out.Authorised, "no call is left")
	assert.Equal(t, "linked", r.host.docs[7].text)
	assert.Equal(t, spent, used(), "a click that ran nothing spends nothing")
}

func TestFollowLink_NotAuthorisedOnceTheGrantStopsCovering(t *testing.T) {
	r, m := linkRig(t)
	g := r.grant(ModeAct)
	require.Equal(t, "completed", r.call(g, "k1", "get_text", "{}").Phase)
	_, err := r.makeLink(g, "k2", "set_text", `{"text":"linked"}`)
	require.NoError(t, err)
	rec := m.last()

	r.svc.mu.Lock()
	r.svc.tasks[g.Handle].entries[7].mode = ModeObserve
	r.svc.mu.Unlock()
	out := r.svc.FollowLink(context.Background(), LinkClick{Record: rec, Click: 1})
	assert.False(t, out.Authorised, "observe mode")
	assert.Equal(t, "start", r.host.docs[7].text)

	require.NoError(t, r.cli.Stop(context.Background(), g.Handle))
	out = r.svc.FollowLink(context.Background(), LinkClick{Record: rec, Click: 2})
	assert.False(t, out.Authorised)
	assert.Contains(t, out.Reason, "ended")
}

// A click whose call the launch would not run opens no window: the window
// would be left behind with nothing in it (review, 2026-11-26).
func TestFollowLink_ARefusedCallOpensNoWindow(t *testing.T) {
	r, m := linkRig(t)
	g, err := r.cli.Request(context.Background(), GrantRequest{Plan: "write a doc", Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 2}}})
	require.NoError(t, err)
	_, err = r.cli.MakeLink(context.Background(), MakeLinkRequest{CallRequest: CallRequest{Handle: g.Handle, Key: "k1", Operation: "set_text", Args: `{"text":"linked"}`},
		Target: LinkTargetOpen, App: "doc"})
	require.NoError(t, err)
	rec := m.last()
	r.svc.mu.Lock()
	r.svc.tasks[g.Handle].callsUsed = r.svc.tasks[g.Handle].callsBudget
	r.svc.mu.Unlock()
	r.host.mu.Lock()
	before := len(r.host.engines)
	r.host.mu.Unlock()
	out := r.svc.FollowLink(context.Background(), LinkClick{Record: rec, Click: 1})
	assert.False(t, out.Authorised)
	assert.False(t, out.Opened)
	assert.Contains(t, out.Reason, "budget")
	r.host.mu.Lock()
	assert.Equal(t, before, len(r.host.engines), "no window was opened")
	r.host.mu.Unlock()
}

// A raise link is minted when any way the grant gives to reach the app runs
// the call, whatever order the grant's windows are met in.
func TestMakeLink_RaiseIsDecidedOverEveryWindowOfTheApp(t *testing.T) {
	for i := 0; i < 20; i++ {
		r, _ := linkRig(t)
		g, err := r.cli.Request(context.Background(), GrantRequest{Plan: "edit", Entries: []GrantEntry{{Instance: r.docKey, Mode: ModeAct}}})
		require.NoError(t, err)
		r.svc.mu.Lock()
		t0 := r.svc.tasks[g.Handle]
		t0.entries[99] = &entry{instance: 99, app: docAppId, alias: "doc", mode: ModeObserve}
		r.svc.mu.Unlock()
		_, err = r.cli.MakeLink(context.Background(), MakeLinkRequest{CallRequest: CallRequest{Handle: g.Handle, Key: "k1", Operation: "set_text", Args: `{"text":"x"}`},
			Target: LinkTargetRaise, App: "doc"})
		require.NoError(t, err, "the act-mode window runs it")
	}
}

func TestLinkLive_FollowsTheEpochAndTheDeadline(t *testing.T) {
	r, _ := linkRig(t)
	g := r.grant(ModeAct)
	r.svc.mu.Lock()
	epoch := r.svc.tasks[g.Handle].epoch
	r.svc.mu.Unlock()
	assert.True(t, r.svc.LinkLive(g.Task, epoch))
	assert.False(t, r.svc.LinkLive(g.Task, epoch+1), "another epoch")
	r.expire(g)
	assert.False(t, r.svc.LinkLive(g.Task, epoch), "past the deadline")
}
