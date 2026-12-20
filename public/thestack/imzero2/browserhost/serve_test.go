package browserhost

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// startServe runs Serve on a temporary bundle and returns its base URL, the
// ClickHouse stand-in's request log, and a channel that closes when Serve
// returns.
func startServe(t *testing.T, exitOnReport bool) (base string, chSeen *[]string, done <-chan error) {
	t.Helper()
	return startServeWith(t, exitOnReport, nil)
}

// startServeWith is startServe with embedded assets beside the bundle.
func startServeWith(t *testing.T, exitOnReport bool, assets map[string][]byte) (base string, chSeen *[]string, done <-chan error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>tab</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "m.wasm"), []byte{0, 'a', 's', 'm'}, 0o644); err != nil {
		t.Fatal(err)
	}
	seen := []string{}
	ch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" host="+r.Host+" body="+string(b))
		_, _ = io.WriteString(w, "2\n")
	}))
	t.Cleanup(ch.Close)
	addrCh := make(chan net.Addr, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, ServeConfig{
			Dir:          dir,
			Listen:       "127.0.0.1:0",
			ChURL:        ch.URL + "/",
			ExitOnReport: exitOnReport,
			OnListen:     func(a net.Addr) { addrCh <- a },
			Assets:       assets,
		}, zerolog.Nop())
	}()
	select {
	case a := <-addrCh:
		base = "http://" + a.String()
	case err := <-errCh:
		t.Fatalf("serve returned before listening: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not listen")
	}
	return base, &seen, errCh
}

func get(t *testing.T, url string) (status int, ctype string, body string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec // test URL
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
}

func TestServeFilesAndTypes(t *testing.T) {
	base, _, _ := startServe(t, false)
	status, ctype, body := get(t, base+"/index.html?worker=x")
	if status != http.StatusOK || !strings.HasPrefix(ctype, "text/html") || !strings.Contains(body, "tab") {
		t.Fatalf("index: %d %q %q", status, ctype, body)
	}
	status, ctype, _ = get(t, base+"/m.wasm")
	if status != http.StatusOK || ctype != "application/wasm" {
		t.Fatalf("wasm: %d %q", status, ctype)
	}
	status, _, _ = get(t, base+"/missing.mjs")
	if status != http.StatusNotFound {
		t.Fatalf("missing: %d", status)
	}
}

// An embedded asset fills in a file the bundle lacks, with the type its name
// implies; a file the bundle has wins over the asset of the same name.
func TestServeAssetsFillInWhatTheBundleLacks(t *testing.T) {
	base, _, _ := startServeWith(t, false, map[string][]byte{
		"worker.mjs": []byte("// embedded worker"),
		"index.html": []byte("<!doctype html><title>embedded</title>"),
	})
	status, ctype, body := get(t, base+"/worker.mjs?app=x")
	if status != http.StatusOK || ctype != "text/javascript" || body != "// embedded worker" {
		t.Fatalf("worker: %d %q %q", status, ctype, body)
	}
	_, _, body = get(t, base+"/index.html?worker=x")
	if !strings.Contains(body, "<title>tab</title>") {
		t.Fatalf("the bundle's page should win over the embedded one: %q", body)
	}
	status, _, _ = get(t, base+"/bridge.mjs")
	if status != http.StatusNotFound {
		t.Fatalf("neither bundle nor assets have it: %d", status)
	}
}

func TestServeProxiesClickHouseSameOrigin(t *testing.T) {
	base, seen, _ := startServe(t, false)
	resp, err := http.Post(base+"/ch/?query=SELECT+1%2B1", "text/plain", strings.NewReader("")) //nolint:gosec // test URL
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(b) != "2\n" {
		t.Fatalf("proxy: %d %q", resp.StatusCode, b)
	}
	if len(*seen) != 1 || !strings.HasPrefix((*seen)[0], "POST /?query=SELECT+1%2B1 host=127.0.0.1") {
		t.Fatalf("upstream saw %v", *seen)
	}
	status, _, _ := get(t, base+"/ch/ping")
	if status != http.StatusOK || !strings.HasPrefix((*seen)[1], "GET /ping ") {
		t.Fatalf("path: %d %v", status, *seen)
	}
}

func TestServeReportEndsWhenAsked(t *testing.T) {
	base, _, done := startServe(t, true)
	resp, err := http.Post(base+"/log", "text/plain", strings.NewReader("a line")) //nolint:gosec // test URL
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("log: %v %v", err, resp)
	}
	_ = resp.Body.Close()
	resp, err = http.Post(base+"/report", "text/plain", strings.NewReader("ARM {}")) //nolint:gosec // test URL
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("report: %v %v", err, resp)
	}
	_ = resp.Body.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not end after the report")
	}
}

// Every response carries nosniff and a policy; the page's names its inline
// blocks by digest and refuses framing by another site.
func TestServeSendsSecurityHeaders(t *testing.T) {
	page := []byte("<!doctype html><style>b{}</style><script>let a=1;</script><script src=\"x.js\"></script>")
	base, _, _ := startServeWith(t, false, map[string][]byte{"page.html": page})
	resp, err := http.Get(base + "/page.html")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"frame-ancestors 'self'", "worker-src 'self'", "'wasm-unsafe-eval'", cspHash([]byte("let a=1;")), cspHash([]byte("b{}"))} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy lacks %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") {
		t.Errorf("policy allows inline code: %s", csp)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("nosniff missing: %q", got)
	}
	resp, err = http.Get(base + "/m.wasm")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Security-Policy") == "" {
		t.Errorf("a file lacks the headers: %v", resp.Header)
	}
}

func TestInlineHashesSkipsDataScripts(t *testing.T) {
	page := []byte(`<!doctype html>
<script type="text/plain" id="imzero2-worker">not-executed</script>
<script type="application/octet-stream" data-imzero2-file="a.wasm">AAAA</script>
<script type="application/json">{"a":1}</script>
<script>run1();</script>
<script type="text/javascript">run2();</script>
<script type="module">run3();</script>
<script type="importmap">{"imports":{}}</script>
<script type="text/jscript">run4();</script>
<script src="ext.js">ignored</script>`)
	scripts, _ := inlineHashes(page)
	for _, want := range []string{cspHash([]byte("run1();")), cspHash([]byte("run2();")), cspHash([]byte("run3();")), cspHash([]byte(`{"imports":{}}`)), cspHash([]byte("run4();"))} {
		if !strings.Contains(scripts, want) {
			t.Errorf("missing executable script hash %s in %s", want, scripts)
		}
	}
	for _, reject := range []string{cspHash([]byte("not-executed")), cspHash([]byte("AAAA")), cspHash([]byte(`{"a":1}`)), cspHash([]byte("ignored"))} {
		if strings.Contains(scripts, reject) {
			t.Errorf("non-executable script hash %s leaked into CSP %s", reject, scripts)
		}
	}
}

func TestDirPageSubdirAndHTM(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	idx := []byte("<script>sub();</script>")
	if err := os.WriteFile(filepath.Join(sub, "index.html"), idx, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := dirPage(dir, "/sub/"); string(got) != string(idx) {
		t.Fatalf("dirPage(/sub/) = %q, want %q", got, idx)
	}
	htm := []byte("<script>h();</script>")
	if err := os.WriteFile(filepath.Join(dir, "page.HTM"), htm, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := dirPage(dir, "/page.HTM"); string(got) != string(htm) {
		t.Fatalf("dirPage(/page.HTM) = %q, want %q", got, htm)
	}
}
