// Package queryrunsvc is the query-run capture service (ADR-0115 S1):
// a stateless, idempotent, loopback-only HTTP endpoint that a
// ClickHouse-owned refreshable materialized view pulls. GET /pull runs
// the queryrunfacts extract against the same server, encodes the rows
// through the generated boxer.facts DML builders, and streams the
// resulting Arrow IPC back — exactly the bytes chstore would insert, so
// no re-encoding tier exists anywhere in the plane (ADR-0115 SD3).
//
// The service holds no write authority: ClickHouse performs the INSERT
// as part of the refresh, the pipeline is a schema object (drop/create
// reconciled at boot), and its health is a table
// (system.view_refreshes). Statelessness is mandatory: url() reads
// amplify (a pipeline-construction pass and a data pass were measured),
// so /pull must return the same answer for back-to-back reads —
// watermarks derive from the destination, never from having-been-read.
package queryrunsvc

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog"
	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryrunfacts"
	"github.com/stergiotis/boxer/public/net/loopback"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// Env registry (ADR-0009): the queryrunsd coordinates.
var (
	ListenAddr = env.NewString(env.Spec{
		Name:        "IMZERO2_QUERYRUNS_LISTEN",
		CliFlagName: "listen",
		Default:     "127.0.0.1:8127",
		Description: "bind address for the queryrunsd /pull endpoint (ADR-0115); must be a loopback host — the refreshable MV reads it via url()",
		Category:    env.CategoryObservability,
	})
	Cadence = env.NewDuration(env.Spec{
		Name:        "IMZERO2_QUERYRUNS_CADENCE",
		CliFlagName: "cadence",
		Default:     "5s",
		Description: "refresh cadence of the capture materialized view (whole seconds, minimum 1s); ClickHouse owns the schedule (ADR-0115 SD2)",
		Category:    env.CategoryObservability,
	})
	Backfill = env.NewString(env.Spec{
		Name:        "IMZERO2_QUERYRUNS_BACKFILL",
		CliFlagName: "backfill",
		Default:     BackfillAll,
		Description: "how far a FIRST-BOOT backfill reaches: all (the source's whole retention), none (start at service start), or a duration such as 24h; ignored once the destination holds facts older than it, so downtime catch-up is unaffected (ADR-0115)",
		Category:    env.CategoryObservability,
	})
	Scope = env.NewCategorialString(env.Spec{
		Name:        "IMZERO2_QUERYRUNS_SCOPE",
		CliFlagName: "scope",
		Default:     string(queryrunfacts.ScopeAll),
		Description: "capture scope: every terminal query_log event, only boxer-stamped ones, or off (the endpoint serves empty batches)",
		Category:    env.CategoryObservability,
	}, scopeNames())
)

// scopeNames spells queryrunfacts.AllScopes for the registry's allowed
// values.
func scopeNames() (names []string) {
	for _, sc := range queryrunfacts.AllScopes() {
		names = append(names, string(sc))
	}
	return
}

// Backfill modes for ParseBackfill / the IMZERO2_QUERYRUNS_BACKFILL knob.
const (
	// BackfillAll reaches the source's whole retention on first boot — the
	// original behaviour, and the default.
	BackfillAll = "all"
	// BackfillNone starts at service start: no history, only what happens
	// from now on.
	BackfillNone = "none"
)

// ParseBackfill resolves the IMZERO2_QUERYRUNS_BACKFILL spelling to the
// Config.BackfillFrom instant, relative to now: "all" (or empty) yields the
// zero time — unbounded, as before — "none" yields now, and any Go duration
// yields that far back. now is a parameter so the resolution is testable.
func ParseBackfill(spec string, now time.Time) (from time.Time, err error) {
	switch spec {
	case "", BackfillAll:
		return
	case BackfillNone:
		return now, nil
	}
	d, derr := time.ParseDuration(spec)
	if derr != nil {
		err = eb.Build().Str("spec", spec).Errorf("queryrunsvc: backfill is not \""+BackfillAll+"\", \""+BackfillNone+"\", or a duration: %w", derr)
		return
	}
	if d < 0 {
		err = eb.Build().Str("spec", spec).Errorf("queryrunsvc: backfill duration must not be negative")
		return
	}
	return now.Add(-d), nil
}

