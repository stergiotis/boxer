//go:build integration

package play

import (
	"context"
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
)

// liveClickHouseURL returns the URL of a running ClickHouse HTTP endpoint or
// skips the test when none is configured. Set CLICKHOUSE_ENDPOINT (e.g.
// http://localhost:8123/) to opt in.
func liveClickHouseURL(t *testing.T) string {
	t.Helper()
	raw, set := clickhouseenv.Endpoint.Lookup()
	if !set {
		t.Skip("CLICKHOUSE_ENDPOINT unset; skipping live integration test")
	}
	return raw
}

// ClickHouse's URL-param convention is `?param_<name>=<value>` ↔ placeholder
// `{<name>:Type}` — the `param_` prefix on the URL key is the marker, not part
// of the placeholder name. So `SET param_a = 42` resolves into placeholder
// `{a:UInt64}`, not `{param_a:UInt64}`.
func TestLiveExecuteArrowStreamMultiStatementParams(t *testing.T) {
	c := NewClient(ClientConfig{URL: liveClickHouseURL(t)}, nil)
	const sql = `SET param_a = 42; SET param_b = 'hello world'; SELECT {a : UInt64} AS a, {b : String} AS b`
	rdr, body, _, err := c.ExecuteArrowStream(
		context.Background(),
		sql,
		memory.NewGoAllocator(),
		nil,
		nil,
		c.Dispatch(sql, ""),
	)
	if err != nil {
		t.Fatalf("ExecuteArrowStream: %v", err)
	}
	defer body.Close()
	defer rdr.Release()

	if !rdr.Next() {
		t.Fatalf("no record batch: %v", rdr.Err())
	}
	rec := rdr.RecordBatch()
	if rec.NumCols() != 2 {
		t.Fatalf("NumCols = %d, want 2", rec.NumCols())
	}
	if rec.NumRows() != 1 {
		t.Fatalf("NumRows = %d, want 1", rec.NumRows())
	}
	if got, want := formatCell(rec, 0, 0), "42"; got != want {
		t.Errorf("col a = %q, want %q", got, want)
	}
	if got, want := formatCell(rec, 1, 0), "hello world"; got != want {
		t.Errorf("col b = %q, want %q", got, want)
	}
}

func TestLiveExecuteArrowStreamLargeStringParam(t *testing.T) {
	url := liveClickHouseURL(t)
	c := NewClient(ClientConfig{URL: url}, nil)

	const size = 8000
	blob := make([]byte, size)
	for i := range blob {
		blob[i] = 'x'
	}
	sql := "SET param_blob = '" + string(blob) + "'; SELECT length({blob : String}) AS n"

	rdr, body, _, err := c.ExecuteArrowStream(context.Background(), sql, memory.NewGoAllocator(), nil, nil, c.Dispatch(sql, ""))
	if err != nil {
		t.Fatalf("ExecuteArrowStream: %v", err)
	}
	defer body.Close()
	defer rdr.Release()

	if !rdr.Next() {
		t.Fatalf("no record batch: %v", rdr.Err())
	}
	rec := rdr.RecordBatch()
	if got, want := formatCell(rec, 0, 0), "8000"; got != want {
		t.Errorf("length = %q, want %q", got, want)
	}
}

// A backslash or a newline in a String binding reaches the server as the
// bytes the author meant, not as a TSV escape the server decodes.
func TestLiveExecuteArrowStreamStringParamEscapes(t *testing.T) {
	c := NewClient(ClientConfig{URL: liveClickHouseURL(t)}, nil)
	const sql = `SET param_nl = 'a\nb'; SELECT length({p : String}) AS p, length({nl : String}) AS nl, length({a : Array(String)}[1]) AS a`
	signals := map[string]string{"param_p": `C:\new`, "param_a": `['x\\y']`}
	rdr, body, _, err := c.ExecuteArrowStream(context.Background(), sql, memory.NewGoAllocator(), nil, signals, c.Dispatch(sql, ""))
	if err != nil {
		t.Fatalf("ExecuteArrowStream: %v", err)
	}
	defer body.Close()
	defer rdr.Release()
	if !rdr.Next() {
		t.Fatalf("no record batch: %v", rdr.Err())
	}
	rec := rdr.RecordBatch()
	for i, want := range []string{"6", "3", "3"} {
		if got := formatCell(rec, i, 0); got != want {
			t.Errorf("col %d = %q, want %q", i, got, want)
		}
	}
}

// A statement outside the grammar keeps its own FORMAT clause — the rewrite
// cannot replace what it cannot parse — and the requested format still
// arrives, because the engine names it in X-ClickHouse-Format (26.8+).
func TestLiveExecuteArrowStreamOverridesAnUnparsedFormatClause(t *testing.T) {
	c := NewClient(ClientConfig{URL: liveClickHouseURL(t)}, nil)
	const sql = `FROM numbers(3) |> WHERE number > 0 FORMAT TabSeparated`
	rdr, rs, _, err := c.ExecuteArrowStream(context.Background(), sql, memory.NewGoAllocator(), nil, nil, c.Dispatch(sql, ""))
	if err != nil {
		t.Fatalf("ExecuteArrowStream: %v", err)
	}
	defer rs.Close()
	batches, _, err := drainRun(rdr, rs)
	if err != nil {
		if strings.Contains(err.Error(), "not the requested ArrowStream") {
			t.Skip("this server predates X-ClickHouse-Format overriding FORMAT (26.8)")
		}
		t.Fatalf("drain: %v", err)
	}
	var rows int64
	for _, b := range batches {
		rows += b.NumRows()
	}
	if rows != 2 {
		t.Fatalf("rows = %d, want 2", rows)
	}
}

// The Execution profile's wire path: the plain statement through the client's
// rewrite, wrapped in EXPLAIN ANALYZE by the transport, decoded as Arrow, and
// read by the profile parser (26.7+).
func TestLiveExplainAnalyzeProfile(t *testing.T) {
	c := NewClient(ClientConfig{URL: liveClickHouseURL(t)}, nil)
	opts := newExecOptions("diagnostics-analyze")
	opts.WrapStatement = explainAnalyzeWrap
	rec, _, _, err := clientExecutor{client: c, opts: opts}.execute(context.Background(),
		compiledNode{SQL: "SELECT number % 10 AS k, count() FROM numbers(100000) GROUP BY k -- trailing comment"}, memory.NewGoAllocator())
	if err != nil {
		if strings.Contains(err.Error(), "Syntax error") {
			t.Skip("this server predates EXPLAIN ANALYZE (26.7)")
		}
		t.Fatalf("execute: %v", err)
	}
	defer rec.Release()
	var lines []string
	for row := range rec.NumRows() {
		lines = append(lines, strings.Split(formatCell(rec, 0, row), "\n")...)
	}
	p := parseAnalyze(lines)
	if len(p.Summary) == 0 || len(p.Timed) == 0 {
		t.Fatalf("profile not read: summary=%q timed=%d", p.Summary, len(p.Timed))
	}
	if hot := p.hottest(1); hot[0].Step == "" {
		t.Fatalf("the costliest line names no step: %+v", hot[0])
	}
}
