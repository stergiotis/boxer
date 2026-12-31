package play

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/db/fairlead"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"

	"github.com/stergiotis/boxer/public/keelson/runtime/queryrunfacts"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/listrow"
)

// play_runs_history.go is the ADR-0115 S2 glass surface: the History tab's
// "Recorded runs" section, reading captured KindQueryRun facts back from
// boxer.facts through whatever endpoint the user is on. It complements
// the session list above it: that one is this process's editor ring
// (restore an entry), this one is the server's durable record — every
// terminal query, every client, surviving restarts. Selecting a run shows
// its accounting; the drill-downs are handed to the editor as ordinary SQL
// (ReplaceSql) rather than rendered as bespoke panes — the tool observing
// itself with its own instrument.
//
// Fetching is deliberately manual-plus-on-reveal: the capture pipeline
// lands rows on a seconds-order cadence (queryrunsd MV refresh), so an
// auto-poll would mostly re-read an unchanged table. The fetch runs off
// the render thread with the armColumnDiag generation guard; the render
// polls a snapshot.

// runsHistoryFactsTable is the relation captured runs are read from: the
// facts read table (BOXER_FACTS_READ_TABLE, ADR-0402 §SD3), boxer.facts by
// default. A malformed setting, which a host refuses at boot, reads
// boxer.facts. Endpoints without it (chlocal, a foreign server) surface the
// server error plus a hint instead.
func runsHistoryFactsTable() (table string) {
	table, err := factsschema.ReadTable()
	if err != nil {
		table = factsschema.QualifiedTableName
	}
	return
}

const (
	// runsHistoryLimit bounds one read; queryrunfacts caps it further.
	runsHistoryLimit = 100
	// runsHistoryTimeout bounds one fetch round-trip (diagProbeTimeout's
	// rationale: generous for remote links, finite for hangs).
	runsHistoryTimeout = 15 * time.Second
)

// runsHistoryDriver owns the async fetch and its render-thread snapshot.
type runsHistoryDriver struct {
	// client is the window's, for the lifetime the fetch counts into; nil
	// under a substituted fetch, which runs uncounted.
	client *Client
	// fetch is the injected data path (nil = no endpoint: the section
	// stays hidden). Tests substitute it.
	fetch func(ctx context.Context) ([]queryrunfacts.HistoryRow, error)
	// status reads the capture view's refresh state beside each fetch
	// (nil = not asked). Tests substitute it.
	status func(ctx context.Context) queryrunfacts.CaptureStatus

	mu       sync.Mutex
	gen      uint64
	inFlight bool
	fetched  bool
	asOf     time.Time
	rows     []queryrunfacts.HistoryRow
	err      error
	capture  queryrunfacts.CaptureStatus

	// secFor is the fact id sec classifies (0 = none): one parse per
	// selection, not per frame. Render-thread-only.
	secFor uint64
	sec    securityVerdict
}

// newRunsHistoryDriver wires the driver against the live endpoint. A nil
// client (tests, legacy CLI) leaves fetch nil and the section hidden.
func newRunsHistoryDriver(client *Client) (d *runsHistoryDriver) {
	d = &runsHistoryDriver{client: client}
	if client != nil {
		d.fetch = func(ctx context.Context) (rows []queryrunfacts.HistoryRow, err error) {
			// The history query expands into leeway's read-back helper family,
			// which is a server-side install. play reconciles it at startup, but
			// that runs async and best-effort (installSQLSurface), so this path
			// can genuinely arrive first or arrive after a failed install — and
			// the bare symptom is `Unknown function LW_VALUE_BY_TAG_EQUAL`, which
			// reads like a typo. Ask the marker first so the pane can say what
			// is actually wrong (ADR-0171 §SD2).
			marker, mErr := client.rawTsvQuery(ctx, queryrunfacts.SurfaceVersionSql())
			if err = queryrunfacts.CheckSurfaceVersion(marker, mErr); err != nil {
				return
			}
			sql, err := queryrunfacts.ComposeHistorySql(runsHistoryFactsTable(), runsHistoryLimit)
			if err != nil {
				return
			}
			raw, err := client.rawTsvQuery(ctx, sql)
			if err != nil {
				return
			}
			rows, err = queryrunfacts.ParseHistoryRows(raw)
			return
		}
		d.status = func(ctx context.Context) (st queryrunfacts.CaptureStatus) {
			// The capture view lives in the facts database, wherever the
			// rows are read from.
			raw, qErr := client.rawTsvQuery(ctx, queryrunfacts.CaptureStatusSql(factsschema.DatabaseName))
			st, pErr := queryrunfacts.ParseCaptureStatus(raw, qErr)
			if pErr != nil {
				st = queryrunfacts.CaptureStatus{State: queryrunfacts.CaptureUnknown}
			}
			return
		}
	}
	return
}

