package browserhost

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"html"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

const singleFilePage = "<!doctype html><html><head>\n<meta charset=\"utf-8\">\n<style>body{margin:0}</style>\n</head><body><script>\"use strict\";</script></body></html>"

var singleFileModule = bytes.Repeat([]byte{0, 0x61, 0x73, 0x6d}, 1<<16)

func singleFileParts() (sf SingleFile) {
	return SingleFile{
		Page:   []byte(singleFilePage),
		Boot:   []byte("globalThis.imzero2EmbeddedWorker = () => null;"),
		Worker: []byte("(async () => {})();"),
		Query:  "app=example.com%2Fapps%2Fdemo&env=IMZERO2_THEME%3Ddark",
		Bundle: fstest.MapFS{
			"imzero2tab.wasm":        {Data: singleFileModule},
			"fonts/mono.ttf":         {Data: []byte("mono face")},
			"fonts/main.ttf":         {Data: []byte("main face")},
			`applets/a "b" & c.md`:   {Data: []byte("# an applet")},
			"index.html":             {Data: []byte("a page the bundle brought")},
			"applets/.hidden/x.html": {Data: []byte("left out")},
		},
		Skip: func(p string) bool { return p == "index.html" || strings.Contains(p, "/.") },
	}
}

// The document keeps the page, names every inline script it runs in its
// policy, and carries each file of the bundle under its path so that it
// reads back as it was given.
func TestWriteSingleFileCarriesTheBundle(t *testing.T) {
	var out bytes.Buffer
	sf := singleFileParts()
	carried, err := WriteSingleFile(&out, sf)
	require.NoError(t, err)
	require.Equal(t, 4, carried)
	doc := out.Bytes()

	policyAt := bytes.Index(doc, []byte(`http-equiv="Content-Security-Policy"`))
	require.Greater(t, policyAt, bytes.Index(doc, []byte(`<meta charset="utf-8">`)), "the policy follows the charset declaration")
	require.Less(t, policyAt, bytes.Index(doc, []byte("<script")), "and precedes every script")
	for _, src := range []string{cspHash(sf.Boot), cspHash([]byte(`"use strict";`)), cspHash([]byte("body{margin:0}")), "worker-src blob:", "'wasm-unsafe-eval'"} {
		require.Contains(t, string(doc), src)
	}
	require.Contains(t, string(doc), `<script type="text/plain" id="imzero2-worker">(async () => {})();</script>`)
	require.Contains(t, string(doc), `<script type="text/plain" id="imzero2-query">`+sf.Query+`</script>`)
	require.True(t, bytes.HasSuffix(doc, []byte(`<script>"use strict";</script></body></html>`)), "the page's own body is unchanged")

	for path, want := range map[string][]byte{
		"imzero2tab.wasm":      singleFileModule,
		"fonts/main.ttf":       []byte("main face"),
		"fonts/mono.ttf":       []byte("mono face"),
		`applets/a "b" & c.md`: []byte("# an applet"),
	} {
		got, err := singleFileBlock(doc, path)
		require.NoError(t, err, path)
		require.Equal(t, want, got, path)
	}
	for _, skipped := range []string{"index.html", "applets/.hidden/x.html"} {
		_, err := singleFileBlock(doc, skipped)
		require.Error(t, err, skipped)
	}
	require.Less(t, bytes.Index(doc, []byte(`"fonts/main.ttf"`)), bytes.Index(doc, []byte(`"fonts/mono.ttf"`)), "files are written in path order")
}

// Text that would end its script element early is refused, as is a page
// with no place for the policy.
func TestWriteSingleFileRefusesWhatItCannotCarry(t *testing.T) {
	for name, change := range map[string]func(sf *SingleFile){
		"query":  func(sf *SingleFile) { sf.Query = "app=x</SCRIPT><script>alert(1)" },
		"worker": func(sf *SingleFile) { sf.Worker = []byte("// <!-- \n") },
		"page":   func(sf *SingleFile) { sf.Page = []byte("<!doctype html><title>t</title>") },
	} {
		sf := singleFileParts()
		change(&sf)
		_, err := WriteSingleFile(&bytes.Buffer{}, sf)
		require.Error(t, err, name)
	}
}

// One builder writes both policies: the header Serve sends, unchanged, and
// the one a page with no origin carries.
func TestPagePolicyServedAndCarried(t *testing.T) {
	const scripts, styles = " 'sha256-s'", " 'sha256-t'"
	require.Equal(t, "default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'sha256-s'; style-src 'self' 'sha256-t'; "+
		"img-src 'self' data: blob: https:; font-src 'self'; connect-src 'self' https:; worker-src 'self'; "+
		"object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'", pagePolicy(scripts, styles, true))
	require.Equal(t, "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; "+
		"img-src 'self' data: blob: https:; font-src 'self'; connect-src 'self' https:; worker-src 'self'; "+
		"object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'", pagePolicy("", "", true))
	require.Equal(t, "default-src 'none'; script-src 'wasm-unsafe-eval' 'sha256-s'; style-src 'sha256-t'; "+
		"img-src data: blob: https:; connect-src https: http://localhost:* http://127.0.0.1:*; worker-src blob:; "+
		"object-src 'none'; base-uri 'none'; form-action 'none'", pagePolicy(scripts, styles, false))
	require.Contains(t, pagePolicy(scripts, "", false), "style-src 'none';")
}

// singleFileBlock finds the block of the bundle file at path in a written
// document and returns what it carries.
func singleFileBlock(doc []byte, path string) (plain []byte, err error) {
	open := []byte(`<script type="application/octet-stream" data-imzero2-file="` + html.EscapeString(path) + `">`)
	_, rest, found := bytes.Cut(doc, open)
	if !found {
		return nil, eb.Build().Str("path", path).Errorf("single file: no such block")
	}
	text, _, _ := bytes.Cut(rest, []byte("</script>"))
	zr, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(text)))
	if err != nil {
		return nil, eh.Errorf("single file: block: %w", err)
	}
	return io.ReadAll(zr)
}
