package chstore

// Who uses an app (ADR-0444, proposed): the person, from the use record the
// window host leaves as a window closes, and agents, from the action record.
// Both reads are folded and bounded, for the reason apptrail.go gives.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsschema/factsread"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/vocab"
)

var _ factsstore.AppUseReaderI = (*Store)(nil)

// testRunsSql selects the runs that drove their windows themselves, whose
// input is nobody's: a scene's host and a benchmark's. No look-back applies:
// a run that started before it still has windows within it.
func testRunsSql(table string) string {
	return fmt.Sprintf("SELECT %s FROM %s WHERE %s AND %s IN (%s, %s)",
		sym(vocab.MembRuntimeRun), table, appTrailWhere(vocab.MembKindRuntimeRun.GetId().Value(), time.Time{}, nil),
		sym(vocab.MembRunDriver), quoteSqlString(factsstore.DriverScene), quoteSqlString(factsstore.DriverBench))
}

// notDoneSql is the phases of a call that was not carried out, as the trail
// views bucket them.
func notDoneSql() string {
	phases := opwire.PhasesOf(opwire.ResultNotDone)
	q := make([]string, 0, len(phases))
	for _, p := range phases {
		q = append(q, quoteSqlString(p.String()))
	}
	return strings.Join(q, ", ")
}

// startedWhere selects the rows of windows that opened. A service leaves the
// same row and is no window.
func startedWhere(filter factsstore.AppTrailFilter, b binds) string {
	return appTrailWhere(vocab.MembKindAppLifecycle.GetId().Value(), filter.Since, b) +
		" AND " + buildLifecycleColumnExprs().phase + " = 'started'" +
		" AND " + sym(vocab.MembLifecycleOpener) + " != " + quoteSqlString(string(factsstore.OpenerService))
}

// agentFinalWhere keeps one row per call, that of its end, and drops the
// calls of test grants.
func agentFinalWhere(filter factsstore.AppTrailFilter, b binds) string {
	return agentEndWhere(filter, b) + " AND NOT " + factsread.Scalar("bool", vocab.MembAgentActionTest)
}

// agentEndWhere is agentFinalWhere with the calls of test grants.
func agentEndWhere(filter factsstore.AppTrailFilter, b binds) string {
	return appTrailWhere(vocab.MembKindAgentAction.GetId().Value(), filter.Since, b) +
		" AND " + sym(vocab.MembAgentActionDecision) + " = 'final'" +
		" AND " + sym(vocab.MembAgentActionApp) + " != ''"
}

// AppUse implements [factsstore.AppUseReaderI].
func (inst *Store) AppUse(ctx context.Context, filter factsstore.AppTrailFilter) (rows []factsstore.AppUseRow, err error) {
	rows = []factsstore.AppUseRow{}
	b := binds{}
	err = inst.readRows(ctx, "app use", composeAppUseSql(inst.readTable(), filter, b), b, 14, func(r row) {
		rows = append(rows, factsstore.AppUseRow{
			AppId: app.AppIdT(r.str(0)), Windows: r.u64(1), Unrecorded: r.u64(2), TestWindows: r.u64(3),
			PersonWindows: r.u64(4), PersonActive: time.Duration(r.u64(5)) * time.Millisecond, PersonCommands: r.u64(6), PersonLast: r.unix(7),
			AgentWindows: r.u64(8), AgentOpened: r.u64(9), AgentCalls: r.u64(10), AgentUndone: r.u64(11), AgentTasks: r.u64(12),
			AgentLast: r.unix(13),
		})
	})
	return
}

