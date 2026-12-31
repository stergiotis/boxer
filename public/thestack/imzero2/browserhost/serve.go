package browserhost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/net/loopback"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ServeConfig is what Serve needs: the bundle directory, where to listen,
// and where the page's data plane goes.
type ServeConfig struct {
	// Dir is the bundle build_tab_bundle.sh wrote.
	Dir string
	// Listen is the bind address; a port of 0 picks one, and Serve prints
	// the chosen address as `PORT <n>` on stdout either way, which is how
	// the trial's measurement script finds it. The server has no
	// authentication and proxies /ch/ to ClickHouse, so whoever reaches a
	// non-loopback address reaches that endpoint: a reverse proxy in front
	// is what decides who does.
	Listen string
	// ChURL is the ClickHouse HTTP endpoint that `/ch/` proxies to, so the
	// page's data plane stays same-origin (ADR-0077 SD9).
	ChURL string
	// ExitOnReport makes a POST to /report — the trial's browser arms
	// posting their result — end the server after printing the body;
	// off, the body is printed and serving continues.
	ExitOnReport bool
	// OnListen, when set, is told the bound address before the first
	// request is served (tests; a caller that asked for port 0).
	OnListen func(addr net.Addr)
	// Assets are files served by name when Dir lacks them — the page,
	// worker and shim a binary embeds (ADR-0278 SD3). A file in
	// Dir wins, so a harness that brings its own page keeps it.
	Assets map[string][]byte
}

// Serve serves a tab bundle: the directory's files with no caching, `/ch/`
// proxied to ClickHouse, `POST /log` (the worker forwarding the module's
// stderr under log=1) to the logger, and `POST /report` to stdout. It is a
// development server — no auth, no TLS, no rate limit — for the shape a
// static host plus a same-origin proxy would take in a deployment. Returns
// when ctx ends or, with ExitOnReport, after the first report.
func Serve(ctx context.Context, cfg ServeConfig, logger zerolog.Logger) (err error) {
	if cfg.Dir == "" {
		return eh.Errorf("browserhost: serve: no directory")
	}
	target, err := url.Parse(cfg.ChURL)
	if err != nil || target.Host == "" {
		return eb.Build().Str("chURL", env.RedactURL(cfg.ChURL)).Errorf("browserhost: serve: ClickHouse endpoint is not an absolute URL")
	}
	ln, err := loopback.Gate{Name: "imzero2tab serve"}.Listen(ctx, cfg.Listen)
	if err != nil {
		return
	}
	reported := make(chan struct{}, 1)

	// /ch/<rest> → ChURL's path joined with <rest>; the query string and
	// the body pass through, the Host header becomes the endpoint's.
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			rest := strings.TrimPrefix(pr.In.URL.Path, "/ch")
			if rest == "" {
				rest = "/"
			}
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.URL.Path = strings.TrimSuffix(target.Path, "/") + rest
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
		},
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, e error) {
		http.Error(w, "proxy: "+e.Error(), http.StatusBadGateway)
	}

	files := http.FileServer(http.Dir(cfg.Dir))
	mux := http.NewServeMux()
	mux.HandleFunc("/ch/", func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header(), nil)
		proxy.ServeHTTP(w, r)
	})
	mux.HandleFunc("/ch", func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w.Header(), nil)
		proxy.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /log", func(w http.ResponseWriter, r *http.Request) {
		b, readErr := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if readErr != nil {
			http.Error(w, "read log: "+readErr.Error(), http.StatusBadRequest)
			return
		}
		logger.Info().Str("module", strings.TrimSpace(string(b))).Msg("tab")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /report", func(w http.ResponseWriter, r *http.Request) {
		b, readErr := io.ReadAll(io.LimitReader(r.Body, 16<<20))
		if readErr != nil {
			http.Error(w, "read report: "+readErr.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		fmt.Fprintln(os.Stdout, strings.TrimSpace(string(b)))
		if cfg.ExitOnReport {
			select {
			case reported <- struct{}{}:
			default:
			}
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		logger.Debug().Str("method", r.Method).Str("url", env.RedactURL(r.URL.String())).Msg("tab: request")
		w.Header().Set("Cache-Control", "no-store")
		// The viewer page is opened as /index.html?worker=…; the file
		// server would answer that with a redirect to "/", which a page
		// keeps working through but need not.
		if r.URL.Path == "/index.html" {
			r.URL.Path = "/"
		}
		switch path.Ext(r.URL.Path) {
		case ".wasm":
			w.Header().Set("Content-Type", "application/wasm")
		case ".mjs", ".js":
			w.Header().Set("Content-Type", "text/javascript")
		}
		if name, b, ok := assetFor(cfg, r.URL.Path); ok {
			setSecurityHeaders(w.Header(), pageBytes(name, b))
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
			return
		}
		setSecurityHeaders(w.Header(), dirPage(cfg.Dir, r.URL.Path))
		files.ServeHTTP(w, r)
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(os.Stdout, "PORT %d\n", ln.Addr().(*net.TCPAddr).Port)
	if cfg.OnListen != nil {
		cfg.OnListen(ln.Addr())
	}
	logger.Info().Str("addr", ln.Addr().String()).Str("dir", cfg.Dir).Str("clickhouse", env.RedactURL(cfg.ChURL)).Msg("tab: serving")
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err = <-done:
	case <-ctx.Done():
	case <-reported:
	}
	// ctx may have ended, which is why the server stops: the shutdown keeps
	// its values and gets a wait of its own.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return
}

func isHTMLName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".html" || ext == ".htm"
}

// pageBytes is b when name is an HTML document, nil otherwise: the policy
// names a page's inline blocks by digest.
func pageBytes(name string, b []byte) (page []byte) {
	if isHTMLName(name) {
		page = b
	}
	return
}

// dirPage reads the HTML document a request names from the bundle
// directory ("/" or a directory path names its index.html), nil when it names none.
func dirPage(dir string, urlPath string) (page []byte) {
	name := strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	if name == "" {
		name = "index.html"
	}
	full := filepath.Join(dir, filepath.FromSlash(name))
	if st, err := os.Stat(full); err == nil && st.IsDir() {
		name = path.Join(name, "index.html")
		full = filepath.Join(dir, filepath.FromSlash(name))
	}
	if !isHTMLName(name) {
		return
	}
	b, err := os.ReadFile(full)
	if err == nil {
		page = b
	}
	return
}

// assetFor returns the embedded asset a request names when the bundle
// directory has no file of that name; "/" names the page.
func assetFor(cfg ServeConfig, urlPath string) (name string, b []byte, ok bool) {
	name = strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	if name == "" {
		name = "index.html"
	}
	if b, ok = cfg.Assets[name]; !ok {
		return
	}
	if _, err := os.Stat(filepath.Join(cfg.Dir, filepath.FromSlash(name))); err == nil {
		return "", nil, false
	}
	return
}
