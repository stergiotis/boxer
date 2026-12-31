package regex_explorer

// ClickHouse transport: capability-mediated via ADR-0028's
// chlocalbroker. The regex explorer publishes a request on
// `runtime.ch.local.exec.regex_explorer`; the runtime broker drains a
// pre-spawned `clickhouse-local` worker's stdout and replies with
// the Arrow IPC bytes. No subprocess management lives in this
// package post-M2.

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/keelson/data/chlocalbroker"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// chLocalPoolName is the pool the regex explorer asks the broker for.
// Each app gets an isolated pool so warm workers are not shared with
// other consumers (separate accounting, watchdog, future cache).
const chLocalPoolName = "regex_explorer"

// ChLocalCapPattern is the SubjectFilter pattern the app declares in
// its Manifest.Caps — see app_register.go.
//
// Exported because the standalone app is not the only host: a widget that
// embeds [EmbeddedApp] carries no manifest of its own, so the capability
// has to be declared by whichever app hosts the widget. Without it the
// explorer's ClickHouse tabs and its SD1 tripwire are denied by the
// broker, with the reason on the tabs — the honest degradation, but
// only the grant makes them work.
const ChLocalCapPattern = chlocalbroker.SubjectExecPrefix + chLocalPoolName

// maxQuerySize is how many bytes one query may have. The text is a literal in
// it, and ClickHouse's own limit of 256 KiB counts the literal's escapes.
const maxQuerySize = 64 << 20

// errNoBus is what a query gets in a host without the app runtime.
var errNoBus = errors.New("this host has no app runtime to reach ClickHouse through")

// isAttached reports whether bus leads anywhere: a host without a runtime
// hands out a [runtimeapp.NoopBus].
func isAttached(bus runtimeapp.BusI) bool {
	if bus == nil {
		return false
	}
	_, noop := bus.(*runtimeapp.NoopBus)
	return !noop
}

// executeArrowStreamViaBus publishes the query on
// runtime.ch.local.exec.regex_explorer via the supplied BusI, ingests the
// reply bytes as an Arrow IPC stream, and returns the reader + a
// closer to release the reply. ctx.Deadline (if any) is forwarded to
// the broker so a cancelled caller doesn't pin a worker.
func executeArrowStreamViaBus(ctx context.Context, bus runtimeapp.BusI, sql string, alloc memory.Allocator) (rdr *ipc.Reader, closer io.Closer, err error) {
	if !isAttached(bus) {
		err = eh.Errorf("regex_explorer: %w", errNoBus)
		return
	}
	rep, reqErr := chlocalbroker.ExecOnPool(ctx, bus, chLocalPoolName, chlocalbroker.ExecRequest{
		SQL:      sql,
		Format:   "ArrowStream",
		Settings: map[string]string{"max_query_size": strconv.Itoa(maxQuerySize)},
	})
	if reqErr != nil {
		err = eh.Errorf("regex_explorer: chlocal cap request: %w", reqErr)
		return
	}
	if repErr := rep.Err(); repErr != nil {
		_ = rep.Close()
		err = eh.Errorf("regex_explorer: chlocal exec: %w", repErr)
		return
	}
	rdrObj, rdrErr := ipc.NewReader(rep, ipc.WithAllocator(alloc))
	if rdrErr != nil {
		_ = rep.Close()
		err = eh.Errorf("regex_explorer: arrow reader: %w", rdrErr)
		return
	}
	rdr = rdrObj
	closer = rep
	return
}

// isEngineRejection reports whether err is ClickHouse itself refusing the
// query — a `DB::Exception` from the worker — as opposed to a failure on
// the way there (bus timeout, refused capability, no bus, pool trouble).
// The broker carries no typed error, so this keys on the exception marker
// clickhouse-local writes to stderr, which the broker forwards in the
// error text.
func isEngineRejection(err error) bool {
	return err != nil && strings.Contains(err.Error(), "DB::Exception")
}

