package providers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
)

// fakeTrail is an AppTrailReaderI over fixed rows, recording what it was
// asked for.
type fakeTrail struct {
	runs    []factsstore.AppRunRow
	logs    []factsstore.AppLogRow
	audit   []factsstore.AppAuditRow
	use     []factsstore.AppUseRow
	cmds    []factsstore.AppCommandRow
	opens   []factsstore.AppLaunchRow
	pairs   []factsstore.AppPairRow
	err     error
	filters []factsstore.AppTrailFilter
	perApp  uint32
}

func (inst *fakeTrail) AppRuns(ctx context.Context, f factsstore.AppTrailFilter) ([]factsstore.AppRunRow, error) {
	inst.filters = append(inst.filters, f)
	return inst.runs, inst.err
}
func (inst *fakeTrail) AppLogTail(ctx context.Context, f factsstore.AppTrailFilter, perApp uint32) ([]factsstore.AppLogRow, error) {
	inst.filters = append(inst.filters, f)
	inst.perApp = perApp
	return inst.logs, inst.err
}
func (inst *fakeTrail) AppAuditSummary(ctx context.Context, f factsstore.AppTrailFilter) ([]factsstore.AppAuditRow, error) {
	inst.filters = append(inst.filters, f)
	return inst.audit, inst.err
}

func (inst *fakeTrail) AppUse(ctx context.Context, f factsstore.AppTrailFilter) ([]factsstore.AppUseRow, error) {
	inst.filters = append(inst.filters, f)
	return inst.use, inst.err
}
func (inst *fakeTrail) AppCommands(ctx context.Context, f factsstore.AppTrailFilter) ([]factsstore.AppCommandRow, error) {
	inst.filters = append(inst.filters, f)
	return inst.cmds, inst.err
}

func (inst *fakeTrail) AppLaunches(ctx context.Context, f factsstore.AppTrailFilter) ([]factsstore.AppLaunchRow, error) {
	inst.filters = append(inst.filters, f)
	return inst.opens, inst.err
}
func (inst *fakeTrail) AppPairs(ctx context.Context, f factsstore.AppTrailFilter) ([]factsstore.AppPairRow, error) {
	inst.filters = append(inst.filters, f)
	return inst.pairs, inst.err
}

// trailFacts is a facts store that also reads the trail, as chstore does.
type trailFacts struct {
	factsstore.FactsStoreI
	*fakeTrail
}

func TestAppTrailTablesRenderRows(t *testing.T) {
	at := time.Date(2026, 9, 25, 10, 0, 0, 0, time.UTC)
	fake := &fakeTrail{
		runs:  []factsstore.AppRunRow{{RunId: "r1", AppId: "a", InstanceKey: 2, StartedAt: at, StopReason: "", RunSeenAt: at.Add(time.Minute)}},
		logs:  []factsstore.AppLogRow{{Ts: at, AppId: "a", InstanceKey: 2, RunId: "r1", Level: "warn", Message: "m", Error: "e"}},
		audit: []factsstore.AppAuditRow{{AppId: "a", Subject: "s", Result: "ok", Requests: 3, FirstAt: at, LastAt: at, MeanLatencyMs: 1.5, MaxLatencyMs: 2}},
		use:   []factsstore.AppUseRow{{AppId: "a", Windows: 2, PersonWindows: 1, PersonActive: 1500 * time.Millisecond, PersonLast: at}},
		cmds:  []factsstore.AppCommandRow{{AppId: "a", Operation: "run", PersonRuns: 2, AgentCalls: 1, AgentLast: at}},
		opens: []factsstore.AppLaunchRow{{AppId: "a", Day: at, Launches: 1, LastAt: at}},
		pairs: []factsstore.AppPairRow{{Operator: factsstore.OpenerPerson, AppId: "a", WithAppId: "a", Sessions: 1, LastAt: at}},
	}
	r := introspect.NewRegistry()
	require.NoError(t, RegisterAppTrail(r, trailFacts{FactsStoreI: factsstore.NewInMemoryFactsStore(), fakeTrail: fake}))
	for _, name := range []string{TableAppRuns, TableAppLogs, TableAppAudit, TableAppUse, TableAppCommands, TableAppLaunches, TableAppPairs} {
		p, ok := r.Lookup(name)
		require.True(t, ok, name)
		rec, err := p.Snapshot(t.Context(), introspect.AllColumns())
		require.NoError(t, err, name)
		assert.EqualValues(t, 1, rec.NumRows(), name)
		rec.Release()
	}
	require.Len(t, fake.filters, 7)
	for _, f := range fake.filters {
		assert.WithinDuration(t, time.Now().Add(-appTrailLookBack), f.Since, time.Minute, "every table reads over the look-back")
		assert.NotZero(t, f.Limit, "and under a cap")
	}
	assert.EqualValues(t, appLogsPerApp, fake.perApp)

	rec := appRunsTable(fake.runs).Build(introspect.AllColumns(), 1)
	defer rec.Release()
	stopped := rec.Column(rec.Schema().FieldIndices("stopped_ms")[0]).(*array.Int64)
	assert.Zero(t, stopped.Value(0), "an open session has no stop, not a 1970 one")
	started := rec.Column(rec.Schema().FieldIndices("started_ms")[0]).(*array.Int64)
	assert.Equal(t, at.UnixMilli(), started.Value(0))
	seen := rec.Column(rec.Schema().FieldIndices("run_seen_ms")[0]).(*array.Int64)
	assert.Equal(t, at.Add(time.Minute).UnixMilli(), seen.Value(0))
	use := appUseTable(fake.use).Build(introspect.AllColumns(), 1)
	defer use.Release()
	col := func(name string) int64 {
		return use.Column(use.Schema().FieldIndices(name)[0]).(*array.Int64).Value(0)
	}
	assert.EqualValues(t, 1500, col("person_active_ms"))
	assert.Equal(t, at.UnixMilli(), col("person_last_ms"))
	assert.Zero(t, col("agent_last_ms"), "no agent used it")
	assert.Empty(t, appLogsTable(nil).Schema().FieldIndices("stack"), "the stack is never a column")
}

