package ladingverify

import (
	"context"
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// Store runs every check over the snapshots of a store in scope.
//
// A finding is in the report and not in err: an error says the verification
// itself did not get through, and the report is then not one to read. A scope
// that names no complete snapshot is an error too, because a report over
// nothing would read as a clean one.
//
// The checks are statements of their own, one after the other, so a walk or an
// expiry between two of them can make a report over the newest snapshot speak
// of two. Pin the snapshot where that matters.
//
// The macros the checks are written in call the functions of leeway's SQL read
// surface, which the server must have.
func Store(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, scope ladingsql.Scope, opts Options) (rep Report, err error) {
	if exec == nil {
		err = eh.Errorf("no executor")
		return
	}
	if !scope.AllMounts && !scope.Mount.IsValid() {
		err = eh.Errorf("the scope names no mount")
		return
	}
	q := querier{exec: exec, cfg: ladingsql.Config{Layout: layout, Visibility: ladingsql.VisibleAll{}}}

	extent, err := rowsOf[extentRow](ctx, q, extentSQL(scope))
	if err != nil {
		err = eh.Errorf("count the snapshot's rows: %w", err)
		return
	}
	for _, e := range extent {
		rep.Snapshots, rep.Entries, rep.Blocks = e.Snapshots, e.Entries, e.Blocks
		rep.StoredBytes, rep.Unreadable, rep.Referenced = e.StoredBytes, e.Unreadable, e.Referenced
	}

	mount, snap := scope.Args()
	for _, c := range AllChecks {
		sql := indexSQL(layout, scope)
		if c != CheckIndex {
			sql = checkSQL(c, mount, snap)
		}
		var found []findingRow
		found, err = rowsOf[findingRow](ctx, q, fmt.Sprintf(
			"SELECT mount, snap, path, detail, count() OVER () AS total FROM (\n%s\n) ORDER BY mount, snap, path, detail LIMIT %d",
			sql, opts.maxFindings()))
		if err != nil {
			err = eb.Build().Stringer("check", c).Errorf("run the check: %w", err)
			return
		}
		n := Count{Check: c}
		for _, f := range found {
			n.Findings = f.Total
			rep.Findings = append(rep.Findings, Finding{Check: c, Mount: identifier.TaggedId(f.Mount), Snap: f.Snap.UTC(), Path: f.Path, Detail: f.Detail})
		}
		rep.Counts = append(rep.Counts, n)
	}

	walks, err := rowsOf[walkRow](ctx, q, unfinishedSQL(layout, scope))
	if err != nil {
		err = eh.Errorf("list the walks without a root row: %w", err)
		return
	}
	for _, w := range walks {
		rep.Unfinished = append(rep.Unfinished, Walk{Mount: identifier.TaggedId(w.Mount), Snap: w.Snap.UTC(), Rows: w.Rows})
	}
	// Asked last: a store whose only snapshot is missing from the index has
	// none in scope and a finding that says so.
	if rep.Snapshots == 0 && rep.IsClean() {
		err = eb.Build().Uint64("mount", scope.Mount.Value()).Bool("allMounts", scope.AllMounts).Time("snap", scope.Snap).
			Errorf("no complete snapshot is in scope")
	}
	return
}

// querier runs this package's statements.
type querier struct {
	exec recordstore.ExecutorI
	cfg  ladingsql.Config
}

// rowsOf expands sql, runs it and decodes every row of the answer.
func rowsOf[T any](ctx context.Context, q querier, sql string) (rows []T, err error) {
	sql, err = ladingsql.Expand(q.cfg, sql+settings)
	if err != nil {
		return
	}
	for rec, qerr := range q.exec.QueryArrow(ctx, sql) {
		if qerr != nil {
			return nil, qerr
		}
		var batch []T
		batch, err = chrows.DecodeRows[T](rec)
		rec.Release()
		if err != nil {
			return nil, err
		}
		rows = append(rows, batch...)
	}
	return
}

// The rows of the three shapes of statement there are.
type (
	extentRow struct {
		Snapshots   uint64 `ch:"snapshots"`
		Entries     uint64 `ch:"entries"`
		Blocks      uint64 `ch:"blocks"`
		StoredBytes uint64 `ch:"stored_bytes"`
		Unreadable  uint64 `ch:"unreadable"`
		Referenced  uint64 `ch:"referenced"`
	}
	findingRow struct {
		Mount  uint64    `ch:"mount"`
		Snap   time.Time `ch:"snap"`
		Path   string    `ch:"path"`
		Detail string    `ch:"detail"`
		Total  uint64    `ch:"total"`
	}
	walkRow struct {
		Mount uint64    `ch:"mount"`
		Snap  time.Time `ch:"snap"`
		Rows  uint64    `ch:"rows"`
	}
)
