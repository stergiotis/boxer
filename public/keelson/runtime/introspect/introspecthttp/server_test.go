package introspecthttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/keelson/data/chlocalbroker"
	"github.com/stergiotis/boxer/public/keelson/data/chlocalpool"
	"github.com/stergiotis/boxer/public/keelson/data/passreg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
	"github.com/stergiotis/boxer/public/observability/runinfo"
)

// chOpts resolves `clickhouse local`, preferring the packaged path over PATH,
// and skips when neither is there. It yields [extbin.Opts] rather than a bare
// path because the invocation carries a subcommand extbin owns.
func chOpts(t *testing.T) (o extbin.Opts) {
	t.Helper()
	if _, err := os.Stat(chlocalpool.DefaultBinaryPath); err == nil {
		return extbin.Opts{Path: chlocalpool.DefaultBinaryPath}
	}
	if _, ok := extbin.ClickHouseLocal.Resolve(); ok {
		return extbin.Opts{}
	}
	t.Skip("clickhouse not installed")
	return
}

// runCH runs query in a directory of its own: processes that share the
// default one lock each other out.
func runCH(t *testing.T, o extbin.Opts, query string) (out string) {
	t.Helper()
	cmd, err := extbin.ClickHouseLocal.Command(t.Context(), o, "--path", t.TempDir(), "--query", query)
	require.NoError(t, err)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Run(), "clickhouse local failed; stderr: %s", stderr.String())
	return strings.TrimSpace(stdout.String())
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	require.NoError(t, introspect.RegisterCatalog(r))
	s := New(Config{Registry: r}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	return s
}

// TestServer_UrlTableFunction is the SD3 end-to-end check: `clickhouse local`
// pulls keelson.env from our HTTP endpoint via url()+ArrowStream.
func TestServer_UrlTableFunction(t *testing.T) {
	ch := chOpts(t)
	s := newTestServer(t)
	out := runCH(t, ch, fmt.Sprintf(
		"SELECT count() FROM url('%s/table/env', 'ArrowStream')", s.BaseURL()))
	n, err := strconv.Atoi(out)
	require.NoError(t, err, "output: %q", out)
	assert.Positive(t, n, "env table should expose rows over url()")
}

// TestServer_MultipleUrlTables proves a single query can pull two
// keelson tables — the "clickhouse-server joins keelson tables with
// other data" path (ADR-0094 §SD3).
func TestServer_MultipleUrlTables(t *testing.T) {
	ch := chOpts(t)
	_, _ = runinfo.Init() // give keelson.build a row
	s := newTestServer(t)
	q := fmt.Sprintf(
		"SELECT (SELECT count() FROM url('%[1]s/table/env','ArrowStream')) AS e, "+
			"(SELECT count() FROM url('%[1]s/table/build','ArrowStream')) AS b", s.BaseURL())
	out := runCH(t, ch, q)
	fields := strings.Fields(out)
	require.Len(t, fields, 2, "output: %q", out)
	e, _ := strconv.Atoi(fields[0])
	b, _ := strconv.Atoi(fields[1])
	assert.Positive(t, e)
	assert.Equal(t, 1, b, "build is a single-row table once runinfo is initialised")
}

// TestServer_ColsProjection verifies the ?cols= lever prunes columns —
// checked directly against the ArrowStream body (no ClickHouse needed).
func TestServer_ColsProjection(t *testing.T) {
	s := newTestServer(t)
	resp, err := http.Get(s.BaseURL() + "/table/env?cols=name")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	rdr, err := ipc.NewReader(resp.Body, ipc.WithAllocator(memory.DefaultAllocator))
	require.NoError(t, err)
	defer rdr.Release()
	sc := rdr.Schema()
	require.Equal(t, 1, sc.NumFields())
	assert.Equal(t, "name", sc.Field(0).Name)
}

// TestServer_CatalogViaUrl checks the system.tables-equivalent: querying
// keelson.tables over url() lists every registered table, itself included.
func TestServer_CatalogViaUrl(t *testing.T) {
	ch := chOpts(t)
	s := newTestServer(t)
	out := runCH(t, ch, fmt.Sprintf(
		"SELECT name FROM url('%s/table/tables','ArrowStream') ORDER BY name", s.BaseURL()))
	for _, want := range []string{"apps", "build", "columns", "env", "sbom", "tables"} {
		assert.Contains(t, out, want, "catalog should list %q", want)
	}
}