// composeAppUseSql lays the opened windows, the use records and the agents'
// calls under one another, folds them per window — (run, app, instance),
// since the instance key restarts in every process — and the windows per app.
// A call on no window, such as reading an app's help, has instance zero: it
// counts as a call and not as a window. A window opened under a test grant is a
// test's, though what the person did in it is still theirs.
func composeAppUseSql(table string, filter factsstore.AppTrailFilter, b binds) string {
	e := buildAppTrailExprs()
	return fmt.Sprintf(`
SELECT
  app_id,
  countIf(opened > 0 AND NOT (test OR test_opened > 0)) AS windows,
  countIf(opened > 0 AND recorded = 0 AND NOT (test OR test_opened > 0)) AS unrecorded,
  countIf(opened > 0 AND (test OR test_opened > 0)) AS test_windows,
  countIf(input_at > 0 AND NOT test) AS person_windows,
  sumIf(active_ms, NOT test) AS person_active_ms,
  sumIf(commands, NOT test) AS person_commands,
  maxIf(input_at, NOT test) AS person_last,
  countIf(instance_key != 0 AND calls + agent_opened > 0 AND NOT test) AS agent_windows,
  countIf(agent_opened > 0 AND NOT test) AS agent_opened_windows,
  sumIf(calls, NOT test) AS agent_calls,
  sumIf(undone, NOT test) AS agent_undone,
  uniqExactArrayIf(tasks, NOT test) AS agent_tasks,
  maxIf(called_at, NOT test) AS agent_last
FROM (
  SELECT
    app_id, run_id, instance_key,
    run_id IN (%[1]s) AS test,
    sum(opened) AS opened, sum(recorded) AS recorded, sum(test_grant) AS test_opened,
    sum(active_ms) AS active_ms, max(input_at) AS input_at, sum(commands) AS commands,
    sum(agent_opened) AS agent_opened, sum(calls) AS calls, sum(undone) AS undone,
    groupUniqArrayIf(task, task != '') AS tasks, max(called_at) AS called_at
  FROM (
    SELECT %[2]s AS app_id, %[3]s AS run_id, %[4]s AS instance_key,
      toUInt64(1) AS opened, toUInt64(0) AS recorded, toUInt64(0) AS active_ms, toInt64(0) AS input_at, toUInt64(0) AS commands,
      toUInt64(0) AS agent_opened, toUInt64(0) AS calls, toUInt64(0) AS undone, '' AS task, toInt64(0) AS called_at, toUInt64(0) AS test_grant
    FROM %[5]s
    WHERE %[6]s
    UNION ALL
    SELECT %[2]s AS app_id, %[3]s AS run_id, %[4]s AS instance_key,
      toUInt64(0) AS opened, toUInt64(1) AS recorded, %[8]s AS active_ms, toInt64(intDiv(%[9]s, 1000)) AS input_at, arraySum(%[10]s) AS commands,
      toUInt64(0) AS agent_opened, toUInt64(0) AS calls, toUInt64(0) AS undone, '' AS task, toInt64(0) AS called_at, toUInt64(0) AS test_grant
    FROM %[5]s
    WHERE %[11]s
    UNION ALL
    SELECT %[12]s AS app_id, %[3]s AS run_id, %[13]s AS instance_key,
      toUInt64(0) AS opened, toUInt64(0) AS recorded, toUInt64(0) AS active_ms, toInt64(0) AS input_at, toUInt64(0) AS commands,
      toUInt64(%[14]s = %[15]s AND %[13]s != 0) AS agent_opened,
      toUInt64(%[14]s != %[15]s) AS calls,
      toUInt64(%[14]s != %[15]s AND %[16]s IN (%[17]s)) AS undone,
      %[18]s AS task, toInt64(%[19]s) AS called_at, toUInt64(0) AS test_grant
    FROM %[5]s
    WHERE %[20]s
    UNION ALL
    SELECT %[12]s AS app_id, %[3]s AS run_id, %[13]s AS instance_key,
      toUInt64(0) AS opened, toUInt64(0) AS recorded, toUInt64(0) AS active_ms, toInt64(0) AS input_at, toUInt64(0) AS commands,
      toUInt64(0) AS agent_opened, toUInt64(0) AS calls, toUInt64(0) AS undone, '' AS task, toInt64(0) AS called_at, toUInt64(1) AS test_grant
    FROM %[5]s
    WHERE %[22]s AND %[14]s = %[15]s AND %[13]s != 0 AND %[7]s
  )
  WHERE app_id != '' AND run_id != ''
  GROUP BY app_id, run_id, instance_key
)
GROUP BY app_id
ORDER BY app_id ASC
LIMIT %[21]d`,
		testRunsSql(table),
		e.appId, e.runId, e.instanceKey,
		table,
		startedWhere(filter, b), factsread.Scalar("bool", vocab.MembAgentActionTest),
		u64(vocab.MembWindowUseActiveMs), u64(vocab.MembWindowUseLastInputMs), factsread.List("u64Array", vocab.MembWindowUseCommandCounts),
		appTrailWhere(vocab.MembKindWindowUse.GetId().Value(), filter.Since, b),
		sym(vocab.MembAgentActionApp), u64(vocab.MembAgentActionInstance),
		sym(vocab.MembAgentActionOperation), quoteSqlString(factsstore.OperationOpenWindow),
		sym(vocab.MembAgentActionPhase), notDoneSql(),
		str(vocab.MembTrailTask), e.tsSec,
		agentFinalWhere(filter, b),
		appTrailLimit(filter.Limit), agentEndWhere(filter, b))
}

