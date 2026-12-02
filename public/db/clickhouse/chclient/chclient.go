// Package chclient is a HTTP-based ClickHouse client for runtime services
// per ADR-0026 M2.5b. Modelled on play.Client (the SQL-playground HTTP
// client) plus the card_anchor integration test's minimal InsertArrow
// path. Provides:
//
//   - Ping for skip-if-unavailable test gating.
//   - Exec for DDL and side-effect SQL.
//   - Query for SELECT with caller-managed body decoding.
//   - InsertArrow for Arrow IPC bulk writes via FORMAT Arrow.
//
// CGO-free; HTTP port 8123 by convention. The project's localhost CH
// reference is in memory: reference_clickhouse_localhost_defaults.
package chclient

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Config carries the connection URL + credentials. URL is the base HTTP
// endpoint (e.g. "http://localhost:8123/"); operations append query
// strings as needed.
// The client's exit points (ADR-0367 §SD1): every statement it sends is led
// through the fairlead under one of these names.
const (
	sitePost         = "chclient.post"
	siteQueryExt     = "chclient.queryExternal"
	siteInsertArrow  = "chclient.insertArrow"
	siteQueryStream  = "chclient.queryStream"
	siteInsertStream = "chclient.insertStream"
)

type Config struct {
	URL      string
	User     string
	Password string
}

// Defaults returns the project's localhost ClickHouse coordinates per the
// user-confirmed defaults (memory: reference_clickhouse_localhost_defaults).
func Defaults() (c Config) {
	c = Config{
		URL:  "http://localhost:8123/",
		User: "default",
	}
	return
}

// ConfigFromEnv layers the CLICKHOUSE_* registry entries (ADR-0009) over
// Defaults. The endpoint is CLICKHOUSE_ENDPOINT, falling back to
// CLICKHOUSE_URL and then to the Defaults URL; credentials come from
// CLICKHOUSE_USER / CLICKHOUSE_PASSWORD. An entry that is unset or empty
// leaves the corresponding default in place, so the zero-configuration case
// stays exactly what Defaults describes.
//
// The two endpoint spellings exist because CLICKHOUSE_URL predates
// CLICKHOUSE_ENDPOINT and both remain declared; this is the one place that
// decides which wins. Either may carry a trailing slash — Ping trims it and
// the query paths tolerate its absence.
//
// Not a live re-read: the registry resolves each entry once and caches it (a
// CLI flag bound to the same Spec writes through that cache), so mutating the
// environment after the first resolution has no effect. Callers wanting a
// different server pass it in the environment before start, or build a Config
// themselves.
//
// Callers that must not read the environment (fixed coordinates, or a test
// pinning a server) keep using Defaults.
func ConfigFromEnv() (c Config) {
	c = Defaults()
	if v := clickhouseenv.Endpoint.Get(); v != "" {
		c.URL = v
	} else if v := clickhouseenv.URL.Get(); v != "" {
		c.URL = v
	}
	if v := clickhouseenv.User.Get(); v != "" {
		c.User = v
	}
	if v := clickhouseenv.Password.Get(); v != "" {
		c.Password = v
	}
	return
}

// Client wraps net/http with the small set of CH-specific shaping the
// runtime needs (headers, FORMAT Arrow URL building). Goroutine-safe.
type Client struct {
	cfg  Config
	http *http.Client
}

// defaultResponseHeaderTimeout bounds how long the default client waits for
// the server to start answering once the request is sent.
const defaultResponseHeaderTimeout = 30 * time.Second

// New constructs a Client. Passing nil for httpClient builds one that waits at
// most 30s for the server's response headers and puts no bound on the body:
// a streamed read (QueryArrow) lasts as long as its consumer takes, and an
// insert is not cut off after the server may already have committed it. The
// caller's ctx bounds the whole exchange. That client is shared by every
// New(cfg, nil), so callers that build a Client per operation reuse one
// connection pool, as they did with http.DefaultTransport.
func New(cfg Config, httpClient *http.Client) (inst *Client) {
	if httpClient == nil {
		httpClient = sharedDefaultHTTPClient()
	}
	inst = &Client{cfg: cfg, http: httpClient}
	return
}

