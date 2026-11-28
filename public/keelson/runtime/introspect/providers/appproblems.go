// appproblems — every app instance's problem board as a table (ADR-0413
// §SD4). An agent asks what is wrong across the desktop in one query and a
// scene asserts on a record by its code; instance_key joins
// keelson('windows') and keelson('frame_times').

package providers

import (
	"context"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// TableAppProblems is the table's name, keelson('app_problems').
const TableAppProblems = "app_problems"

// RegisterAppProblems registers the problem table reading reg into r. A
// host without a registry passes nil and gets an empty table rather than an
// absent one, the keelson('workingsets') precedent.
func RegisterAppProblems(r *introspect.Registry, reg *problems.Registry) error {
	return r.Register(appProblemsProvider{reg: reg})
}

// appProblemsProvider is live: the boards are read per query.
type appProblemsProvider struct {
	reg *problems.Registry
}

func (appProblemsProvider) Name() string                         { return TableAppProblems }
func (appProblemsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (appProblemsProvider) Schema() *arrow.Schema                { return appProblemsTable(nil).Schema() }

func (p appProblemsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	rows := p.reg.Rows()
	return appProblemsTable(rows).Build(proj, len(rows)), nil
}

func appProblemsTable(rows []problems.Row) *introspect.Table {
	return introspect.NewTable().
		String("app_id", func(i int) string { return string(rows[i].AppId) }).
		Uint64("instance_key", func(i int) uint64 { return rows[i].Instance }).
		// The board's id for the record, unique per instance.
		Uint64("id", func(i int) uint64 { return rows[i].Id }).
		// source is the producer within the app; code is stable within the
		// app and what a reader branches on.
		String("source", func(i int) string { return rows[i].Source }).
		String("code", func(i int) string { return rows[i].Code }).
		// "error", "warning" or "info".
		String("severity", func(i int) string { return rows[i].Severity.String() }).
		// "condition" (goes when its source stops publishing it) or "event"
		// (stays until dismissed).
		String("life", func(i int) string { return rows[i].Life.String() }).
		String("message", func(i int) string { return rows[i].Message }).
		// The verbatim cause's one line; empty when none.
		String("cause", func(i int) string { return rows[i].CauseText }).
		// The pane, field or resource the record is about; empty for the
		// window.
		String("anchor", func(i int) string { return rows[i].Anchor }).
		// The structured facts as key=value, in order.
		StringList("values", func(i int) []string {
			vs := rows[i].Values
			out := make([]string, 0, len(vs))
			for _, v := range vs {
				out = append(out, v.Key+"="+v.Value)
			}
			return out
		}).
		// The affected things a partial success or a check listed.
		StringList("items", func(i int) []string { return rows[i].Items }).
		// The remedy: a command of the app's catalog, or empty.
		String("action_op", func(i int) string { return rows[i].Action.Op }).
		String("action_label", func(i int) string { return rows[i].Action.Label }).
		Int64("first_ms", func(i int) int64 { return rows[i].First.UnixMilli() }).
		Int64("last_ms", func(i int) int64 { return rows[i].Last.UnixMilli() }).
		Uint64("count", func(i int) uint64 { return uint64(rows[i].Count) })
}
