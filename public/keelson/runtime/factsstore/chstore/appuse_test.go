package chstore_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/data/storeexec"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// useFixture writes use and action rows as a host's trail does.
type useFixture struct {
	t  *testing.T
	st *trail.TrailStore
	n  uint64
	// conversation is the one the next calls belong to; empty for none.
	conversation string
}

func newUseFixture(t *testing.T) (f *useFixture) {
	t.Helper()
	exec, err := storeexec.New(chclient.New(chclient.ConfigFromEnv(), nil), nil)
	require.NoError(t, err)
	f = &useFixture{t: t, st: trail.NewTrailStore(exec, nil, trail.TrailStoreConfig{Table: "runtime_chstore_test.facts"})}
	t.Cleanup(func() { f.st.Close() })
	return
}

func (inst *useFixture) begin(run string, appId string, key uint64, at time.Time) (b *trail.TrailEntityBuilder, id uint64) {
	inst.n++
	id = inst.n
	b = inst.st.Begin(inst.t.Context(), id, at, trail.TrailEnvelope{NaturalKey: []byte("use-" + strconv.FormatUint(id, 10))})
	b.AddOrigin(trail.Origin{Id: id, Run: run, App: appId, Instance: key})
	return
}

func (inst *useFixture) use(run string, appId string, key uint64, at time.Time, u trail.WindowUse) {
	b, id := inst.begin(run, appId, key, at)
	u.Id, u.Kind = id, "windowUse"
	b.AddWindowUse(u)
	require.NoError(inst.t, b.Commit())
}

// call is the row of a call's end, the coordinator's window its origin.
func (inst *useFixture) call(run string, task string, appId string, key uint64, op string, phase string, at time.Time, edit func(a *trail.AgentAction)) {
	b, id := inst.begin(run, "coordinator", 99, at)
	b.AddDelegation(trail.Delegation{Id: id, Task: task, Epoch: 1, Call: option.Some("c" + strconv.FormatUint(id, 10))})
	if inst.conversation != "" {
		b.AddConversation(trail.Conversation{Id: id, Conversation: inst.conversation})
	}
	a := trail.AgentAction{Id: id, Kind: "agentAction", Key: "k" + strconv.FormatUint(id, 10), Instance: key, App: appId, Operation: op,
		Effect: "view", Decision: "final", Phase: phase}
	if edit != nil {
		edit(&a)
	}
	b.AddAgentAction(a)
	require.NoError(inst.t, b.Commit())
}

