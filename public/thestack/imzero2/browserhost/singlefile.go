package browserhost

import (
	"bufio"
	"compress/gzip"
	"encoding/base64"
	"html"
	"io"
	"io/fs"
	"regexp"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// A single-file tab (ADR-0278 Update 2026-12-11): the viewer page with its
// worker's source and its bundle directory inside it, so that it opens from
// disk with no server. A page opened that way may start a worker only from
// a blob and may fetch nothing beside itself, so the bundle's files are
// carried in the document and posted to the worker, which reads them where
// a served tab fetches.

// SingleFile is what WriteSingleFile joins into one document.
type SingleFile struct {
	// Page is the viewer page; Boot the script that defines the function the
	// page calls for its worker; Worker the worker script (web.SingleFileBoot,
	// web.Worker).
	Page, Boot, Worker []byte
	// Query is the worker's query for a link that names none, in the form
	// of the worker's own parameters (app=…&env=…). The module admits from
	// it what it admits from a link (ADR-0391).
	Query string
	// Bundle is the bundle directory. Every regular file in it is carried
	// under its path, whatever it is: the writer knows nothing of what a
	// bundle holds.
	Bundle fs.FS
	// Skip, when set, leaves a path of Bundle out.
	Skip func(path string) (skip bool)
}

var (
	charsetMeta = regexp.MustCompile(`(?i)<meta\s+charset=[^>]*>`)
	headEnd     = regexp.MustCompile(`(?i)</head>`)
	// rawTextEnd is what may not occur in a script element's text: the end
	// tag, and the comment opener that changes how the end tag is found.
	rawTextEnd = regexp.MustCompile(`(?i)</script|<!--`)
)

// WriteSingleFile writes sf as one HTML document: the page, with its policy
// (pagePolicy, for a page with no origin) after its charset declaration and,
// at the end of its head, the worker's source and default query as text
// blocks, each file of the bundle as gzip in base64 in path order, and the
// boot script. It returns how many files it carried.
func WriteSingleFile(w io.Writer, sf SingleFile) (carried int, err error) {
	charset := charsetMeta.FindIndex(sf.Page)
	end := headEnd.FindIndex(sf.Page)
	if charset == nil || end == nil || charset[1] > end[0] {
		return 0, eh.Errorf("single file: the page has no charset declaration inside a head to put the policy after")
	}
	for name, text := range map[string][]byte{"boot script": sf.Boot, "worker": sf.Worker, "query": []byte(sf.Query)} {
		if rawTextEnd.Match(text) {
			return 0, eb.Build().Str("part", name).Errorf("single file: the text cannot stand inside a script element (it holds </script or <!--)")
		}
	}
	scripts, styles := inlineHashes(sf.Page)
	policy := pagePolicy(scripts+" "+cspHash(sf.Boot), styles, false)

	bw := bufio.NewWriterSize(w, 1<<20)
	_, _ = bw.Write(sf.Page[:charset[1]])
	_, _ = bw.WriteString("\n<meta http-equiv=\"Content-Security-Policy\" content=\"" + policy + "\">\n<meta name=\"referrer\" content=\"no-referrer\">")
	_, _ = bw.Write(sf.Page[charset[1]:end[0]])
	writeText(bw, "imzero2-worker", sf.Worker)
	writeText(bw, "imzero2-query", []byte(sf.Query))
	err = fs.WalkDir(sf.Bundle, ".", func(p string, d fs.DirEntry, walkErr error) (err error) {
		if walkErr != nil {
			return walkErr
		}
		if !d.Type().IsRegular() || (sf.Skip != nil && sf.Skip(p)) {
			return
		}
		f, err := sf.Bundle.Open(p)
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		carried++
		return writePacked(bw, p, f)
	})
	if err != nil {
		return 0, eh.Errorf("single file: the bundle: %w", err)
	}
	_, _ = bw.WriteString("<script>")
	_, _ = bw.Write(sf.Boot)
	_, _ = bw.WriteString("</script>\n")
	_, _ = bw.Write(sf.Page[end[0]:])
	if err = bw.Flush(); err != nil {
		return 0, eh.Errorf("single file: write: %w", err)
	}
	return
}

// writeText writes text as a block the boot script reads by id; the type
// keeps the browser from running it.
func writeText(w *bufio.Writer, id string, text []byte) {
	_, _ = w.WriteString(`<script type="text/plain" id="` + id + `">`)
	_, _ = w.Write(text)
	_, _ = w.WriteString("</script>\n")
}

// writePacked writes what r yields as the block of the bundle file at path:
// gzip in base64, on one line, since the worker decodes it in slices of whole
// base64 groups, which a line break would split.
func writePacked(w *bufio.Writer, path string, r io.Reader) (err error) {
	_, _ = w.WriteString(`<script type="application/octet-stream" data-imzero2-file="` + html.EscapeString(path) + `">`)
	enc := base64.NewEncoder(base64.StdEncoding, w)
	zw, err := gzip.NewWriterLevel(enc, gzip.BestCompression)
	if err != nil {
		return
	}
	if _, err = io.Copy(zw, r); err != nil {
		return
	}
	if err = zw.Close(); err != nil {
		return
	}
	if err = enc.Close(); err != nil {
		return
	}
	_, _ = w.WriteString("</script>\n")
	return
}
