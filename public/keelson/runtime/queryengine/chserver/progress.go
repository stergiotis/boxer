//go:build !(js || wasip1)

package chserver

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/runstream"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// progress.go is ADR-0115 plane A: live query progress from ClickHouse's
// in-band HTTP progress headers. With `send_progress_in_http_headers=1` the
// server streams `X-ClickHouse-Progress: {...}` lines INSIDE the still-open
// response-header block, one every `http_headers_progress_interval_ms`, and
// only then finishes the block and starts the body. Go's net/http delivers
// headers as one completed block, so the stock client would surface every
// tick at once — after the query finished. This transport reads the header
// section line by line off the raw connection, firing the sink per progress
// line while the query still runs, then hands the remaining stream to the
// caller as an ordinary *http.Response.
//
// Because the ticks land during the header block, they arrive BEFORE the
// result stream exists. That is why [queryengine.Request.OnProgress] is a
// callback rather than a progress frame: a frame could only be yielded once
// the headers had completed, by which time the one thing it had — being
// live — is gone. Frames are how a party that is not the connection holder
// sees progress, and that is the observation role's job.
//
// Scope: plain http:// endpoints. Anything else keeps the stock client and
// degrades to completion-time delivery; progress is transient glass state,
// so degradation loses nothing durable.

const (
	// progressDialTimeout bounds the TCP connect; established connections
	// are governed by the caller's ctx.
	progressDialTimeout = 5 * time.Second
	// progressMaxHeaderBytes caps the incrementally-read header section —
	// the same order as net/http's default — so a misbehaving server cannot
	// grow the buffer unboundedly.
	progressMaxHeaderBytes = 1 << 20
)

// progressHeaderKey is X-ClickHouse-Progress in the canonical form
// textproto normalises header keys to.
var progressHeaderKey = textproto.CanonicalMIMEHeaderKey("X-ClickHouse-Progress")

// newProgressClient returns an *http.Client whose transport surfaces
// in-band progress headers live, or nil when rawURL is not a plain http://
// endpoint (the caller then keeps its stock client).
func newProgressClient(rawURL string, onProgress func(p runstream.Progress)) (client *http.Client) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return
	}
	client = &http.Client{Transport: &progressTransport{onProgress: onProgress}}
	return
}

// progressTransport is the incremental-header RoundTripper. One request per
// connection (it writes `Connection: close`): a fresh client is built per
// run, and queries are heavyweight enough that keep-alive would buy noise,
// not latency.
type progressTransport struct {
	onProgress func(p runstream.Progress)
}