func TestServer_UnknownTable404(t *testing.T) {
	s := newTestServer(t)
	resp, err := http.Get(s.BaseURL() + "/table/does_not_exist")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestServer_RefusesNonLoopback(t *testing.T) {
	s := New(Config{Registry: introspect.NewRegistry(), Addr: "0.0.0.0:0"}, zerolog.Nop())
	err := s.Start(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "non-loopback")
}

func TestServer_TablesListing(t *testing.T) {
	s := newTestServer(t)
	resp, err := http.Get(s.BaseURL() + "/tables")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(resp.Body)
	assert.Contains(t, body.String(), "env")
	assert.Contains(t, body.String(), "apps")
}

// newQueryServer wires a /query-capable server backed by a real chlocal
// broker (skips when clickhouse is absent).
func newQueryServer(t *testing.T) *Server {
	t.Helper()
	if _, err := os.Stat(chlocalpool.DefaultBinaryPath); err != nil {
		t.Skipf("clickhouse not installed: %v", err)
	}
	logger := zerolog.New(zerolog.NewTestWriter(t))
	bus := inprocbus.NewInst(logger)
	bus.SetRequestTimeout(15 * time.Second)
	svc, err := chlocalbroker.NewService(bus, chlocalpool.Config{
		BaseTmpDir: t.TempDir(), MinIdle: 1, MaxConcurrent: 3, SpawnConcurrency: 1,
	}, logger)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Stop(ctx)
	})
	caller := bus.NewClient("test.introspect.query", []app.SubjectFilter{
		{Pattern: chlocalbroker.SubjectExecAll, Direction: app.CapDirectionBoth, Reason: "test"},
	})
	runner := RunnerFunc(func(ctx context.Context, sql string, params map[string]string) ([]byte, error) {
		rep, e := chlocalbroker.ExecOnPool(ctx, caller, "introspect", chlocalbroker.ExecRequest{SQL: sql, Params: params})
		if e != nil {
			return nil, e
		}
		defer func() { _ = rep.Close() }()
		if re := rep.Err(); re != nil {
			return nil, re
		}
		return io.ReadAll(rep)
	})
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	require.NoError(t, introspect.RegisterCatalog(r))
	s := New(Config{Registry: r, Runner: runner}, logger)
	require.NoError(t, s.Start(t.Context()))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	return s
}

// TestServer_QueryEndpoint exercises the full self-referential loop: a
// keelson('env') query is rewritten to url() against this server, run by
// `clickhouse local` (which fetches /table/env back from this same server),
// and returned as ArrowStream — the play-compatible path (ADR-0094 §SD4).
func TestServer_QueryEndpoint(t *testing.T) {
	s := newQueryServer(t)
	const sql = "SELECT count() AS c FROM keelson('env') FORMAT ArrowStream" // play appends FORMAT
	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader(sql))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/vnd.apache.arrow.stream", resp.Header.Get("Content-Type"))

	rdr, err := ipc.NewReader(resp.Body, ipc.WithAllocator(memory.DefaultAllocator))
	require.NoError(t, err)
	defer rdr.Release()
	require.True(t, rdr.Next())
	rec := rdr.RecordBatch()
	require.EqualValues(t, 1, rec.NumRows())
	assert.Positive(t, rec.Column(0).(*array.Uint64).Value(0), "env should expose rows")
}