// sharedDefaultHTTPClient is the nil-argument client of [New], built once.
var sharedDefaultHTTPClient = sync.OnceValue(func() *http.Client {
	return newDefaultHTTPClient(defaultResponseHeaderTimeout)
})

// newDefaultHTTPClient builds a client that bounds only the wait for response
// headers. No http.Client.Timeout: that one also covers reading the body, so
// it would fail a healthy stream whose consumer is slow.
//
// A process that replaced http.DefaultTransport with something other than an
// *http.Transport — the browser tab's host transport (ADR-0263) — gets that
// transport as is: it is the only way out of that process, and its own
// timeouts are the host's to set.
func newDefaultHTTPClient(headerTimeout time.Duration) *http.Client {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{Transport: http.DefaultTransport}
	}
	tr := base.Clone()
	tr.ResponseHeaderTimeout = headerTimeout
	return &http.Client{Transport: tr}
}

func (inst *Client) injectHeaders(req *http.Request) {
	if inst.cfg.User != "" {
		req.Header.Set("X-ClickHouse-User", inst.cfg.User)
	}
	if inst.cfg.Password != "" {
		req.Header.Set("X-ClickHouse-Key", inst.cfg.Password)
	}
}

// Ping returns nil when the CH server answers HTTP /ping with 200. Tests
// use this for skip-if-unavailable logic so the suite is green without a
// running server.
func (inst *Client) Ping(ctx context.Context) (err error) {
	pingURL := strings.TrimRight(inst.cfg.URL, "/") + "/ping"
	var req *http.Request
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, pingURL, nil)
	if err != nil {
		err = eh.Errorf("chclient ping: build: %w", err)
		return
	}
	inst.injectHeaders(req)
	var resp *http.Response
	resp, err = inst.http.Do(req)
	if err != nil {
		err = eb.Build().Str("url", env.RedactURL(pingURL)).Errorf("chclient ping: do: %w", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		err = eb.Build().Int("status", resp.StatusCode).Errorf("chclient ping: non-200")
		return
	}
	return
}

// Exec POSTs sql to the base URL and discards the response body. Used for
// DDL and any SQL that does not return rows.
//
// # A failure after the status line is discarded with the body
//
// The shared postSQL helper checks the HTTP status, so anything ClickHouse
// rejects before it starts answering — a syntax error, an unknown identifier,
// a permission refusal — comes back as an error carrying the server's own
// diagnostic. That is the common case and it is covered.
//
// What is not covered: ClickHouse can answer 200 and fail part way through
// producing the response, in which case the exception text lands in the body
// this function throws away, and Exec returns nil. The same failure class is
// documented for
// [github.com/stergiotis/boxer/public/keelson/data/storeexec.Executor.QueryArrow],
// where it surfaces instead as an Arrow decode error mid-iteration.
//
// Whether it is reachable for the statements Exec is actually given — DDL and
// other row-less SQL — has not been established, which is why nothing here
// tries to catch it: a check for a failure nobody has reproduced would be a
// permanent cost against a hypothetical. If it needs closing, the pieces
// exist. [github.com/stergiotis/boxer/public/db/clickhouse/chhttp] knows both
// the `X-ClickHouse-Exception-Code` header and the `Code: N. DB::Exception: …`
// body shape, and `wait_end_of_query=1` makes the case impossible at the cost
// of buffering the whole reply server-side.
func (inst *Client) Exec(ctx context.Context, sql string) (err error) {
	return inst.ExecSettings(ctx, sql, nil)
}

// ExecSettings is Exec with ClickHouse settings riding the request URL — the
// channel a client-side setting such as log_comment takes (ADR-0295 §SD3). A
// setting in the statement's own SETTINGS clause wins over one sent here. Nil
// or empty settings behave exactly like Exec.
func (inst *Client) ExecSettings(ctx context.Context, sql string, settings map[string]string) (err error) {
	var body io.ReadCloser
	body, err = inst.postSQL(ctx, sql, nil, settings)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
	return
}

// Query POSTs sql and returns the response body for caller consumption.
// Caller MUST close. Format is whatever the SQL FORMAT clause specifies.
func (inst *Client) Query(ctx context.Context, sql string) (body io.ReadCloser, err error) {
	body, err = inst.postSQL(ctx, sql, nil, nil)
	return
}