// AppCommands implements [factsstore.AppUseReaderI].
func (inst *Store) AppCommands(ctx context.Context, filter factsstore.AppTrailFilter) (rows []factsstore.AppCommandRow, err error) {
	rows = []factsstore.AppCommandRow{}
	b := binds{}
	err = inst.readRows(ctx, "app commands", composeAppCommandsSql(inst.readTable(), filter, b), b, 9, func(r row) {
		rows = append(rows, factsstore.AppCommandRow{
			AppId: app.AppIdT(r.str(0)), Operation: r.str(1), Effect: r.str(2), PersonRuns: r.u64(3), PersonWindows: r.u64(4),
			AgentCalls: r.u64(5), AgentUndone: r.u64(6), AgentTasks: r.u64(7), AgentLast: r.unix(8),
		})
	})
	return
}

// composeAppCommandsSql puts the person's command counts, unfolded from the
// use records' two lists, beside the agents' calls of the same operation.
func composeAppCommandsSql(table string, filter factsstore.AppTrailFilter, b binds) string {
	e := buildAppTrailExprs()
	return fmt.Sprintf(`
SELECT
  app_id,
  operation,
  max(effect) AS effects,
  sum(runs) AS person_runs,
  countIf(runs > 0) AS person_windows,
  sum(calls) AS agent_calls,
  sum(undone) AS agent_undone,
  uniqExactIf(task, task != '') AS agent_tasks,
  max(called_at) AS agent_last
FROM (
  SELECT app_id, run_id, tupleElement(command, 1) AS operation, '' AS effect, tupleElement(command, 2) AS runs,
    toUInt64(0) AS calls, toUInt64(0) AS undone, '' AS task, toInt64(0) AS called_at
  FROM (
    SELECT app_id, run_id, arrayJoin(arrayMap((name, i) -> (name, arrayElement(counts, i)), names, arrayEnumerate(names))) AS command
    FROM (
      SELECT %[1]s AS app_id, %[2]s AS run_id, %[3]s AS names, %[4]s AS counts
      FROM %[5]s
      WHERE %[6]s
    )
  )
  UNION ALL
  SELECT %[7]s AS app_id, %[2]s AS run_id, %[8]s AS operation, %[9]s AS effect, toUInt64(0) AS runs,
    toUInt64(1) AS calls, toUInt64(%[10]s IN (%[11]s)) AS undone, %[12]s AS task, toInt64(%[13]s) AS called_at
  FROM %[5]s
  WHERE %[14]s AND %[8]s != %[15]s
)
WHERE app_id != '' AND run_id NOT IN (%[16]s)
GROUP BY app_id, operation
ORDER BY person_runs + agent_calls DESC, app_id ASC, operation ASC
LIMIT %[17]d`,
		e.appId, e.runId, strList(vocab.MembWindowUseCommands), factsread.List("u64Array", vocab.MembWindowUseCommandCounts),
		table,
		appTrailWhere(vocab.MembKindWindowUse.GetId().Value(), filter.Since, b),
		sym(vocab.MembAgentActionApp), sym(vocab.MembAgentActionOperation), sym(vocab.MembAgentActionEffect),
		sym(vocab.MembAgentActionPhase), notDoneSql(),
		str(vocab.MembTrailTask), e.tsSec,
		agentFinalWhere(filter, b), quoteSqlString(factsstore.OperationOpenWindow),
		testRunsSql(table),
		appTrailLimit(filter.Limit))
}