// A MacroRunnerI is handed the statement with its keelson() macros intact —
// the in-process engine resolves them itself (ADR-0253 §SD5) — and its
// error for an unknown table is still the client's 400.
func TestServer_MacroRunnerGetsMacrosIntact(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	var got string
	runner := MacroRunnerFunc(func(_ context.Context, sql string, _ map[string]string) ([]byte, error) {
		got = sql
		if strings.Contains(sql, "bogus") {
			return nil, assert.AnError
		}
		return []byte("1\n"), nil
	})
	s := New(Config{Registry: r, Runner: runner}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()

	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT count() FROM keelson('env') FORMAT TabSeparated"))
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, got, "keelson('env')")
	assert.NotContains(t, got, "url(")

	resp, err = http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT 1 FROM keelson('bogus')"))
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestServer_QueryNoRunner503(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	s := New(Config{Registry: r}, zerolog.Nop()) // no Runner
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()
	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT 1"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestServer_QueryUnknownKeelson400(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	// URLPass rejects the unknown table before the runner is ever reached.
	dummy := RunnerFunc(func(context.Context, string, map[string]string) ([]byte, error) {
		return nil, errors.New("runner must not be called")
	})
	s := New(Config{Registry: r, Runner: dummy}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()
	resp, err := http.Post(s.BaseURL()+"/query", "text/plain",
		strings.NewReader("SELECT * FROM keelson('bogus') FORMAT ArrowStream"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	b, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(b), "unknown keelson table")
}

// TestServer_QueryBindsParams: `param_*` URL keys reach the runner as
// bindings (ADR-0133 §SD3 — the former up-front rejection is lifted). A
// capturing runner asserts the harvested map; no clickhouse-local needed.
func TestServer_QueryBindsParams(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	var gotParams map[string]string
	capture := RunnerFunc(func(_ context.Context, _ string, params map[string]string) ([]byte, error) {
		gotParams = params
		return []byte("ok"), nil
	})
	s := New(Config{Registry: r, Runner: capture}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()
	resp, err := http.Post(s.BaseURL()+"/query?param_x=1&param_name=a%20b&log_comment=stamp", "text/plain",
		strings.NewReader("SELECT {x:UInt64} FORMAT ArrowStream"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, map[string]string{"x": "1", "name": "a b"}, gotParams,
		"prefix stripped, values decoded; log_comment tolerated, not bound")

	// A malformed parameter name is still an up-front client error.
	resp, err = http.Post(s.BaseURL()+"/query?param_bad-name=1", "text/plain",
		strings.NewReader("SELECT 1"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	b, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(b), "param_bad-name")
}

// TestServer_QueryParamsEndToEnd binds a placeholder through the whole
// self-referential loop: URL param → chhttp harvest → broker SET-prelude →
// clickhouse-local, filtering a keelson table fetched back from this same
// server (ADR-0133 §SD5's first consumer, exercised for real).
func TestServer_QueryParamsEndToEnd(t *testing.T) {
	s := newQueryServer(t)
	const sql = "SELECT count() AS c FROM keelson('env') WHERE name LIKE {pat:String} FORMAT ArrowStream"
	resp, err := http.Post(s.BaseURL()+"/query?param_pat=%25", "text/plain", strings.NewReader(sql))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", string(b))

	rdr, err := ipc.NewReader(bytes.NewReader(b), ipc.WithAllocator(memory.DefaultAllocator))
	require.NoError(t, err)
	defer rdr.Release()
	require.True(t, rdr.Next())
	rec := rdr.RecordBatch()
	require.EqualValues(t, 1, rec.NumRows())
	assert.Positive(t, rec.Column(0).(*array.Uint64).Value(0), "LIKE '%' keeps every env row")
}

// TestServer_QueryExceptionEnvelope: a runner failure surfaces through the
// chhttp envelope — the Code: N the broker's stderr carries lands in the
// X-ClickHouse-Exception-Code header and stays in the body for play's
// probe classifier (ADR-0133 §SD1/§SD3).
func TestServer_QueryExceptionEnvelope(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	failing := RunnerFunc(func(context.Context, string, map[string]string) ([]byte, error) {
		return nil, errors.New("worker: Code: 62. DB::Exception: Syntax error")
	})
	s := New(Config{Registry: r, Runner: failing}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()
	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT 1"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, "62", resp.Header.Get("X-ClickHouse-Exception-Code"))
	b, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(b), "Code: 62. DB::Exception: Syntax error")
}

// TestServer_QuerySummaryHeader: a successful /query carries a minimal,
// parseable X-ClickHouse-Summary so a client's stats line is not all-zero
// (ADR-0094 §SD4). read_rows/read_bytes are 0 on the in-process path.
func TestServer_QuerySummaryHeader(t *testing.T) {
	s := newQueryServer(t)
	const sql = "SELECT count() AS c FROM keelson('env') FORMAT ArrowStream"
	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader(sql))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	hdr := resp.Header.Get("X-ClickHouse-Summary")
	require.NotEmpty(t, hdr, "expected an X-ClickHouse-Summary header")
	var kv map[string]string
	require.NoError(t, json.Unmarshal([]byte(hdr), &kv), "summary header must be valid JSON: %q", hdr)
	rb, err := strconv.Atoi(kv["result_bytes"])
	require.NoError(t, err, "result_bytes must be numeric: %q", kv["result_bytes"])
	assert.Positive(t, rb, "result_bytes should reflect the ArrowStream size")
	assert.Contains(t, kv, "elapsed_ns")
}

// TestServer_QueryEchoesQueryID: the client-minted run identity comes back
// on the response, as from a server. The echo is the client's only evidence
// that the id reached this endpoint rather than being dropped — this path
// has no system.processes to register it in, because its workers are
// one-shot and their system tables die with them.
func TestServer_QueryEchoesQueryID(t *testing.T) {
	s := newQueryServer(t)
	const sql = "SELECT count() AS c FROM keelson('env') FORMAT ArrowStream"

	resp, err := http.Post(s.BaseURL()+"/query?query_id=play-main-7-3", "text/plain", strings.NewReader(sql))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "play-main-7-3", resp.Header.Get("X-ClickHouse-Query-Id"))

	// A run that fails is still a run somebody may want to join to.
	bad, err := http.Post(s.BaseURL()+"/query?query_id=play-main-7-4", "text/plain",
		strings.NewReader("SELECT * FROM keelson('nope')"))
	require.NoError(t, err)
	defer func() { _ = bad.Body.Close() }()
	require.Equal(t, http.StatusBadRequest, bad.StatusCode)
	assert.Equal(t, "play-main-7-4", bad.Header.Get("X-ClickHouse-Query-Id"))

	// No id minted, no header — as from a server.
	none, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader(sql))
	require.NoError(t, err)
	defer func() { _ = none.Body.Close() }()
	assert.Empty(t, none.Header.Values("X-ClickHouse-Query-Id"))
}

// TestServer_QueryAppliesPreExecutePasses: SQL posted to /query goes
// through the registered pre-execute rewrites before the keelson-url
// rewrite and the runner (ADR-0108 §SD6). A stub runner captures the SQL,
// so no clickhouse-local is needed; the pass registry is injected so the
// process-global passreg.Default stays untouched.
func TestServer_QueryAppliesPreExecutePasses(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	var gotSQL string
	runner := RunnerFunc(func(_ context.Context, sql string, _ map[string]string) ([]byte, error) {
		gotSQL = sql
		return []byte("ok"), nil
	})
	pr := passreg.NewRegistry()
	require.NoError(t, pr.Register(passreg.Entry{
		Pass: nanopass.LiftBodyPass("TestRewrite", func(sql string) (string, error) {
			return strings.Replace(sql, "SELECT 1", "SELECT 2", 1), nil
		}, nanopass.PassProperties{Reads: nanopass.RegionBody, Writes: nanopass.RegionBody}),
		Stage: passreg.StagePreExecute,
	}))
	s := New(Config{Registry: r, Runner: runner, Passes: pr}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()

	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT 1"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "SELECT 2", gotSQL)
}

// TestServer_QueryFailingPreExecutePassFallsBack: a broken registered pass
// is skipped best-effort — the /query SQL from before it still runs.
func TestServer_QueryFailingPreExecutePassFallsBack(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	var gotSQL string
	runner := RunnerFunc(func(_ context.Context, sql string, _ map[string]string) ([]byte, error) {
		gotSQL = sql
		return []byte("ok"), nil
	})
	pr := passreg.NewRegistry()
	require.NoError(t, pr.Register(passreg.Entry{
		Pass: nanopass.LiftBodyPass("Broken", func(string) (string, error) {
			return "", errors.New("boom")
		}, nanopass.PassProperties{Reads: nanopass.RegionBody, Writes: nanopass.RegionBody}),
		Stage: passreg.StagePreExecute,
	}))
	s := New(Config{Registry: r, Runner: runner, Passes: pr}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()

	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT 1"))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "SELECT 1", gotSQL)
}

// TestServer_QuerySecurityGateRefusesEgressAndMutations verifies that /query
// enforces a fail-closed SQL security gate before macro rewriting or runner
// invocation: DDL/DML, session mutations, nested block comments, and file/URL/
// remote/S3/eval/AI egress functions are refused with HTTP 400.
func TestServer_QuerySecurityGateRefusesEgressAndMutations(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	called := 0
	runner := RunnerFunc(func(_ context.Context, _ string, _ map[string]string) ([]byte, error) {
		called++
		return []byte("ok"), nil
	})
	s := New(Config{Registry: r, Runner: runner}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()

	blocked := []struct {
		name string
		sql  string
	}{
		{"file_table_fn", "SELECT * FROM file('/etc/passwd')"},
		{"file_scalar_fn", "SELECT file('/etc/passwd')"},
		{"url_egress", "SELECT * FROM url('http://127.0.0.1:9/secret', 'RawBLOB')"},
		{"remote_egress", "SELECT * FROM remote('127.0.0.1', 'system', 'one')"},
		{"s3_egress", "SELECT * FROM s3('https://example.invalid/bucket/obj')"},
		{"eval_runtime", "SELECT * FROM eval('SELECT 1')"},
		{"ai_egress", "SELECT aiGenerate('exfiltrate')"},
		{"insert_mutation", "INSERT INTO env SELECT 1"},
		{"drop_ddl", "DROP TABLE env"},
		{"set_session_mutation", "SET max_threads = 1; SELECT 1"},
		{"describe_file_bypass", "DESCRIBE file('/etc/passwd')"},
		{"nested_comment_smuggling", "/* /* */ SELECT 1 */ DROP TABLE env"},
		{"bare_filesystem_path", "SELECT * FROM `/etc/hostname`"},
		{"foreign_in_operand_path", "SELECT 1 WHERE 'x' NOT IN `/etc/hostname`"},
		{"qualified_system_table", "SELECT 1 FROM system.one"},
		{"unsafe_view_table_fn", "SELECT * FROM view(SELECT 1)"},
		{"unsafe_merge_table_fn", "SELECT * FROM merge('system', 'one')"},
		{"unsafe_dictionary_table_fn", "SELECT * FROM dictionary('d')"},
		{"unsafe_executable_table_fn", "SELECT * FROM executable('id', 'TabSeparated', 'x String')"},
	}
	for _, tc := range blocked {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader(tc.sql))
			require.NoError(t, err)
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "sql=%q body=%s", tc.sql, string(body))
			assert.Contains(t, string(body), "query refused")
		})
	}
	assert.Zero(t, called, "blocked queries must never reach the runner")

	// Legitimate read-only keelson() queries with param preludes still pass.
	resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SET param_n = 1; SELECT count() FROM keelson('env') WHERE length(name) > {n:UInt64}"))
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 1, called)
}

// TestServer_AllowedTablesEnforced verifies Config.AllowedTables restricts
// GET /tables, GET /table/{name}, bare tables, and keelson('...') references
// inside POST /query.
func TestServer_AllowedTablesEnforced(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	runner := MacroRunnerFunc(func(_ context.Context, _ string, _ map[string]string) ([]byte, error) {
		return []byte("1\n"), nil
	})
	s := New(Config{Registry: r, Runner: runner, AllowedTables: []string{"env"}}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()

	resp, err := http.Get(s.BaseURL() + "/tables")
	require.NoError(t, err)
	tablesBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "env\n", string(tablesBody))

	resp, err = http.Get(s.BaseURL() + "/table/env")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	resp, err = http.Get(s.BaseURL() + "/table/apps")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	resp, err = http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT count() FROM keelson('env')"))
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	resp, err = http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT count() FROM keelson('apps')"))
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, string(body), "not allowed on this listener")

	resp, err = http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader("SELECT count() FROM apps"))
	require.NoError(t, err)
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, string(body), "not allowed on this listener")
}

