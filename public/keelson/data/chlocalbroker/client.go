package chlocalbroker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ExecRequest is the caller-facing request shape for ExecOnPool. The
// pool name is supplied as a separate argument so the same request
// can be retried against a different pool.
type ExecRequest struct {
	// SQL is the statement to execute. The broker appends "FORMAT X;"
	// where X = Format, then closes the worker's stdin.
	SQL string
	// Format is the ClickHouse FORMAT clause (e.g. "TabSeparated",
	// "JSONEachRow", "ArrowStream"). Empty means default.
	Format string
	// Streaming reserved for a later milestone; setting it true in
	// M2 returns a structured error from the broker.
	Streaming bool
	// Cacheable opts into the per-pool LRU result cache (ADR-0028
	// §SD5, M3). Hits skip the worker entirely. The broker also
	// enforces a SQL-prefix gate (SELECT/SHOW/DESCRIBE/EXPLAIN/WITH);
	// any other prefix is treated as not cacheable regardless of
	// this flag. Caller is responsible for not setting this on
	// non-deterministic queries (now(), rand(), network funcs,
	// mutable dictionaries).
	Cacheable bool
	// Settings are ClickHouse settings for this statement, sent as SET
	// statements ahead of it. The broker takes the execution bounds
	// (max_threads, max_block_size, max_query_size, max_result_rows,
	// max_execution_time, result_overflow_mode, readonly) and refuses the
	// request for any other.
	Settings map[string]string
	// Params binds `{name:Type}` placeholders (ADR-0133 §SD2): the broker
	// validates each name against the input-table identifier charset,
	// prepends one `SET param_<name> = '<value>';` statement per entry to
	// the submitted script (ahead of any InputTables prelude, after the
	// cacheability prefix gate), and folds every sorted name=value pair
	// into the result-cache key. Values are raw strings; typed
	// substitution stays the engine's job, exactly as on the ClickHouse
	// HTTP interface's `param_*` channel.
	Params map[string]string
	// InputTables exposes in-memory Arrow data as TEMPORARY tables to
	// the SQL (ADR-0094 §SD5). Each value is Arrow IPC in the `Arrow`
	// file format (with footer — i.e. ipc.FileWriter output, NOT
	// ArrowStream). The broker writes each to a private temp dir and
	// prepends `CREATE TEMPORARY TABLE <name> AS SELECT * FROM
	// file('<abs>','Arrow');` to SQL before submitting. Names must be
	// `[A-Za-z_][A-Za-z0-9_]*` (≤64 bytes); others are rejected. When
	// non-empty, each table's bytes fold into the result-cache key, so
	// a cached entry never outlives a changed input under unchanged
	// SQL — callers may set Cacheable even for volatile inputs.
	InputTables map[string][]byte
	// Task is the agent task whose call supplied SQL, empty for the
	// person's statement and for one the caller composed (ADR-0403). Empty
	// takes the mark the caller's context carries
	// ([github.com/stergiotis/boxer/public/db/fairlead.TaskOf]). The broker
	// leads SQL under it at the worker and leads its own prelude without
	// it. It is not part of the result-cache key: a hit sends nothing.
	Task string
}

// ExecReply wraps a broker response. The embedded ReadCloser exposes
// the SQL output bytes; for M2 this is always a bytes.Reader (no
// streaming over the bus). Err returns the worker's exit error and
// stderr tail if the worker exited non-zero, otherwise nil. CacheHit
// is true when the result came from the per-pool LRU (ADR-0028 §SD5,
// M3) and no worker was touched.
type ExecReply struct {
	io.ReadCloser
	ContentType string
	Elapsed     time.Duration
	CacheHit    bool
	err         error
}

// Err returns the worker's error after the body has been read (or
// available immediately; reading the body is not required to observe
// Err in M2 since the broker has already drained the worker).
func (inst *ExecReply) Err() (err error) {
	err = inst.err
	return
}