// AppLaunches implements [factsstore.AppUseReaderI].
func (inst *Store) AppLaunches(ctx context.Context, filter factsstore.AppTrailFilter) (rows []factsstore.AppLaunchRow, err error) {
	rows = []factsstore.AppLaunchRow{}
	b := binds{}
	err = inst.readRows(ctx, "app launches", composeAppLaunchesSql(inst.readTable(), filter, b), b, 6, func(r row) {
		rows = append(rows, factsstore.AppLaunchRow{
			AppId: app.AppIdT(r.str(0)), Day: r.unix(1), Opener: factsstore.OpenerE(r.str(2)), OpenerApp: app.AppIdT(r.str(3)),
			Launches: r.u64(4), LastAt: r.unix(5),
		})
	})
	return
}

// composeAppLaunchesSql counts the started rows of windows per day and
// opener. A row from before the opener was stamped takes it from the record
// of who asked: an agent's open_window call, or the launch row an app's
// request leaves. The host's own launch rows, for a restored workingset, name
// a synthetic caller, which is no app. What an agent opens under a test grant
// is a test's, whatever the run.
func composeAppLaunchesSql(table string, filter factsstore.AppTrailFilter, b binds) string {
	e := buildAppTrailExprs()
	return fmt.Sprintf(`
SELECT
  app_id,
  toInt64(intDiv(opened_at, 86400) * 86400) AS day_start,
  multiIf(test, 'test', stamped != '', stamped, by_agent > 0, 'agent', asked_by != '', 'app', '') AS opened_by,
  multiIf(opened_by != 'app', '', stamped_app != '', stamped_app, asked_by) AS opener_app,
  count() AS launches,
  toInt64(max(opened_at)) AS last_at
FROM (
  SELECT
    app_id, run_id, instance_key,
    max(test_grant) > 0 OR run_id IN (%[1]s) AS test,
    max(opened) AS opened_at, max(opener) AS stamped, max(opener_app_id) AS stamped_app,
    max(agent) AS by_agent, max(caller) AS asked_by
  FROM (
    SELECT %[2]s AS app_id, %[3]s AS run_id, %[4]s AS instance_key,
      toInt64(%[5]s) AS opened, %[6]s AS opener, %[7]s AS opener_app_id, toUInt64(0) AS agent, toUInt64(0) AS test_grant, '' AS caller
    FROM %[8]s
    WHERE %[9]s
    UNION ALL
    SELECT %[11]s AS app_id, %[3]s AS run_id, %[12]s AS instance_key,
      toInt64(0) AS opened, '' AS opener, '' AS opener_app_id, toUInt64(1) AS agent, toUInt64(%[10]s) AS test_grant, '' AS caller
    FROM %[8]s
    WHERE %[13]s AND %[14]s = %[15]s AND %[12]s != 0
    UNION ALL
    SELECT %[2]s AS app_id, %[3]s AS run_id, %[4]s AS instance_key,
      toInt64(0) AS opened, '' AS opener, '' AS opener_app_id, toUInt64(0) AS agent, toUInt64(0) AS test_grant, %[16]s AS caller
    FROM %[8]s
    WHERE %[17]s AND %[16]s != %[18]s
  )
  WHERE app_id != '' AND run_id != ''
  GROUP BY app_id, run_id, instance_key
)
WHERE opened_at > 0
GROUP BY app_id, day_start, opened_by, opener_app
ORDER BY day_start DESC, app_id ASC, opened_by ASC, opener_app ASC
LIMIT %[19]d`,
		testRunsSql(table),
		e.appId, e.runId, e.instanceKey, e.tsSec,
		sym(vocab.MembLifecycleOpener), sym(vocab.MembLifecycleOpenerApp),
		table,
		startedWhere(filter, b), factsread.Scalar("bool", vocab.MembAgentActionTest),
		sym(vocab.MembAgentActionApp), u64(vocab.MembAgentActionInstance),
		agentEndWhere(filter, b), sym(vocab.MembAgentActionOperation), quoteSqlString(factsstore.OperationOpenWindow),
		sym(vocab.MembLaunchCaller),
		appTrailWhere(vocab.MembKindLaunch.GetId().Value(), filter.Since, b), quoteSqlString(string(factsstore.WorkingsetCallerAppId)),
		appTrailLimit(filter.Limit))
}

