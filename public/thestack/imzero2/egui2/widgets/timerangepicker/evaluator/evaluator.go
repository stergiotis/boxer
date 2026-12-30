// Package evaluator runs ClickHouse SQL time-range expressions
// against a runtime-mediated clickhouse-local worker pool. Phase 4
// of ADR-0016's port (see doc/howto/imzero2-time-range-picker-port.md)
// routes through ADR-0028's chlocalbroker cap; the runtime keeps a
// warm pool of pre-spawned workers, so the typical Apply-click cost
// drops from ~50-200 ms (cold fork+exec) to ~few ms (warm hit).
//
// The Phase 2 spawn-per-Eval implementation that called exec.Command
// directly has been retired — this package no longer imports os/exec.
package evaluator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/data/chlocalbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
)

// ErrEvaluatorUnavailable is returned by NewEvaluator when the bus
// client is nil. Bus-side failures (broker not subscribed, cap filter
// rejects the subject) surface from Eval rather than the constructor —
// callers should treat per-Eval errors as the authoritative signal
// that evaluation is currently impossible.
var ErrEvaluatorUnavailable = errors.New("evaluator: bus unavailable")

// Evaluator routes time-range SQL expressions through ADR-0028's
// chlocalbroker cap on runtime.ch.local.exec.<poolName>. Cheap to construct;
// safe for concurrent Eval calls (each draws an independent worker
// from the runtime-owned pool). Close is a no-op kept for API
// forward-compatibility — the pool lifecycle belongs to the runtime,
// not to this object.
type Evaluator struct {
	bus      app.BusI
	poolName string
}

// NewEvaluator returns an Evaluator bound to the supplied bus client
// and pool name. The bus client must hold a SubjectFilter with
// CapDirectionPub matching runtime.ch.local.exec.<poolName> (or a wildcard
// that covers it). Returns ErrEvaluatorUnavailable on nil bus.
func NewEvaluator(bus app.BusI, poolName string) (inst *Evaluator, err error) {
	if bus == nil {
		err = ErrEvaluatorUnavailable
		return
	}
	if poolName == "" {
		err = eh.Errorf("evaluator: poolName must be non-empty")
		return
	}
	inst = &Evaluator{bus: bus, poolName: poolName}
	return
}

// Close is a no-op.
func (inst *Evaluator) Close() (err error) {
	return
}

// queryTemplate hands the anchor over as an instant (epoch milliseconds)
// rather than a wall-clock string: toDateTime64('…', 3, tz) would read the
// string as wall-clock time in tz and shift anchor_now by the zone offset.
const queryTemplate = `WITH fromUnixTimestamp64Milli(toInt64(%d), '%s') AS anchor_now
SELECT
  toUnixTimestamp64Milli(CAST((%s) AS DateTime64(3, '%s'))) AS from_ms,
  toUnixTimestamp64Milli(CAST((%s) AS DateTime64(3, '%s'))) AS to_ms`

// Eval evaluates the given from/to ClickHouse SQL expressions against
// the supplied anchor instant interpreted in the picker's selected
// timezone, and returns the resolved epoch-millisecond bounds. The
// anchor is injected as anchor_now (a DateTime64(3, tzName)) into the
// query via a WITH clause so user expressions can reference it freely.
//
// tzID is resolved through the timerangepicker tz catalogue; the IANA
// name is interpolated into the template. The catalogue validates
// names via time.LoadLocation on first sight, so unknown TzID values
// are caught before the broker sees a malformed query.
//
// A bound may also be written as a person would — now-15m, 2026-12-25 10:00,
// yesterday; see [timerangepicker.ReadBound].
//
// The broker appends FORMAT TabSeparated; to the SQL; the result is a
// single TSV row with two int64 columns (from_ms, to_ms).
func (inst *Evaluator) Eval(ctx context.Context, anchor time.Time, tzID uint16, fromExpr, toExpr string) (fromMs, toMs int64, err error) {
	tzName, tzErr := timerangepicker.IanaName(tzID)
	if tzErr != nil {
		err = eh.Errorf("evaluator: resolve tz: %w", tzErr)
		return
	}
	fromExpr, toExpr = boundExpr(fromExpr, false), boundExpr(toExpr, true)
	sql := fmt.Sprintf(queryTemplate, anchor.UnixMilli(), tzName, fromExpr, tzName, toExpr, tzName)

	rep, runErr := chlocalbroker.ExecOnPool(ctx, inst.bus, inst.poolName, chlocalbroker.ExecRequest{
		SQL:    sql,
		Format: "TabSeparated",
	})
	if runErr != nil {
		err = eh.Errorf("evaluator: chlocal request: %w", runErr)
		return
	}
	defer func() { _ = rep.Close() }()
	if execErr := rep.Err(); execErr != nil {
		err = eh.Errorf("evaluator: chlocal exec: %w", execErr)
		return
	}
	out, readErr := io.ReadAll(rep)
	if readErr != nil {
		err = eh.Errorf("evaluator: read result: %w", readErr)
		return
	}
	fromMs, toMs, err = parseTSVRow(out)
	if err != nil {
		err = eb.Build().Str("result", string(out)).Errorf("evaluator: unusable result: %w", err)
		return
	}
	return
}

// boundExpr is the expression a bound's text stands for.
func boundExpr(text string, end bool) (expr string) {
	if read, ok := timerangepicker.ReadBound(text, end); ok {
		return read
	}
	return text
}

func parseTSVRow(out []byte) (fromMs, toMs int64, err error) {
	s := strings.TrimSpace(string(out))
	if s == "" {
		err = eh.Errorf("empty result")
		return
	}
	lines := strings.Split(s, "\n")
	if len(lines) != 1 {
		err = eb.Build().Int("rows", len(lines)).Errorf("expected exactly 1 row")
		return
	}
	cols := strings.Split(lines[0], "\t")
	if len(cols) != 2 {
		err = eb.Build().Int("columns", len(cols)).Errorf("expected exactly 2 columns")
		return
	}
	fromMs, err = strconv.ParseInt(strings.TrimSpace(cols[0]), 10, 64)
	if err != nil {
		err = eb.Build().Str("fromMs", cols[0]).Errorf("parse from_ms: %w", err)
		return
	}
	toMs, err = strconv.ParseInt(strings.TrimSpace(cols[1]), 10, 64)
	if err != nil {
		err = eb.Build().Str("toMs", cols[1]).Errorf("parse to_ms: %w", err)
		return
	}
	return
}