// exceptionCode matches an error-code name the way ClickHouse writes it at
// the end of an exception, "(BAD_ARGUMENTS)".
var exceptionCode = regexp.MustCompile(`\(([A-Z][A-Z0-9_]+)\)`)

// exceptionMarker starts ClickHouse's own text in what the broker returns.
const exceptionMarker = "DB::Exception: "

// exceptionCodeOf returns the code of the exception in msg, "" without one.
// The code is the last such word: before it stands the echoed query, which
// holds the person's text and may well have one of its own.
func exceptionCodeOf(msg string) (code string) {
	i := strings.Index(msg, exceptionMarker)
	if i < 0 {
		return
	}
	if all := exceptionCode.FindAllStringSubmatch(msg[i:], -1); len(all) > 0 {
		code = all[len(all)-1][1]
	}
	return
}

// isPatternRejection reports whether err is ClickHouse refusing to compile
// the pattern, as opposed to an exception about anything else in the query.
func isPatternRejection(err error) bool {
	return isEngineRejection(err) && exceptionCodeOf(err.Error()) == "CANNOT_COMPILE_REGEXP"
}

// clickHouseMessage reduces err to what a user needs to read: ClickHouse's
// own exception text and its code, without the transport chain the broker
// wraps it in ("execute query: … chlocalpool: worker exit: exit status 36
// (stderr: Code: 36. DB::Exception: …") or the echoed query ("In scope
// SELECT …"). Where ClickHouse was not reached, the message says why in the
// same terms: no capability, no runtime, no program, no answer in time.
func clickHouseMessage(err error) (msg string) {
	msg = err.Error()
	i := strings.Index(msg, exceptionMarker)
	if i < 0 {
		msg = transportMessage(err)
		return
	}
	text := msg[i+len(exceptionMarker):]
	if strings.HasPrefix(text, "Max query size exceeded") {
		msg = "The text is too long to send to ClickHouse: with the pattern it may have " + strconv.Itoa(maxQuerySize>>20) + " MB."
		return
	}
	if j := strings.Index(text, ": In scope "); j >= 0 {
		text = text[:j]
	}
	if j := strings.IndexByte(text, '\n'); j >= 0 {
		text = text[:j]
	}
	text = strings.TrimSuffix(strings.TrimSpace(text), ".")
	if code := exceptionCodeOf(msg); code != "" && !strings.HasSuffix(text, "("+code+")") {
		text += " (" + code + ")"
	}
	msg = text
	return
}

// withoutCode is a [clickHouseMessage] without the code at its end.
func withoutCode(msg string) string {
	if loc := exceptionCode.FindAllStringIndex(msg, -1); len(loc) > 0 && loc[len(loc)-1][1] == len(msg) {
		return strings.TrimSpace(msg[:loc[len(loc)-1][0]])
	}
	return msg
}

// transportMessage words a failure on the way to ClickHouse. The broker's
// reply carries text only, so all but the first three cases go by it.
func transportMessage(err error) (msg string) {
	switch {
	case errors.Is(err, inprocbus.ErrPermissionViolation):
		msg = "this window may not query ClickHouse — its host app does not grant " + ChLocalCapPattern
		return
	case errors.Is(err, errNoBus):
		msg = errNoBus.Error()
		return
	case errors.Is(err, context.DeadlineExceeded):
		msg = "no answer within " + strconv.Itoa(int(queryTimeout.Seconds())) + " seconds"
		return
	}
	msg = err.Error()
	if _, why, ok := strings.Cut(msg, "chlocalpool: binary: "); ok {
		msg = "the ClickHouse program was not found on this computer (" + why + ")"
		return
	}
	for _, wrap := range []string{"chlocal exec: ", "chlocal cap request: "} {
		if _, rest, ok := strings.Cut(msg, wrap); ok {
			msg = rest
		}
	}
	return
}