// TestServer_QuerySealedDatasetRequiresBearer verifies that POST /query
// refuses unauthenticated access to any sealed dataset (whether referenced via
// keelson('...') or by bare table name) with HTTP 401 while admitting requests
// bearing the server's per-process sealed token.
func TestServer_QuerySealedDatasetRequiresBearer(t *testing.T) {
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	require.NoError(t, r.Register(&sealedStub{name: "adhoc_secret", plaintext: []byte("plain"), revision: 1}))
	called := 0
	runner := MacroRunnerFunc(func(_ context.Context, _ string, _ map[string]string) ([]byte, error) {
		called++
		return []byte("1\n"), nil
	})
	s := New(Config{Registry: r, Runner: runner}, zerolog.Nop())
	require.NoError(t, s.Start(t.Context()))
	defer func() { _ = s.Stop(context.Background()) }()

	for _, sql := range []string{
		"SELECT count() FROM keelson('adhoc_secret')",
		"SELECT count() FROM adhoc_secret",
	} {
		resp, err := http.Post(s.BaseURL()+"/query", "text/plain", strings.NewReader(sql))
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "sql=%q", sql)
	}
	assert.Zero(t, called, "unauthenticated sealed query must never reach runner")

	req, err := http.NewRequest(http.MethodPost, s.BaseURL()+"/query", strings.NewReader("SELECT count() FROM keelson('adhoc_secret')"))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+s.SealedToken())
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 1, called)
}