// refresh starts one background fetch; a no-op while one is in flight or
// without an endpoint. Completion stores under the generation guard.
func (inst *runsHistoryDriver) refresh() {
	if inst.fetch == nil {
		return
	}
	inst.mu.Lock()
	if inst.inFlight {
		inst.mu.Unlock()
		return
	}
	inst.inFlight = true
	inst.gen++
	gen := inst.gen
	fetch, status := inst.fetch, inst.status
	inst.mu.Unlock()
	inst.client.Go(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, runsHistoryTimeout)
		defer cancel()
		rows, err := fetch(ctx)
		var capture queryrunfacts.CaptureStatus
		if status != nil {
			capture = status(ctx)
		}
		inst.mu.Lock()
		if gen == inst.gen {
			inst.rows, inst.err, inst.capture = rows, err, capture
			inst.fetched = true
			inst.asOf = time.Now()
			inst.inFlight = false
		}
		inst.mu.Unlock()
	})
}

// maybeRefreshOnReveal fires the first fetch when the section first
// renders (the History tab is lazy, so this is tab-reveal time).
func (inst *runsHistoryDriver) maybeRefreshOnReveal() {
	if inst.fetch == nil {
		return
	}
	inst.mu.Lock()
	needed := !inst.fetched && !inst.inFlight
	inst.mu.Unlock()
	if needed {
		inst.refresh()
	}
}

// snapshot returns the render-thread view. The rows slice is replaced,
// never mutated, by refresh — reading it without copying is safe.
func (inst *runsHistoryDriver) snapshot() (rows []queryrunfacts.HistoryRow, err error, inFlight bool, fetched bool, asOf time.Time, capture queryrunfacts.CaptureStatus) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.rows, inst.err, inst.inFlight, inst.fetched, inst.asOf, inst.capture
}

// captureLine says what the server reports about the capture pipeline, so
// an empty list can be told apart from a pipeline that is not running.
// Empty when nothing was learned.
func captureLine(st queryrunfacts.CaptureStatus, now time.Time) (line string) {
	switch st.State {
	case queryrunfacts.CaptureAbsent:
		return "Capture not running here: no " + queryrunfacts.MvBaseName + " view on this server — start queryrunsd (ADR-0115) against it."
	case queryrunfacts.CaptureFailing:
		line = "Capture failing — queryrunsd is likely not running"
		if !st.LastSuccess.IsZero() {
			line += "; last capture " + humanize.RelTime(st.LastSuccess, now, "ago", "from now")
		}
		if st.Exception != "" {
			line += ": " + truncateRunes(st.Exception, 160)
		}
		return line
	case queryrunfacts.CaptureRunning:
		if st.LastSuccess.IsZero() {
			return "Captured by queryrunsd."
		}
		return "Captured by queryrunsd · last refresh " + humanize.RelTime(st.LastSuccess, now, "ago", "from now")
	}
	return ""
}