// AppPairs implements [factsstore.AppUseReaderI].
func (inst *Store) AppPairs(ctx context.Context, filter factsstore.AppTrailFilter) (rows []factsstore.AppPairRow, err error) {
	rows = []factsstore.AppPairRow{}
	b := binds{}
	err = inst.readRows(ctx, "app pairs", composeAppPairsSql(inst.readTable(), filter, b), b, 5, func(r row) {
		rows = append(rows, factsstore.AppPairRow{
			Operator: factsstore.OpenerE(r.str(0)), AppId: app.AppIdT(r.str(1)), WithAppId: app.AppIdT(r.str(2)),
			Sessions: r.u64(3), LastAt: r.unix(4),
		})
	})
	return
}

// composeAppPairsSql collects the apps each session used and counts the
// sessions per pair. An app is used by the person when a window of it took
// their input, and by an agent when it opened a window of it or a call to one
// was carried out: a refused call, or reading an app's help, is not use.
func composeAppPairsSql(table string, filter factsstore.AppTrailFilter, b binds) string {
	e := buildAppTrailExprs()
	return fmt.Sprintf(`
SELECT
  operator,
  tupleElement(pair, 1) AS app_id,
  tupleElement(pair, 2) AS with_app_id,
  count() AS sessions,
  toInt64(max(used_at)) AS last_at
FROM (
  SELECT operator, used_at, arrayJoin(arrayFlatten(arrayMap((a, i) -> arrayMap(w -> (a, w), arraySlice(apps, i)), apps, arrayEnumerate(apps)))) AS pair
  FROM (
    SELECT operator, session, arraySort(groupUniqArray(app)) AS apps, max(used) AS used_at
    FROM (
      SELECT 'person' AS operator, %[1]s AS session, %[1]s AS run_id, %[2]s AS app, toInt64(intDiv(%[3]s, 1000)) AS used
      FROM %[4]s
      WHERE %[5]s AND %[3]s > 0
      UNION ALL
      SELECT 'agent' AS operator, if(%[6]s != '', %[6]s, %[7]s) AS session, %[1]s AS run_id, %[8]s AS app, toInt64(%[9]s) AS used
      FROM %[4]s
      WHERE %[10]s AND %[11]s NOT IN (%[12]s) AND %[13]s != 0
    )
    WHERE session != '' AND app != '' AND run_id NOT IN (%[14]s)
    GROUP BY operator, session
  )
)
GROUP BY operator, pair
ORDER BY app_id != with_app_id ASC, sessions DESC, operator ASC, app_id ASC, with_app_id ASC
LIMIT %[15]d`,
		e.runId, e.appId, u64(vocab.MembWindowUseLastInputMs),
		table,
		appTrailWhere(vocab.MembKindWindowUse.GetId().Value(), filter.Since, b),
		str(vocab.MembTrailConversation), str(vocab.MembTrailTask), sym(vocab.MembAgentActionApp), e.tsSec,
		agentFinalWhere(filter, b), sym(vocab.MembAgentActionPhase), notDoneSql(), u64(vocab.MembAgentActionInstance),
		testRunsSql(table),
		appTrailLimit(filter.Limit))
}