// Config parameterises a Service. Zero values fall back to the env
// registry — this package's IMZERO2_QUERYRUNS_* entries, and the shared
// CLICKHOUSE_* coordinates through chclient.ConfigFromEnv for the
// endpoint and credentials — and to the conventional boxer.facts
// coordinates; tests point Database/Table at a scratch database.
type Config struct {
	Listen   string
	ChURL    string
	ChUser   string
	Password string
	Cadence  time.Duration
	Scope    queryrunfacts.ScopeE
	Database string
	Table    string
	BatchCap int
	// BackfillFrom bounds a first-boot backfill: with an empty destination
	// the extract has no watermark to be newer than and otherwise reaches
	// the source's whole retention. Zero keeps that behaviour; a non-zero
	// value starts there instead, and later refreshes do not reach back past
	// it. Ignored once the destination holds facts older than it, so a
	// restart after downtime still catches up over the gap. Left zero, New
	// resolves IMZERO2_QUERYRUNS_BACKFILL against the current time.
	BackfillFrom time.Time
	// ReadTable is the relation the capture reads stored query runs from
	// when an insert transform keeps the facts in a deployment's own table
	// (ADR-0402 §SD3): the watermark, the filter of already-stored events and
	// the check before the view is created. Database-qualified; empty takes
	// BOXER_FACTS_READ_TABLE for boxer.facts, and the destination itself for
	// any other table. Without a transform the capture reads the destination
	// whatever this says.
	ReadTable string
}

// Service is the running capture endpoint. Construct with New, then
// Start (bind → reconcile → serve); Stop shuts the HTTP server down —
// the pipeline objects stay, refreshing against a dead endpoint until
// the next start catches up (pull-shape degradation, ADR-0115 SD2).
type Service struct {
	cfg Config
	cli *chclient.Client
	log zerolog.Logger
	srv *http.Server
	ln  net.Listener
	// route is what the last reconcile settled under an insert transform:
	// the transform, its target and the schema it returns. nil serves and
	// reads the facts columns, as without a transform.
	route atomic.Pointer[captureRoute]
	// failed carries a serve error after Start: the endpoint is gone while
	// the process lives on, which a supervisor cannot see unless the
	// caller exits on it.
	failed chan error
}

// New fills cfg defaults and constructs the service.
func New(cfg Config, log zerolog.Logger) (s *Service, err error) {
	if cfg.Listen == "" {
		cfg.Listen = ListenAddr.Get()
	}
	ch := chclient.ConfigFromEnv()
	if cfg.ChURL == "" {
		cfg.ChURL = ch.URL
	}
	if cfg.ChUser == "" {
		cfg.ChUser = ch.User
	}
	if cfg.Password == "" {
		cfg.Password = ch.Password
	}
	if cfg.Cadence <= 0 {
		cfg.Cadence = Cadence.Get()
	}
	if cfg.Scope == "" {
		cfg.Scope = queryrunfacts.ScopeE(Scope.Get())
	}
	if !cfg.Scope.Valid() {
		err = eb.Build().Str("scope", string(cfg.Scope)).Errorf("queryrunsvc: unknown scope")
		return
	}
	if cfg.Database == "" {
		cfg.Database = factsschema.DatabaseName
	}
	if cfg.Table == "" {
		cfg.Table = factsschema.TableName
	}
	if cfg.BatchCap <= 0 {
		cfg.BatchCap = queryrunfacts.DefaultBatchCap
	}
	if cfg.ReadTable == "" && cfg.Database+"."+cfg.Table == factsschema.QualifiedTableName {
		cfg.ReadTable, err = factsschema.ReadTable()
		if err != nil {
			return
		}
	}
	if cfg.ReadTable == "" {
		cfg.ReadTable = cfg.Database + "." + cfg.Table
	}
	if err = recordstore.CheckTableRef(cfg.ReadTable); err != nil {
		err = eh.Errorf("queryrunsvc: ReadTable: %w", err)
		return
	}
	if cfg.BackfillFrom.IsZero() {
		cfg.BackfillFrom, err = ParseBackfill(Backfill.Get(), time.Now())
		if err != nil {
			return
		}
	}
	s = &Service{
		cfg:    cfg,
		cli:    chclient.New(chclient.Config{URL: cfg.ChURL, User: cfg.ChUser, Password: cfg.Password}, taggedHTTPClient(queryrunfacts.ReconcileTag)),
		log:    log,
		failed: make(chan error, 1),
	}
	s.srv = &http.Server{Handler: s.hostGuard(s.handler()), ReadHeaderTimeout: 5 * time.Second}
	return
}

// hostGuard refuses a request whose Host header is not a loopback host with
// this listener's bound port, stopping localhost DNS-rebinding reads from a
// browser. Matches introspecthttp's guard.
func (s *Service) hostGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			s.log.Warn().Str("host", r.Host).Str("path", r.URL.Path).Msg("queryrunsvc: refusing a request for a host other than this loopback listener")
			http.Error(w, "misdirected request: the Host is not this loopback listener", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) hostAllowed(host string) (ok bool) {
	if s.ln == nil {
		return false
	}
	tcp, isTCP := s.ln.Addr().(*net.TCPAddr)
	if !isTCP {
		return false
	}
	h, port, err := net.SplitHostPort(host)
	if err != nil {
		h, port = host, "80"
	}
	return loopback.IsHost(h) && port == strconv.Itoa(tcp.Port)
}