// The person's use and the agents' are told apart, a window both used counts
// for both, and a scene's and a benchmark's runs count for neither.
func TestStore_AppUse_TellsPersonAgentAndTestApart_LiveCH(t *testing.T) {
	s, cleanup := newLiveStore(t)
	defer cleanup()
	t0 := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for run, driver := range map[string]string{"desk": factsstore.DriverHost, "old": "", "sc": factsstore.DriverScene, "be": factsstore.DriverBench} {
		_, err := s.WriteRuntimeStart(t.Context(), factsstore.RuntimeStartRow{RunId: run, Hostname: "h", Driver: driver, Ts: t0})
		require.NoError(t, err)
	}
	open := func(run string, key uint64) {
		for i, phase := range []factsstore.AppLifecyclePhaseE{factsstore.AppLifecyclePhaseStarted, factsstore.AppLifecyclePhaseStopped} {
			_, err := s.WriteAppLifecycle(t.Context(), factsstore.AppLifecycleRow{RunId: run, AppId: "play", TileKey: key, Phase: phase,
				Ts: t0.Add(time.Duration(i) * time.Minute)})
			require.NoError(t, err)
		}
	}
	open("desk", 1) // the person and an agent
	open("desk", 2) // an agent opened it, nobody touched it
	open("desk", 3) // untouched
	open("old", 1)  // from before the record: not known
	open("sc", 1)
	open("be", 1)
	open("desk", 4) // opened under a test grant
	_, err := s.WriteAppLifecycle(t.Context(), factsstore.AppLifecycleRow{RunId: "desk", AppId: "svc", TileKey: 5, Phase: factsstore.AppLifecyclePhaseStarted, Opener: factsstore.OpenerService, Ts: t0})
	require.NoError(t, err)

	f := newUseFixture(t)
	last := t0.Add(50 * time.Second)
	used := trail.WindowUse{ActiveMs: 61500, LastInputMs: uint64(last.UnixMilli()), Commands: []string{"run", "set_sql"}, CommandCounts: []uint64{3, 2}}
	f.use("desk", "play", 1, t0.Add(time.Minute), used)
	f.use("desk", "play", 2, t0.Add(time.Minute), trail.WindowUse{})
	f.use("desk", "play", 3, t0.Add(time.Minute), trail.WindowUse{})
	f.use("sc", "play", 1, t0.Add(time.Minute), used)
	f.use("be", "play", 1, t0.Add(time.Minute), used)
	f.call("desk", "t1", "play", 1, "run", "completed", t0.Add(10*time.Second), nil)
	f.call("desk", "t1", "play", 1, "run", "accepted", t0.Add(10*time.Second), func(a *trail.AgentAction) { a.Decision = "dispatch" })
	f.call("desk", "t2", "play", 1, "run", "conflict", t0.Add(20*time.Second), nil)
	f.call("desk", "t2", "play", 2, factsstore.OperationOpenWindow, "completed", t0.Add(30*time.Second), nil)
	f.call("desk", "t2", "play", 0, "help", "completed", t0.Add(40*time.Second), nil)
	f.call("desk", "t9", "play", 3, "run", "completed", t0.Add(45*time.Second), func(a *trail.AgentAction) { a.Test = true })
	f.call("desk", "t9", "play", 4, factsstore.OperationOpenWindow, "completed", t0.Add(time.Second), func(a *trail.AgentAction) { a.Test = true })
	f.call("sc", "t3", "play", 1, "run", "completed", t0.Add(45*time.Second), nil)
	_, err = f.st.Flush(context.Background())
	require.NoError(t, err)

	rows, err := s.AppUse(context.Background(), factsstore.AppTrailFilter{Since: t0.Add(-time.Minute)})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, factsstore.AppUseRow{AppId: "play", Windows: 4, Unrecorded: 1, TestWindows: 3,
		PersonWindows: 1, PersonActive: 61500 * time.Millisecond, PersonCommands: 5, PersonLast: last,
		AgentWindows: 2, AgentOpened: 1, AgentCalls: 3, AgentUndone: 1, AgentTasks: 2, AgentLast: t0.Add(40 * time.Second)}, rows[0])

	cmds, err := s.AppCommands(context.Background(), factsstore.AppTrailFilter{Since: t0.Add(-time.Minute)})
	require.NoError(t, err)
	assert.Equal(t, []factsstore.AppCommandRow{
		{AppId: "play", Operation: "run", Effect: "view", PersonRuns: 3, PersonWindows: 1, AgentCalls: 2, AgentUndone: 1, AgentTasks: 2, AgentLast: t0.Add(20 * time.Second)},
		{AppId: "play", Operation: "set_sql", PersonRuns: 2, PersonWindows: 1},
		{AppId: "play", Operation: "help", Effect: "view", AgentCalls: 1, AgentTasks: 1, AgentLast: t0.Add(40 * time.Second)},
	}, cmds)

	// What reaches over the look-back's edge: a scene that started before it is
	// a scene still, and a window that was opened before it was used since.
	late, err := s.AppUse(context.Background(), factsstore.AppTrailFilter{Since: t0.Add(30 * time.Second)})
	require.NoError(t, err)
	require.Len(t, late, 1)
	assert.Zero(t, late[0].Windows)
	assert.EqualValues(t, 1, late[0].PersonWindows, "the desk's, and neither the scene's nor the benchmark's")
	assert.EqualValues(t, 5, late[0].PersonCommands)

	none, err := s.AppUse(context.Background(), factsstore.AppTrailFilter{Since: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	assert.Empty(t, none)
}

// A window is counted under who opened it: by the stamp where there is one,
// else by the call or the request that names it, else as not known.
func TestStore_AppLaunches_LiveCH(t *testing.T) {
	s, cleanup := newLiveStore(t)
	defer cleanup()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	before := today.Add(-24 * time.Hour)
	for run, driver := range map[string]string{"desk": factsstore.DriverHost, "sc": factsstore.DriverScene} {
		_, err := s.WriteRuntimeStart(t.Context(), factsstore.RuntimeStartRow{RunId: run, Hostname: "h", Driver: driver, Ts: before})
		require.NoError(t, err)
	}
	var key uint64
	open := func(run string, by factsstore.OpenerE, from app.AppIdT, at time.Time) uint64 {
		key++
		_, err := s.WriteAppLifecycle(t.Context(), factsstore.AppLifecycleRow{RunId: run, AppId: "play", TileKey: key, Phase: factsstore.AppLifecyclePhaseStarted, Opener: by, OpenerApp: from, Ts: at})
		require.NoError(t, err)
		return key
	}
	asked := func(k uint64, caller app.AppIdT) {
		_, err := s.WriteLaunch(t.Context(), factsstore.LaunchRow{RunId: "desk", CallerAppId: caller, TargetAppId: "play", TileKey: k, Ts: today})
		require.NoError(t, err)
	}
	open("desk", factsstore.OpenerPerson, "", before.Add(time.Hour))
	open("desk", factsstore.OpenerPerson, "", today)
	open("desk", factsstore.OpenerPerson, "", today.Add(time.Second))
	asked(open("desk", factsstore.OpenerApp, "chat", today), "chat")
	open("desk", factsstore.OpenerHost, "", today)
	open("desk", factsstore.OpenerAgent, "", today)
	open("sc", factsstore.OpenerHost, "", today)
	byAgent := open("desk", "", "", today)
	asked(open("desk", "", "", today), "notes")
	asked(open("desk", "", "", today), factsstore.WorkingsetCallerAppId)
	open("desk", factsstore.OpenerService, "", today) // no window
	f := newUseFixture(t)
	f.call("desk", "t", "play", byAgent, factsstore.OperationOpenWindow, "completed", today, nil)
	underTest := open("desk", factsstore.OpenerAgent, "", today)
	f.call("desk", "t9", "play", underTest, factsstore.OperationOpenWindow, "completed", today, func(a *trail.AgentAction) { a.Test = true })
	_, err := f.st.Flush(context.Background())
	require.NoError(t, err)

	rows, err := s.AppLaunches(context.Background(), factsstore.AppTrailFilter{Since: before})
	require.NoError(t, err)
	assert.Equal(t, []factsstore.AppLaunchRow{
		{AppId: "play", Day: today, Opener: "", Launches: 1, LastAt: today},
		{AppId: "play", Day: today, Opener: factsstore.OpenerAgent, Launches: 2, LastAt: today},
		{AppId: "play", Day: today, Opener: factsstore.OpenerApp, OpenerApp: "chat", Launches: 1, LastAt: today},
		{AppId: "play", Day: today, Opener: factsstore.OpenerApp, OpenerApp: "notes", Launches: 1, LastAt: today},
		{AppId: "play", Day: today, Opener: factsstore.OpenerHost, Launches: 1, LastAt: today},
		{AppId: "play", Day: today, Opener: factsstore.OpenerPerson, Launches: 2, LastAt: today.Add(time.Second)},
		{AppId: "play", Day: today, Opener: factsstore.OpenerTest, Launches: 2, LastAt: today},
		{AppId: "play", Day: before, Opener: factsstore.OpenerPerson, Launches: 1, LastAt: before.Add(time.Hour)},
	}, rows)
}

// Two apps are used together when one session used both: a run for the
// person, a conversation for an agent, or a task that belongs to none.
func TestStore_AppPairs_LiveCH(t *testing.T) {
	s, cleanup := newLiveStore(t)
	defer cleanup()
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for run, driver := range map[string]string{"r1": factsstore.DriverHost, "r2": factsstore.DriverHost, "sc": factsstore.DriverScene} {
		_, err := s.WriteRuntimeStart(t.Context(), factsstore.RuntimeStartRow{RunId: run, Hostname: "h", Driver: driver, Ts: at})
		require.NoError(t, err)
	}
	f := newUseFixture(t)
	used := trail.WindowUse{LastInputMs: uint64(at.UnixMilli())}
	f.use("r1", "a", 1, at, used)
	f.use("r1", "a", 2, at, used) // a second window of an app is no second use
	f.use("r1", "b", 3, at, used)
	f.use("r1", "c", 4, at, trail.WindowUse{}) // untouched
	f.use("r2", "a", 1, at, used)
	f.use("r2", "b", 2, at, used)
	f.use("r2", "d", 3, at, used)
	f.use("sc", "a", 1, at, used)
	f.use("sc", "c", 2, at, used)

	f.call("r1", "t1", "a", 1, "run", "completed", at, nil)
	f.call("r1", "t1", "b", 3, "run", "refused", at, nil)
	f.call("r1", "t1", "c", 0, "help", "completed", at, nil)
	f.call("r1", "t2", "a", 1, "run", "completed", at, nil)
	f.call("r1", "t2", "b", 3, factsstore.OperationOpenWindow, "completed", at, nil)
	// Two tasks of one conversation are one session.
	f.conversation = "chat-1"
	f.call("r1", "t3", "c", 4, "run", "completed", at, nil)
	f.call("r2", "t4", "d", 3, "run", "completed", at, nil)
	_, err := f.st.Flush(context.Background())
	require.NoError(t, err)

	rows, err := s.AppPairs(context.Background(), factsstore.AppTrailFilter{Since: at.Add(-time.Minute)})
	require.NoError(t, err)
	got := make(map[string]uint64)
	for _, r := range rows {
		got[string(r.Operator)+" "+string(r.AppId)+string(r.WithAppId)] = r.Sessions
		assert.Equal(t, at, r.LastAt)
	}
	assert.Equal(t, map[string]uint64{
		"person aa": 2, "person bb": 2, "person dd": 1, "person ab": 2, "person ad": 1, "person bd": 1,
		"agent aa": 2, "agent bb": 1, "agent cc": 1, "agent dd": 1, "agent ab": 1, "agent cd": 1,
	}, got)
}
