package browserhost

import (
	"crypto/sha256" //boxer:lint disable=CS009 reason="a CSP source hash is SHA-256, -384 or -512 by specification"
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"
)

// The policy of a tab's page (ADR-0391). Serve sends it as a header on every
// response it answers itself; a single-file tab, which no server answers
// for, carries it in a meta element. The page has inline script and style,
// so the policy names each inline block by its digest rather than allowing
// inline code; a worker's context takes the policy of the worker script's
// own response, and a worker started from a blob that of the document that
// started it.
//
// Served, with an origin of its own:
//
//   - script-src: this origin, the inline blocks of the page served, and
//     'wasm-unsafe-eval' to compile the two modules;
//   - worker-src: this origin only, so a link cannot start a worker from a
//     data: URL;
//   - connect-src: this origin, and https for an app that fetches map tiles;
//   - frame-ancestors: this origin only, so the page cannot be framed by
//     another site;
//   - X-Content-Type-Options: nosniff, so a file is never run as a type it
//     was not served as.
//
// Carried in the page, with no origin (pageOrigin false), where it differs:
//
//   - nothing is allowed by origin, since there is none;
//   - worker-src: blob: only, which is the worker built from the document;
//   - connect-src: https, and http on the loopback names, where an app's
//     default ClickHouse endpoint is — there is no /ch/ proxy to reach it
//     through;
//   - frame-ancestors cannot be set from a meta element and is left out.
func pagePolicy(scripts string, styles string, pageOrigin bool) (csp string) {
	self, fallback, worker, connect, framed := "'self' ", "'self'", "'self'", "'self' https:", "; frame-ancestors 'self'"
	if !pageOrigin {
		self, fallback, worker, connect, framed = "", "'none'", "blob:", "https: http://localhost:* http://127.0.0.1:*", ""
	}
	styleSrc := strings.TrimSpace(self + strings.TrimSpace(styles))
	if styleSrc == "" {
		styleSrc = "'none'"
	}
	fontSrc := ""
	if pageOrigin {
		fontSrc = " font-src 'self';"
	}
	return "default-src " + fallback + "; script-src " + self + "'wasm-unsafe-eval'" + scripts + "; style-src " + styleSrc + "; " +
		"img-src " + self + "data: blob: https:;" + fontSrc + " connect-src " + connect + "; worker-src " + worker + "; " +
		"object-src 'none'; base-uri 'none'; form-action 'none'" + framed
}

var (
	inlineScript = regexp.MustCompile(`(?is)<script(\s[^>]*)?>(.*?)</script>`)
	inlineStyle  = regexp.MustCompile(`(?is)<style(\s[^>]*)?>(.*?)</style>`)
	srcAttr      = regexp.MustCompile(`(?i)\ssrc\s*=`)
	typeAttr     = regexp.MustCompile(`(?i)\stype\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

func isExecutableScriptAttrs(attrs []byte) bool {
	if srcAttr.Match(attrs) {
		return false
	}
	m := typeAttr.FindSubmatch(attrs)
	if m == nil {
		return true
	}
	var raw []byte
	for _, g := range m[1:] {
		if len(g) > 0 {
			raw = g
			break
		}
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(string(raw), ";")[0]))
	switch mime {
	case "", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript", "module":
		return true
	default:
		return false
	}
}

// contentSecurityPolicy is the policy for a response whose body is page (an
// HTML document, nil for any other response).
func contentSecurityPolicy(page []byte) (csp string) {
	scripts, styles := inlineHashes(page)
	return pagePolicy(scripts, styles, true)
}

// inlineHashes are the source hashes of page's inline script and style
// blocks, each with a leading space.
func inlineHashes(page []byte) (scripts string, styles string) {
	var sc, st strings.Builder
	for _, m := range inlineScript.FindAllSubmatch(page, -1) {
		if !isExecutableScriptAttrs(m[1]) {
			continue
		}
		sc.WriteString(" " + cspHash(m[2]))
	}
	for _, m := range inlineStyle.FindAllSubmatch(page, -1) {
		st.WriteString(" " + cspHash(m[2]))
	}
	return sc.String(), st.String()
}

func cspHash(b []byte) (src string) {
	sum := sha256.Sum256(b)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// setSecurityHeaders sets the policy for a response with body page (nil for
// a non-HTML response) and the headers every response carries.
func setSecurityHeaders(h http.Header, page []byte) {
	h.Set("Content-Security-Policy", contentSecurityPolicy(page))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}