// QuerySettings is Query with ClickHouse settings riding the request URL, as
// ExecSettings. Caller MUST close the returned body.
func (inst *Client) QuerySettings(ctx context.Context, sql string, settings map[string]string) (body io.ReadCloser, err error) {
	body, err = inst.postSQL(ctx, sql, nil, settings)
	return
}

// QueryParams is Query with server-side parameter binding: each params entry
// rides the ClickHouse HTTP `param_<name>` URL channel, where the server
// substitutes it into the matching `{<name>:Type}` placeholder in sql. The SQL
// text the client sends stays constant, so values — including user-supplied
// ones — are never concatenated into the statement on the client's side. The
// server does put them in: system.query_log, system.text_log and its log
// file record the statement with the values substituted. For a value that
// must not be kept there (personal data), send it as external data with
// [Client.QueryExternal].
//
// Keys are the bare placeholder names: params["q"] binds `{q:String}`. Values
// are the raw ClickHouse text form for the placeholder's declared type
// (`[1,2,3]` for an Array(UInt64), an unquoted string for a String). A nil or
// empty map behaves exactly like Query.
//
// Caller MUST close the returned body.
func (inst *Client) QueryParams(ctx context.Context, sql string, params map[string]string) (body io.ReadCloser, err error) {
	body, err = inst.postSQL(ctx, sql, params, nil)
	return
}

// QueryParamsSettings is QueryParams with request-level settings, as
// QuerySettings. Caller MUST close the returned body.
func (inst *Client) QueryParamsSettings(ctx context.Context, sql string, params map[string]string, settings map[string]string) (body io.ReadCloser, err error) {
	body, err = inst.postSQL(ctx, sql, params, settings)
	return
}

// ExternalTable is one temporary table of a query, sent as ClickHouse
// external data: its rows in Format (TSV, RowBinary, …) with the columns
// Structure names ("w String, n UInt64"). Name is how the statement refers
// to it; it exists for that one query.
type ExternalTable struct {
	Name      string
	Structure string
	Format    string
	Body      io.Reader
}