// ExecOnPool publishes a request on `runtime.ch.local.exec.<poolName>` via
// the given bus and returns the decoded reply. The caller's bus
// client must hold a SubjectFilter with CapDirectionPub (or Both)
// matching `runtime.ch.local.exec.<poolName>` (or a wildcard that covers it).
//
// ctx is honoured two ways: (1) if it has a deadline, the deadline is
// encoded into the wire request, and the broker kills the worker when
// it passes; (2) ctx.Err() is checked at entry. ctx cancellation
// without a deadline is NOT propagated to the broker — the in-proc bus
// API has no per-call ctx. The bus's request timeout ends at most the
// caller's wait, never the running query; give ctx a deadline to
// bound the query itself.
//
// On success rep.ReadCloser delivers the SQL output bytes; on
// worker-side failure rep is non-nil with Err() set to the worker's
// error and any stderr tail. On bus-side failure (timeout,
// permission denied) err is non-nil and rep is nil.
func ExecOnPool(ctx context.Context, bus app.BusI, poolName string, req ExecRequest) (rep *ExecReply, err error) {
	if err = ctx.Err(); err != nil {
		err = eh.Errorf("chlocalbroker: ctx cancelled before request: %w", err)
		return
	}
	if bus == nil {
		err = eh.Errorf("chlocalbroker: bus is nil")
		return
	}
	if poolName == "" {
		err = eh.Errorf("chlocalbroker: pool name is empty")
		return
	}
	wireReq := wireRequest{
		SQL:         req.SQL,
		Format:      req.Format,
		Streaming:   req.Streaming,
		Cacheable:   req.Cacheable,
		Settings:    req.Settings,
		Params:      req.Params,
		InputTables: req.InputTables,
		Task:        req.Task,
	}
	if wireReq.Task == "" {
		wireReq.Task = fairlead.TaskOf(ctx)
	}
	if deadline, ok := ctx.Deadline(); ok {
		wireReq.DeadlineUnixNanos = deadline.UnixNano()
	}
	reqBytes, err := encodeRequest(wireReq)
	if err != nil {
		return
	}
	wctx, stop := waitPastDeadline(ctx)
	defer stop()
	replyBytes, err := bus.Request(wctx, SubjectExecPrefix+poolName, reqBytes)
	if err != nil {
		err = eb.Build().Str("subject", SubjectExecPrefix+poolName).Errorf("chlocalbroker: bus request failed: %w", err)
		return
	}
	decoded, err := decodeReply(replyBytes)
	if err != nil {
		return
	}
	rep = &ExecReply{
		ReadCloser:  io.NopCloser(bytes.NewReader(decoded.Body)),
		ContentType: decoded.ContentType,
		Elapsed:     time.Duration(decoded.ElapsedNs),
		CacheHit:    decoded.CacheHit,
	}
	if !decoded.OK {
		if decoded.Stderr != "" {
			rep.err = eb.Build().Str("stderr", decoded.Stderr).Errorf("chlocalbroker: %s (stderr: %s)", decoded.Error, decoded.Stderr) //boxer:lint disable=CS013 reason="the local engine's own diagnostic; play classifies on ClickHouse text like UNKNOWN_TABLE through err.Error()"
		} else {
			rep.err = eb.Build().Errorf("chlocalbroker: %s", decoded.Error) //boxer:lint disable=CS013 reason="the local engine's own diagnostic; play classifies on ClickHouse text like UNKNOWN_TABLE through err.Error()"
		}
	}
	return
}

// replyGrace is how long past the caller's deadline the request waits for
// the reply: the service enforces the deadline the request carries and
// answers with its own error, which says more than a bus timeout.
const replyGrace = 2 * time.Second

// waitPastDeadline is ctx for the bus wait of a request whose deadline the
// service enforces: its values, its cancellation, and its deadline moved
// replyGrace later. A ctx without a deadline is returned as it is.
func waitPastDeadline(ctx context.Context) (wctx context.Context, stop func()) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return ctx, func() {}
	}
	wctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline.Add(replyGrace))
	unhook := context.AfterFunc(ctx, func() {
		if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			cancel()
		}
	})
	stop = func() {
		unhook()
		cancel()
	}
	return
}