// taggedHTTPClient sends every query with log_comment set to tag, so the
// service's own traffic stays out of what it captures. A query's own
// SETTINGS log_comment — the extract's — takes precedence over the URL
// parameter. The response-header bound matches chclient's default client.
func taggedHTTPClient(tag string) (c *http.Client) {
	base := http.DefaultTransport
	if tr, ok := base.(*http.Transport); ok {
		tr = tr.Clone()
		tr.ResponseHeaderTimeout = 30 * time.Second
		base = tr
	}
	return &http.Client{Transport: logCommentTransport{base: base, tag: tag}}
}

type logCommentTransport struct {
	base http.RoundTripper
	tag  string
}

func (inst logCommentTransport) RoundTrip(req *http.Request) (resp *http.Response, err error) {
	req = req.Clone(req.Context())
	q := req.URL.Query()
	q.Set("log_comment", inst.tag)
	req.URL.RawQuery = q.Encode()
	return inst.base.RoundTrip(req)
}

// FactsTable is the qualified destination table.
func (s *Service) FactsTable() string { return s.cfg.Database + "." + s.cfg.Table }

// MvName is the qualified materialized-view name, co-located with the
// destination so a scratch-database test tears everything down at once.
func (s *Service) MvName() string { return s.cfg.Database + "." + queryrunfacts.MvBaseName }

// Addr returns the bound address (resolved port once started).
func (s *Service) Addr() (a string) {
	if s.ln != nil {
		return s.ln.Addr().String()
	}
	return s.cfg.Listen
}

// PullURL is the endpoint the materialized view reads.
func (s *Service) PullURL() string { return "http://" + s.Addr() + "/pull" }

// Start binds the listener (refusing non-loopback — the endpoint is
// unauthenticated by loopback containment, the introspecthttp
// precedent), reconciles the pipeline objects, and serves in a
// background goroutine. A failed reconciliation fails Start: under
// systemd Restart=always the unit retries until ClickHouse is up, and
// pull-shape means nothing is lost while it waits.
//
// The ClickHouse endpoint must be on this host too: the materialized view
// pulls PullURL, a loopback address, from the server's side, so against a
// remote server every refresh would fail while Start succeeded. A server
// in a container on this host passes the check and fails the same way,
// since its loopback is not the host's.
func (s *Service) Start(ctx context.Context) (err error) {
	chURL, parseErr := url.Parse(s.cfg.ChURL)
	if parseErr != nil {
		err = eb.Build().Str("chURL", env.RedactURL(s.cfg.ChURL)).Errorf("queryrunsvc: bad ClickHouse url: %w", parseErr)
		return
	}
	if !loopback.IsHost(chURL.Hostname()) {
		err = eb.Build().Str("chURL", env.RedactURL(s.cfg.ChURL)).Errorf("queryrunsvc: refusing a ClickHouse endpoint off this host; the materialized view reaches /pull over loopback")
		return
	}
	// Loopback only: the refreshable MV reaches /pull over loopback, and remote
	// exposure (token+TLS) is deferred to ADR-0082 §SD1.
	ln, lnErr := loopback.Gate{Name: "queryrunsvc", LoopbackOnly: true}.Listen(ctx, s.cfg.Listen)
	if lnErr != nil {
		err = lnErr
		return
	}
	s.ln = ln
	err = s.Reconcile(ctx)
	if err != nil {
		_ = ln.Close()
		s.ln = nil
		return
	}
	go s.serve(ln)
	s.log.Info().Str("addr", s.Addr()).Str("mv", s.MvName()).Str("scope", string(s.cfg.Scope)).
		Msg("queryrunsvc: /pull listening; refreshable MV reconciled")
	return
}

// serve runs the HTTP server on ln until Stop, reporting any other end on
// failed.
func (s *Service) serve(ln net.Listener) {
	if serveErr := s.srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		s.failed <- eh.Errorf("queryrunsvc: serve: %w", serveErr)
	}
}

// Failed delivers the error that stopped the endpoint serving, if one
// does; a graceful Stop sends nothing.
func (s *Service) Failed() <-chan error { return s.failed }

// Stop gracefully shuts the HTTP server down.
func (s *Service) Stop(ctx context.Context) (err error) {
	err = s.srv.Shutdown(ctx)
	return
}

func (s *Service) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pull", s.handlePull)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	return mux
}