// externalNamePattern is a name the server takes as a table name and as the
// prefix of its _format and _structure parameters.
var externalNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// QueryExternal POSTs sql with tables as external data and returns the
// response body. The statement and each table travel as parts of one
// multipart body; each table's structure and format, and the settings, ride
// the URL. The server's query_log, text_log and log file record the
// statement and its settings, not the tables' rows, so a value sent this way
// is not kept there, as [Client.QueryParams]' are.
//
// One way the rows still reach the server's logs: a row that does not parse
// as its declared type is quoted in the server's error, which the server
// logs. TSV needs its values escaped (tab, newline, backslash); a binary
// format such as RowBinary needs none. The error this call returns carries
// the server's code and exception name only, never the excerpt, so the
// caller's logs do not get what the server's were spared.
//
// Caller MUST close the returned body.
func (inst *Client) QueryExternal(ctx context.Context, sql string, tables []ExternalTable, settings map[string]string) (body io.ReadCloser, err error) {
	sql, err = fairlead.Lead(ctx, fairlead.ExitServer, siteQueryExt, sql)
	if err != nil {
		return
	}
	vals := make(url.Values, len(settings)+2*len(tables))
	for k, v := range settings {
		vals.Set(k, v)
	}
	seen := make(map[string]bool, len(tables))
	for _, t := range tables {
		if !externalNamePattern.MatchString(t.Name) || seen[t.Name] {
			err = eb.Build().Str("name", t.Name).Errorf("chclient external: a table name must be an identifier, once")
			return
		}
		seen[t.Name] = true
		for _, key := range []string{t.Name + "_format", t.Name + "_structure", t.Name + "_types"} {
			if vals.Has(key) {
				err = eb.Build().Str("setting", key).Errorf("chclient external: a setting names an external table's parameter")
				return
			}
		}
		vals.Set(t.Name+"_format", t.Format)
		vals.Set(t.Name+"_structure", t.Structure)
	}
	reqURL := inst.cfg.URL
	if len(vals) > 0 {
		sep := "?"
		if strings.Contains(reqURL, "?") {
			sep = "&"
		}
		reqURL += sep + vals.Encode()
	}

	// The body streams: a table's reader is copied as the request goes out.
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		werr := mw.WriteField("query", sql)
		for _, t := range tables {
			if werr != nil {
				break
			}
			var part io.Writer
			if part, werr = mw.CreateFormFile(t.Name, t.Name); werr == nil {
				_, werr = io.Copy(part, t.Body)
			}
		}
		if werr == nil {
			werr = mw.Close()
		}
		_ = pw.CloseWithError(werr)
	}()
	var req *http.Request
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, reqURL, pr)
	if err != nil {
		_ = pr.CloseWithError(err)
		err = eh.Errorf("chclient external: build: %w", err)
		return
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	inst.injectHeaders(req)
	var resp *http.Response
	resp, err = inst.http.Do(req)
	_ = pr.Close()
	if err != nil {
		err = eb.Build().Str("url", env.RedactURL(inst.cfg.URL)).Errorf("chclient external: do: %w", err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		code := exceptionCode(resp.Header.Get("X-ClickHouse-Exception-Code"), bodyBytes)
		err = eb.Build().Int("status", resp.StatusCode).Str("response", code).Errorf("chclient external: non-200: %s", code) //boxer:lint disable=CS013 reason="a consumer that shows Error() to a person needs the server's code in it; it is the code and exception name only, never the body, which may quote the external data"
		return
	}
	body = resp.Body
	return
}

var (
	exceptionCodePattern = regexp.MustCompile(`Code: (\d+)`)
	// The name is the parenthesised word the server puts right before
	// "(version …)"; one earlier in the body may be the data's own text.
	exceptionNamePattern = regexp.MustCompile(`\(([A-Z][A-Z0-9_]+)\) \(version `)
)

// exceptionCode is a ClickHouse error reduced to its code and exception name
// ("Code: 27 (CANNOT_PARSE_INPUT_ASSERTION_FAILED)"): what an error with
// external data may carry without quoting the data. header is the
// X-ClickHouse-Exception-Code the server sends beside the body.
func exceptionCode(header string, body []byte) (s string) {
	code := header
	if code == "" {
		if m := exceptionCodePattern.FindSubmatch(body); m != nil {
			code = string(m[1])
		}
	}
	if code == "" {
		return "the server refused the query; its message is withheld, as it may quote the external data"
	}
	s = "Code: " + code
	if all := exceptionNamePattern.FindAllSubmatch(body, -1); len(all) > 0 {
		s += " (" + string(all[len(all)-1][1]) + ")"
	}
	return
}

// ArrowInsertTarget is "{table} (`col`, …)": the table an Arrow insert
// names, followed by the columns of schema, so the server matches the
// batch's columns by name and refuses one the table lacks. Without the list
// it inserts the columns the table has and drops the others without an
// error, which loses a newer build's columns on an older table (ADR-0387).
// A table column the list leaves out takes its default, as before.
func ArrowInsertTarget(table string, schema *arrow.Schema) string {
	var b strings.Builder
	b.WriteString(table)
	b.WriteString(" (")
	for i, f := range schema.Fields() {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('`')
		b.WriteString(strings.NewReplacer("\\", "\\\\", "`", "\\`").Replace(f.Name))
		b.WriteByte('`')
	}
	b.WriteByte(')')
	return b.String()
}

// InsertArrow POSTs Arrow IPC records to INSERT INTO {table} ({columns})
// FORMAT Arrow, the columns being the records' own ([ArrowInsertTarget]).
// The records slice may be empty (no-op). Caller is responsible for
// releasing the records after the call returns.
func (inst *Client) InsertArrow(ctx context.Context, table string, records []arrow.RecordBatch) (err error) {
	return inst.InsertArrowSettings(ctx, table, records, nil)
}

// InsertArrowSettings is InsertArrow with ClickHouse settings riding the
// request URL, as ExecSettings.
func (inst *Client) InsertArrowSettings(ctx context.Context, table string, records []arrow.RecordBatch, settings map[string]string) (err error) {
	if len(records) == 0 {
		return
	}
	buf := &bytes.Buffer{}
	var w *ipc.FileWriter
	w, err = ipc.NewFileWriter(buf, ipc.WithSchema(records[0].Schema()))
	if err != nil {
		err = eh.Errorf("chclient insertArrow: writer: %w", err)
		return
	}
	for _, rec := range records {
		err = w.Write(rec)
		if err != nil {
			err = eh.Errorf("chclient insertArrow: write record: %w", err)
			return
		}
	}
	err = w.Close()
	if err != nil {
		err = eh.Errorf("chclient insertArrow: close writer: %w", err)
		return
	}
	var insertSQL string
	insertSQL, err = fairlead.Lead(ctx, fairlead.ExitServer, siteInsertArrow, "INSERT INTO "+ArrowInsertTarget(table, records[0].Schema())+" FORMAT Arrow")
	if err != nil {
		return
	}
	fullURL := withSettings(inst.queryURL(insertSQL), settings)
	var req *http.Request
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, fullURL, buf)
	if err != nil {
		err = eh.Errorf("chclient insertArrow: build: %w", err)
		return
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	inst.injectHeaders(req)
	var resp *http.Response
	resp, err = inst.http.Do(req)
	if err != nil {
		// cfg.URL, not fullURL: the latter carries the settings, and a stamp
		// names a principal that has no place in a log line.
		err = eb.Build().Str("url", env.RedactURL(inst.cfg.URL)).Str("table", table).Errorf("chclient insertArrow: do: %w", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		log.Warn().Str("body", string(bodyBytes)).Int("status", resp.StatusCode).
			Str("table", table).Msg("chclient insertArrow: non-200")
		err = eb.Build().Int("status", resp.StatusCode).Str("response", string(bodyBytes)).
			Errorf("chclient insertArrow: failed")
		return
	}
	return
}

// StreamOptions shape a streamed query or insert.
type StreamOptions struct {
	// QueryId names the query on the server, so another connection can find
	// it in system.processes while it runs.
	QueryId string
	// AcceptEncoding asks the server to compress the response ("zstd",
	// "gzip"). The body is returned as sent, still compressed; the encoding
	// the server actually applied is returned beside it.
	AcceptEncoding string
	// ContentEncoding declares the compression of an insert's body.
	ContentEncoding string
}

func (inst *Client) streamURL(sql string, opts StreamOptions, compressResponse bool) (u string) {
	vals := make(url.Values, 3)
	if sql != "" {
		vals.Set("query", sql)
	}
	if opts.QueryId != "" {
		vals.Set("query_id", opts.QueryId)
	}
	if compressResponse {
		vals.Set("enable_http_compression", "1")
	}
	sep := "?"
	if strings.Contains(inst.cfg.URL, "?") {
		sep = "&"
	}
	return inst.cfg.URL + sep + vals.Encode()
}

func (inst *Client) doStream(req *http.Request) (resp *http.Response, err error) {
	inst.injectHeaders(req)
	resp, err = inst.http.Do(req)
	if err != nil {
		err = eb.Build().Str("url", env.RedactURL(inst.cfg.URL)).Errorf("chclient stream: do: %w", err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		err = eb.Build().Int("status", resp.StatusCode).Str("response", string(bodyBytes)).Errorf("chclient stream: non-200: %s", truncateForMessage(bodyBytes)) //boxer:lint disable=CS013 reason="the excerpt is deliberately truncated for the message; the response field keeps it whole"
		resp = nil
	}
	return
}

// QueryStream runs sql and returns its response body undecoded, with the
// Content-Encoding the server applied. A compressed body stays compressed, so
// a copy between two servers can relay it byte for byte (ADR-0259 §SD5,
// §SD6). A server error that begins after the body has started arrives inside
// the body, as ClickHouse's HTTP interface sends it; a consumer that parses
// the stream sees it as corrupt data. Caller MUST close the body.
func (inst *Client) QueryStream(ctx context.Context, sql string, opts StreamOptions) (body io.ReadCloser, contentEncoding string, err error) {
	sql, err = fairlead.Lead(ctx, fairlead.ExitServer, siteQueryStream, sql)
	if err != nil {
		return
	}
	var req *http.Request
	// The statement is the request body: a long one (a repair's leaf list)
	// would otherwise ride the URL.
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, inst.streamURL("", opts, opts.AcceptEncoding != ""), strings.NewReader(sql))
	if err != nil {
		err = eh.Errorf("chclient queryStream: build: %w", err)
		return
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if opts.AcceptEncoding != "" {
		// Set by hand, so the transport neither adds gzip nor decodes.
		req.Header.Set("Accept-Encoding", opts.AcceptEncoding)
	}
	var resp *http.Response
	resp, err = inst.doStream(req)
	if err != nil {
		return
	}
	return resp.Body, resp.Header.Get("Content-Encoding"), nil
}

// InsertStream POSTs body as the data of insertSQL, an `INSERT … FORMAT <fmt>`
// statement, without buffering it: the statement rides the URL and the rows
// stream from the reader. A copy between two servers pipes one server's
// QueryStream body straight into another's InsertStream, and the bytes are
// never decoded (ADR-0259 §SD5).
func (inst *Client) InsertStream(ctx context.Context, insertSQL string, body io.Reader, opts StreamOptions) (err error) {
	insertSQL, err = fairlead.Lead(ctx, fairlead.ExitServer, siteInsertStream, insertSQL)
	if err != nil {
		return
	}
	var req *http.Request
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, inst.streamURL(insertSQL, opts, false), body)
	if err != nil {
		err = eh.Errorf("chclient insertStream: build: %w", err)
		return
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if opts.ContentEncoding != "" {
		req.Header.Set("Content-Encoding", opts.ContentEncoding)
	}
	var resp *http.Response
	resp, err = inst.doStream(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return
}

func (inst *Client) queryURL(queryParam string) (u string) {
	base := inst.cfg.URL
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	u = base + sep + "query=" + url.QueryEscape(queryParam)
	return
}

// paramsURL appends the `param_<name>` query fields the ClickHouse HTTP
// interface reads server-side bindings from. An empty params map leaves the
// configured URL untouched, so the no-parameter path allocates nothing.
func (inst *Client) paramsURL(params map[string]string) (u string) {
	u = inst.cfg.URL
	if len(params) == 0 {
		return
	}
	vals := make(url.Values, len(params))
	for k, v := range params {
		vals.Set("param_"+k, v)
	}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	u += sep + vals.Encode()
	return
}

// withSettings appends settings to u as URL query fields, the channel the
// ClickHouse HTTP interface reads request-level settings from. Empty settings
// leave u untouched.
func withSettings(u string, settings map[string]string) string {
	if len(settings) == 0 {
		return u
	}
	vals := make(url.Values, len(settings))
	for k, v := range settings {
		vals.Set(k, v)
	}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + vals.Encode()
}

func (inst *Client) postSQL(ctx context.Context, sql string, params map[string]string, settings map[string]string) (body io.ReadCloser, err error) {
	sql, err = fairlead.Lead(ctx, fairlead.ExitServer, sitePost, sql)
	if err != nil {
		return
	}
	reqURL := withSettings(inst.paramsURL(params), settings)
	var req *http.Request
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, reqURL, strings.NewReader(sql))
	if err != nil {
		err = eh.Errorf("chclient post: build: %w", err)
		return
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	inst.injectHeaders(req)
	var resp *http.Response
	resp, err = inst.http.Do(req)
	if err != nil {
		// cfg.URL, not reqURL: the latter carries the bound parameter values,
		// which are caller data (search terms, ids) and must not land in logs.
		err = eb.Build().Str("url", env.RedactURL(inst.cfg.URL)).Errorf("chclient post: do: %w", err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		// The body carries ClickHouse's own diagnostic ("Code: 47. Unknown
		// expression identifier …"), which names the offending column or
		// placeholder. It goes into the message, not only the structured
		// field, because consumers that surface errors to a human — a GUI
		// panel, a CLI — render Error() and would otherwise show a bare
		// "non-200" with the one useful sentence stripped out. Truncated in
		// the message; the field keeps it whole for the log sink.
		err = eb.Build().Int("status", resp.StatusCode).Str("response", string(bodyBytes)).Errorf("chclient post: non-200: %s", truncateForMessage(bodyBytes)) //boxer:lint disable=CS013 reason="the excerpt is deliberately truncated for the message; the response field keeps it whole"
		return
	}
	body = resp.Body
	return
}

// maxMessageBody bounds how much of a ClickHouse error body is inlined into an
// error message. Long enough for the "Code: N. Name: detail" prefix that
// carries the diagnosis, short enough not to flood a log line or a GUI label.
const maxMessageBody = 400

func truncateForMessage(body []byte) (s string) {
	s = strings.TrimSpace(string(body))
	if len(s) > maxMessageBody {
		s = s[:maxMessageBody] + "…"
	}
	return
}