// rawTsvQuery POSTs sql (its own FORMAT clause included) to the live
// endpoint and returns the body — the fetchColumnNames transport without
// the parameter channel, for the readback SELECTs this file issues.
func (inst *Client) rawTsvQuery(ctx context.Context, sql string) (raw []byte, err error) {
	sql, err = fairlead.Lead(ctx, fairlead.ExitServer, "play.history", sql)
	if err != nil {
		return
	}
	var req *http.Request
	req, err = http.NewRequestWithContext(ctx, "POST", inst.URL(), strings.NewReader(sql))
	if err != nil {
		err = eh.Errorf("unable to build history request: %w", err)
		return
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if inst.cfg.User != "" {
		req.Header.Set("X-ClickHouse-User", inst.cfg.User)
	}
	if inst.cfg.Password != "" {
		req.Header.Set("X-ClickHouse-Key", inst.cfg.Password)
	}
	var resp *http.Response
	resp, err = inst.http.Do(req)
	if err != nil {
		err = eh.Errorf("history request failed: %w", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		err = eb.Build().Int("statusCode", resp.StatusCode).Str("body", strings.TrimSpace(string(body))).Errorf("history http")
		return
	}
	raw, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		err = eh.Errorf("unable to read history response: %w", err)
		return
	}
	return
}

// runRowLabel is one list line: local wall time, duration, kind, and the
// first line of the query text — prefixed with "!" for runs that ended in
// an exception, matching the session list's char budget.
func runRowLabel(row queryrunfacts.HistoryRow) (label string) {
	status := ""
	if row.ExceptionCode != 0 || (row.Event != "" && row.Event != "QueryFinish") {
		status = "! "
	}
	text := row.QueryText
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	kind := row.Kind
	if kind == "" {
		kind = "?"
	}
	// The agent's runs are marked; the person's are not (ADR-0277 §SD7).
	who := ""
	if row.Delegated() {
		who = "agent  "
	}
	label = fmt.Sprintf("%s%s  %d ms  %s  %s%s",
		status, row.Ts.Local().Format("15:04:05"), row.DurationMs, kind, who, text)
	label = truncateRunes(label, historyLabelChar)
	return
}

// renderRecordedRuns is the History tab's facts-backed section. The
// caller (renderHistoryTab) already sits in the tab's ScrollArea.
func (inst *PlayApp) renderRecordedRuns() {
	d := inst.runsHist
	if d == nil || d.fetch == nil {
		return
	}
	d.maybeRefreshOnReveal()
	ids := inst.ids
	for range c.IdScope(ids.PrepareStr("recorded-runs")) {
		c.Separator().Send()
		rows, fetchErr, inFlight, fetched, asOf, capture := d.snapshot()
		for range c.Horizontal().KeepIter() {
			for rt := range c.RichTextLabel("Recorded runs") {
				rt.Strong()
			}
			if c.Button(ids.PrepareStr("refresh"), c.Atoms().Text("Refresh").Keep()).
				SendResp().HasPrimaryClicked() {
				d.refresh()
			}
		}
		if fetched {
			if line := captureLine(capture, time.Now()); line != "" {
				diagWeak(line)
			}
		}
		switch {
		case !fetched && inFlight:
			diagWeak("Fetching captured runs…")
			return
		case fetchErr != nil:
			c.Label(firstErrorLine(fetchErr)).Wrap().Selectable(true).Send()
			if capture.State == queryrunfacts.CaptureUnknown {
				diagWeak("Captured runs live in " + runsHistoryFactsTable() + " — the queryrunsd service (ADR-0115) records them against this server.")
			}
			return
		case len(rows) == 0:
			if capture.State == queryrunfacts.CaptureRunning || capture.State == queryrunfacts.CaptureUnknown {
				diagWeak("No captured runs yet — the capture pipeline lands terminal queries within its refresh cadence.")
			}
			return
		}
		diagWeak(fmt.Sprintf("%d runs · fetched %s", len(rows), humanizeAgo(asOf)))
		present := false
		for i := range rows {
			for range c.IdScope(ids.PrepareSeq(uint64(i))) {
				open := inst.histOpen.fact == rows[i].Id
				if listrow.New(ids.PrepareStr("run"), runRowLabel(rows[i]), open).Open(open).
					Tip("Click to inspect the run as the server recorded it").SendResp().HasPrimaryClicked() {
					inst.histOpen.toggle(historyOpen{fact: rows[i].Id}, open)
					open = !open
				}
				if open {
					present = true
					for range c.Indent(ids.PrepareStr("detail")).KeepIter() {
						inst.renderRunDetail(rows[i])
					}
				}
			}
		}
		if !present {
			// The selection aged out of the fetched window; drop it silently.
			inst.histOpen.fact = 0
		}
	}
}

// firstErrorLine folds an error to its first line for the status slot.
func firstErrorLine(err error) (out string) {
	out = err.Error()
	if i := strings.IndexByte(out, '\n'); i >= 0 {
		out = out[:i]
	}
	return
}