func (inst *progressTransport) RoundTrip(req *http.Request) (resp *http.Response, err error) {
	host := req.URL.Host
	if req.URL.Port() == "" {
		host = net.JoinHostPort(host, "80")
	}
	dialer := net.Dialer{Timeout: progressDialTimeout}
	conn, err := dialer.DialContext(req.Context(), "tcp", host)
	if err != nil {
		err = eb.Build().Str("host", host).Errorf("chserver: progress transport: dial: %w", err)
		return
	}
	// The ctx watcher closes the connection on cancellation — mid-header or
	// mid-body — which fails the blocking read; done retires it when the
	// body is closed.
	done := make(chan struct{})
	go func() {
		select {
		case <-req.Context().Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	var closeOnce sync.Once
	closeAll := func() {
		closeOnce.Do(func() {
			_ = conn.Close()
			close(done)
		})
	}

	err = writeRequest(conn, req)
	if err != nil {
		closeAll()
		err = eh.Errorf("chserver: progress transport: write request: %w", err)
		return
	}

	br := bufio.NewReader(conn)
	statusCode, status, header, err := readHeaderStreaming(br, inst.onProgress)
	if err != nil {
		closeAll()
		if ctxErr := req.Context().Err(); ctxErr != nil {
			err = ctxErr
		} else {
			err = eh.Errorf("chserver: progress transport: read response: %w", err)
		}
		return
	}

	// Hand the remaining stream over as the body: we already own the
	// framing, so decode it here and present a plain reader. The header
	// keeps X-ClickHouse-Summary and friends; Transfer-Encoding is consumed
	// by the decode and dropped.
	var bodyReader io.Reader
	switch {
	case strings.EqualFold(header.Get("Transfer-Encoding"), "chunked"):
		header.Del("Transfer-Encoding")
		bodyReader = httputil.NewChunkedReader(br)
	case header.Get("Content-Length") != "":
		n, pErr := strconv.ParseInt(header.Get("Content-Length"), 10, 64)
		if pErr != nil {
			closeAll()
			err = eb.Build().Str("contentLength", header.Get("Content-Length")).Errorf("chserver: progress transport: bad content-length")
			return
		}
		bodyReader = io.LimitReader(br, n)
	default:
		// Connection: close semantics — the body runs to EOF.
		bodyReader = br
	}
	resp = &http.Response{
		Status:        status,
		StatusCode:    statusCode,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          &connBody{r: bodyReader, close: closeAll},
		ContentLength: -1,
		Request:       req,
	}
	return
}

// writeRequest emits the HTTP/1.1 request by hand: request line, Host, the
// caller's headers, framing, and the (small — it is SQL text) body.
func writeRequest(w io.Writer, req *http.Request) (err error) {
	if hasCRLF(req.Method) || hasCRLF(req.URL.RequestURI()) || hasCRLF(req.URL.Host) {
		return eh.Errorf("request line or host contains CR/LF")
	}
	var body []byte
	if req.Body != nil {
		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", req.Method, req.URL.RequestURI())
	fmt.Fprintf(&b, "Host: %s\r\n", req.URL.Host)
	for k, vs := range req.Header {
		if hasCRLF(k) {
			return eh.Errorf("request header name contains CR/LF")
		}
		for _, v := range vs {
			if hasCRLF(v) {
				return eh.Errorf("request header value contains CR/LF")
			}
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n", len(body))
	b.WriteString("Connection: close\r\n\r\n")
	if _, err = io.WriteString(w, b.String()); err != nil {
		return
	}
	_, err = w.Write(body)
	return
}

func hasCRLF(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

// readHeaderStreaming parses the status line, then consumes header lines one
// at a time as the server emits them, firing onProgress for each
// X-ClickHouse-Progress value — this mid-block delivery is the entire point
// of the hand-rolled transport.
func readHeaderStreaming(br *bufio.Reader, onProgress func(p runstream.Progress)) (statusCode int, status string, header http.Header, err error) {
	remaining := progressMaxHeaderBytes
	statusLine, n, err := readHeaderLine(br, remaining)
	if err != nil {
		return
	}
	remaining -= n
	proto, rest, ok := strings.Cut(statusLine, " ")
	if !ok || !strings.HasPrefix(proto, "HTTP/1.") {
		err = eb.Build().Str("statusLine", statusLine).Errorf("malformed status line")
		return
	}
	codeStr, _, _ := strings.Cut(rest, " ")
	statusCode, err = strconv.Atoi(codeStr)
	if err != nil {
		err = eb.Build().Str("statusLine", statusLine).Errorf("malformed status code in the status line")
		return
	}
	status = rest

	header = make(http.Header, 16)
	for {
		var line string
		var lineBytes int
		line, lineBytes, err = readHeaderLine(br, remaining)
		if err != nil {
			return
		}
		remaining -= lineBytes
		if line == "" {
			return
		}
		key, value, found := strings.Cut(line, ":")
		if !found {
			err = eb.Build().Str("line", line).Errorf("malformed header line")
			return
		}
		key = textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if key == progressHeaderKey {
			if onProgress != nil {
				onProgress(ParseSummary(value).Progress())
			}
			continue // ticks are consumed, not accumulated into the header map
		}
		header.Add(key, value)
	}
}

// readHeaderLine reads one CRLF-terminated line without reading more than limit
// bytes, preventing unbounded memory allocation on a peer that omits '\n'.
func readHeaderLine(br *bufio.Reader, limit int) (line string, consumed int, err error) {
	var buf []byte
	for {
		frag, sliceErr := br.ReadSlice('\n')
		consumed += len(frag)
		if consumed > limit {
			return "", consumed, eb.Build().Int("progressMaxHeaderBytes", progressMaxHeaderBytes).Errorf("response header section exceeds its byte budget")
		}
		buf = append(buf, frag...)
		if sliceErr == nil {
			return strings.TrimRight(string(buf), "\r\n"), consumed, nil
		}
		if sliceErr != bufio.ErrBufferFull {
			return "", consumed, sliceErr
		}
	}
}

// connBody is the response body: the decoded stream plus the one Close that
// tears the connection and its ctx watcher down.
type connBody struct {
	r     io.Reader
	close func()
}

func (inst *connBody) Read(p []byte) (n int, err error) {
	n, err = inst.r.Read(p)
	return
}

func (inst *connBody) Close() (err error) {
	inst.close()
	return
}