func TestAppTrailWithoutAReaderIsEmpty(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, RegisterAppTrail(r, factsstore.NewInMemoryFactsStore()))
	require.NoError(t, RegisterAppTrail(introspect.NewRegistry(), nil))
	for _, name := range []string{TableAppRuns, TableAppLogs, TableAppAudit, TableAppUse, TableAppCommands, TableAppLaunches, TableAppPairs} {
		p, ok := r.Lookup(name)
		require.True(t, ok, name)
		rec, err := p.Snapshot(t.Context(), introspect.AllColumns())
		require.NoError(t, err)
		assert.Zero(t, rec.NumRows())
		rec.Release()
	}
}

func TestAppTrailReportsAFailedRead(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, RegisterAppTrail(r, trailFacts{FactsStoreI: factsstore.NewInMemoryFactsStore(), fakeTrail: &fakeTrail{err: errors.New("down")}}))
	p, _ := r.Lookup(TableAppLogs)
	_, err := p.Snapshot(t.Context(), introspect.AllColumns())
	assert.ErrorContains(t, err, "down")
}

// A pair is found from either app, with how many sessions used that app.
func TestAppPairsReadFromEitherSide(t *testing.T) {
	pair := func(op factsstore.OpenerE, a, b app.AppIdT, n uint64) factsstore.AppPairRow {
		return factsstore.AppPairRow{Operator: op, AppId: a, WithAppId: b, Sessions: n}
	}
	got := bothWays([]factsstore.AppPairRow{
		pair(factsstore.OpenerPerson, "a", "a", 5), pair(factsstore.OpenerPerson, "b", "b", 3), pair(factsstore.OpenerAgent, "a", "a", 2),
		pair(factsstore.OpenerPerson, "a", "b", 2),
	})
	assert.Equal(t, []appPair{
		{pair(factsstore.OpenerPerson, "a", "a", 5), 5}, {pair(factsstore.OpenerPerson, "b", "b", 3), 3}, {pair(factsstore.OpenerAgent, "a", "a", 2), 2},
		{pair(factsstore.OpenerPerson, "a", "b", 2), 5}, {pair(factsstore.OpenerPerson, "b", "a", 2), 3},
	}, got)

	at := time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC)
	rec := appLaunchesTable([]factsstore.AppLaunchRow{{AppId: "a", Day: at}}).Build(introspect.AllColumns(), 1)
	defer rec.Release()
	assert.Equal(t, "2026-12-27", rec.Column(1).(*array.String).Value(0))
	assert.Equal(t, "unknown", rec.Column(2).(*array.String).Value(0))
}