// handleHealthz reports process liveness only — pipeline health is
// deliberately a ClickHouse concern (system.view_refreshes), not a
// self-report.
func (s *Service) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// handlePull extracts, encodes, and streams. Every failure is a 500
// whose text lands in system.view_refreshes.exception via the refresh
// machinery — the operator reads pipeline errors as data.
func (s *Service) handlePull(w http.ResponseWriter, r *http.Request) {
	rows, err := s.extract(r.Context())
	if err != nil {
		s.log.Warn().Err(err).Msg("queryrunsvc: extract failed")
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.servePull(w, r, rows)
}

// servePull encodes rows and answers the request with them: the facts
// columns, or under an insert transform the transform's output in the
// schema the reconcile settled.
func (s *Service) servePull(w http.ResponseWriter, r *http.Request, rows []queryrunfacts.Row) {
	ent := dml.NewInEntityFacts(memory.NewGoAllocator(), len(rows))
	err := queryrunfacts.BuildEntities(ent, rows)
	if err != nil {
		s.log.Warn().Err(err).Msg("queryrunsvc: encode failed")
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	records, err := ent.TransferRecords(nil)
	if err != nil {
		s.log.Warn().Err(err).Msg("queryrunsvc: transfer failed")
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer func() {
		for _, rec := range records {
			rec.Release()
		}
	}()
	schema := ent.GetSchema()
	if route := s.route.Load(); route != nil {
		out, release, tErr := route.transform(s.FactsTable(), records)
		if tErr != nil {
			s.log.Warn().Err(tErr).Msg("queryrunsvc: transform failed")
			http.Error(w, tErr.Error(), http.StatusInternalServerError)
			return
		}
		defer release()
		records, schema = out, route.schema
	}
	// ArrowStream = the IPC stream format (schema + batches; a zero-row
	// response is a valid schema-only stream, which url() reads as an
	// empty table). Encode into memory first, then answer through
	// ServeContent: the ClickHouse url() reader skips column buffers a
	// projecting query does not touch — and resumes interrupted reads —
	// via HTTP range requests, which a stream-only response cannot serve
	// (ADR-0134 update 2026-08-01). Buffering also turns an encode
	// failure into a clean 500 instead of a truncated body.
	var buf bytes.Buffer
	iw := ipc.NewWriter(&buf, ipc.WithSchema(schema))
	for _, rec := range records {
		if wErr := iw.Write(rec); wErr != nil {
			s.log.Warn().Err(wErr).Msg("queryrunsvc: stream encode failed")
			http.Error(w, wErr.Error(), http.StatusInternalServerError)
			return
		}
	}
	if cErr := iw.Close(); cErr != nil {
		s.log.Warn().Err(cErr).Msg("queryrunsvc: stream close failed")
		http.Error(w, cErr.Error(), http.StatusInternalServerError)
		return
	}
	// The body is not stable across requests — query_log grows and an
	// append moves the watermark — so a ranged continuation must be able
	// to tell it is reading a different answer. The content hash as ETag
	// makes a stale If-Range fall back to a full 200 instead of splicing
	// two streams (the /table precedent, ADR-0134 update 2026-08-01).
	sum := blake3.Sum256(buf.Bytes())
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
	w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(buf.Bytes()))
	if len(rows) > 0 {
		s.log.Debug().Int("rows", len(rows)).Msg("queryrunsvc: served pull batch")
	}
}

// extract runs the composed extract SELECT and decodes the JSONEachRow
// response. Scope off short-circuits to an empty batch — the pipeline
// keeps ticking, capturing nothing, and flipping the scope back needs
// no DDL.
func (s *Service) extract(ctx context.Context) (rows []queryrunfacts.Row, err error) {
	if s.cfg.Scope == queryrunfacts.ScopeOff {
		return
	}
	// Under an insert transform the stored query runs are read through the
	// read relation: the watermark, and the filter of already-stored events
	// that is then the only deduplication (ADR-0115 update of 2026-11-22).
	stored := s.FactsTable()
	if s.route.Load() != nil {
		stored = s.cfg.ReadTable
	}
	sql, err := queryrunfacts.ComposeExtractSql(stored, s.PullURL(), s.cfg.Scope, s.cfg.BatchCap, s.cfg.BackfillFrom)
	if err != nil {
		return
	}
	body, err := s.cli.Query(ctx, sql)
	if err != nil {
		err = eh.Errorf("queryrunsvc: extract query: %w", err)
		return
	}
	defer func() { _ = body.Close() }()
	dec := jsontext.NewDecoder(body)
	for {
		var row queryrunfacts.Row
		if dErr := json.UnmarshalDecode(dec, &row); dErr != nil {
			if errors.Is(dErr, io.EOF) {
				break
			}
			err = eb.Build().Int("row", len(rows)).Errorf("queryrunsvc: decode extract row: %w", dErr)
			return
		}
		rows = append(rows, row)
	}
	return
}
