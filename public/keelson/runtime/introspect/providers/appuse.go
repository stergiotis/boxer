package providers

import (
	"context"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Who uses each app, over the app trail's look-back (ADR-0444, proposed):
// folded per app, operation, day or pair in the store, so that a busy month of
// test runs cannot push a person's sessions past a cap.

const (
	// TableAppUse is who used each app's windows: the person, agents, or a
	// test run.
	TableAppUse = "app_use"
	// TableAppCommands is how often the person and agents used each
	// operation of an app.
	TableAppCommands = "app_commands"
	// TableAppLaunches is how many windows of each app opened, by day and by
	// who opened them.
	TableAppLaunches = "app_launches"
	// TableAppPairs is how many sessions of the person and of agents used
	// two apps together.
	TableAppPairs = "app_pairs"
	// appUseLimit caps the tables, and appLaunchesLimit the one with a row per
	// app, day and opener: the store reads no more.
	appUseLimit      = 5000
	appLaunchesLimit = 10000
)

type appUseProvider struct {
	reader factsstore.AppUseReaderI
}

func (appUseProvider) Name() string                         { return TableAppUse }
func (appUseProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (appUseProvider) Schema() *arrow.Schema                { return appUseTable(nil).Schema() }

func (p appUseProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	var rows []factsstore.AppUseRow
	if p.reader != nil {
		ctx, cancel := introspect.BoundRead(ctx, appTrailTimeout)
		defer cancel()
		var err error
		if rows, err = p.reader.AppUse(ctx, appTrailFilter(appUseLimit)); err != nil {
			return nil, eb.Build().Str("table", TableAppUse).Errorf("app trail read: %w", err)
		}
	}
	return appUseTable(rows).Build(proj, len(rows)), nil
}

func appUseTable(rows []factsstore.AppUseRow) *introspect.Table {
	return introspect.NewTable().
		String("app_id", func(i int) string { return string(rows[i].AppId) }).
		// Windows opened outside tests; those of a scene, a benchmark or a test
		// grant are in test_windows.
		Uint64("windows", func(i int) uint64 { return rows[i].Windows }).
		// Those of them without a use record, so whether a person used them
		// is not known.
		Uint64("unrecorded_windows", func(i int) uint64 { return rows[i].Unrecorded }).
		Uint64("test_windows", func(i int) uint64 { return rows[i].TestWindows }).
		Uint64("person_windows", func(i int) uint64 { return rows[i].PersonWindows }).
		// A lower bound: the time between inputs close enough together.
		Int64("person_active_ms", func(i int) int64 { return rows[i].PersonActive.Milliseconds() }).
		Uint64("person_commands", func(i int) uint64 { return rows[i].PersonCommands }).
		// 0 when no input was recorded, as agent_last_ms without a call.
		Int64("person_last_ms", func(i int) int64 { return unixMsOrZero(rows[i].PersonLast) }).
		Uint64("agent_windows", func(i int) uint64 { return rows[i].AgentWindows }).
		Uint64("agent_opened_windows", func(i int) uint64 { return rows[i].AgentOpened }).
		Uint64("agent_calls", func(i int) uint64 { return rows[i].AgentCalls }).
		// Calls refused, failed, cancelled or in conflict with the window.
		Uint64("agent_calls_undone", func(i int) uint64 { return rows[i].AgentUndone }).
		Uint64("agent_tasks", func(i int) uint64 { return rows[i].AgentTasks }).
		Int64("agent_last_ms", func(i int) int64 { return unixMsOrZero(rows[i].AgentLast) })
}

type appCommandsProvider struct {
	reader factsstore.AppUseReaderI
}

func (appCommandsProvider) Name() string                         { return TableAppCommands }
func (appCommandsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (appCommandsProvider) Schema() *arrow.Schema                { return appCommandsTable(nil).Schema() }

func (p appCommandsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	var rows []factsstore.AppCommandRow
	if p.reader != nil {
		ctx, cancel := introspect.BoundRead(ctx, appTrailTimeout)
		defer cancel()
		var err error
		if rows, err = p.reader.AppCommands(ctx, appTrailFilter(appUseLimit)); err != nil {
			return nil, eb.Build().Str("table", TableAppCommands).Errorf("app trail read: %w", err)
		}
	}
	return appCommandsTable(rows).Build(proj, len(rows)), nil
}

func appCommandsTable(rows []factsstore.AppCommandRow) *introspect.Table {
	return introspect.NewTable().
		String("app_id", func(i int) string { return string(rows[i].AppId) }).
		String("operation", func(i int) string { return rows[i].Operation }).
		// Empty when no agent called it: the agents' record is what names it.
		String("effect", func(i int) string { return rows[i].Effect }).
		Uint64("person_runs", func(i int) uint64 { return rows[i].PersonRuns }).
		Uint64("person_windows", func(i int) uint64 { return rows[i].PersonWindows }).
		Uint64("agent_calls", func(i int) uint64 { return rows[i].AgentCalls }).
		Uint64("agent_calls_undone", func(i int) uint64 { return rows[i].AgentUndone }).
		Uint64("agent_tasks", func(i int) uint64 { return rows[i].AgentTasks }).
		Int64("agent_last_ms", func(i int) int64 { return unixMsOrZero(rows[i].AgentLast) })
}

// unknownOpener is how the tables spell an opener no record names.
const unknownOpener = "unknown"

type appLaunchesProvider struct {
	reader factsstore.AppUseReaderI
}

func (appLaunchesProvider) Name() string                         { return TableAppLaunches }
func (appLaunchesProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (appLaunchesProvider) Schema() *arrow.Schema                { return appLaunchesTable(nil).Schema() }

func (p appLaunchesProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	var rows []factsstore.AppLaunchRow
	if p.reader != nil {
		ctx, cancel := introspect.BoundRead(ctx, appTrailTimeout)
		defer cancel()
		var err error
		if rows, err = p.reader.AppLaunches(ctx, appTrailFilter(appLaunchesLimit)); err != nil {
			return nil, eb.Build().Str("table", TableAppLaunches).Errorf("app trail read: %w", err)
		}
	}
	return appLaunchesTable(rows).Build(proj, len(rows)), nil
}

func appLaunchesTable(rows []factsstore.AppLaunchRow) *introspect.Table {
	return introspect.NewTable().
		String("app_id", func(i int) string { return string(rows[i].AppId) }).
		// The day in UTC, as 2026-12-27: text that toDate reads.
		String("day", func(i int) string { return rows[i].Day.UTC().Format(time.DateOnly) }).
		// person, agent, app, host (what the desktop was started with), test
		// (a scene's or a benchmark's run, or a test grant), or unknown.
		String("opened_by", func(i int) string {
			if rows[i].Opener == "" {
				return unknownOpener
			}
			return string(rows[i].Opener)
		}).
		// The app that asked, where opened_by is app.
		String("opener_app", func(i int) string { return string(rows[i].OpenerApp) }).
		Uint64("launches", func(i int) uint64 { return rows[i].Launches }).
		Int64("last_ms", func(i int) int64 { return unixMsOrZero(rows[i].LastAt) })
}

type appPairsProvider struct {
	reader factsstore.AppUseReaderI
}

func (appPairsProvider) Name() string                         { return TableAppPairs }
func (appPairsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (appPairsProvider) Schema() *arrow.Schema                { return appPairsTable(nil).Schema() }

func (p appPairsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	var rows []factsstore.AppPairRow
	if p.reader != nil {
		ctx, cancel := introspect.BoundRead(ctx, appTrailTimeout)
		defer cancel()
		var err error
		if rows, err = p.reader.AppPairs(ctx, appTrailFilter(appUseLimit)); err != nil {
			return nil, eb.Build().Str("table", TableAppPairs).Errorf("app trail read: %w", err)
		}
	}
	full := bothWays(rows)
	return appPairsTable(full).Build(proj, len(full)), nil
}

// appPair is a row of app_pairs: a pair from one app's side.
type appPair struct {
	factsstore.AppPairRow
	appSessions uint64
}

// bothWays gives each pair a row from either app's side, with how many
// sessions used that app at all, so that a filter on app_id finds all of its
// partners and a share needs no join. Linear in the rows.
func bothWays(rows []factsstore.AppPairRow) (out []appPair) {
	type side struct {
		operator factsstore.OpenerE
		appId    app.AppIdT
	}
	all := make(map[side]uint64, len(rows))
	for _, r := range rows {
		if r.AppId == r.WithAppId {
			all[side{r.Operator, r.AppId}] = r.Sessions
		}
	}
	out = make([]appPair, 0, 2*len(rows))
	for _, r := range rows {
		out = append(out, appPair{r, all[side{r.Operator, r.AppId}]})
		if r.AppId != r.WithAppId {
			r.AppId, r.WithAppId = r.WithAppId, r.AppId
			out = append(out, appPair{r, all[side{r.Operator, r.AppId}]})
		}
	}
	return
}

func appPairsTable(rows []appPair) *introspect.Table {
	return introspect.NewTable().
		// person or agent.
		String("operator", func(i int) string { return string(rows[i].Operator) }).
		String("app_id", func(i int) string { return string(rows[i].AppId) }).
		// Equal to app_id on the row that counts the app's own sessions.
		String("with_app_id", func(i int) string { return string(rows[i].WithAppId) }).
		Uint64("sessions", func(i int) uint64 { return rows[i].Sessions }).
		// The sessions that used app_id, with or without the other.
		Uint64("app_sessions", func(i int) uint64 { return rows[i].appSessions }).
		Int64("last_ms", func(i int) int64 { return unixMsOrZero(rows[i].LastAt) })
}
