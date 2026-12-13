// Package web is what the page loads beside the two wasm modules: the worker
// that runs them and the WASI shim between them (ADR-0263), the file manager
// of a tab that serves files (ADR-0418, proposed), plus the viewer page itself,
// gathered so a server can hand them out of the binary that serves the
// bundle (ADR-0278 SD3). A page, worker and shim taken from one binary come
// from one boxer version.
package web

import (
	"bytes"
	_ "embed"
	"regexp"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/rust/imzero2/src/imzero2/viewer"
)

//go:embed worker.mjs
var workerMjs []byte

//go:embed bridge.mjs
var bridgeMjs []byte

//go:embed singlefile.js
var singleFileJs []byte

//go:embed files.js
var filesJs []byte

// filesScript is how a served page loads the file manager: as a script of
// its own origin, put at the end of the head so that it has run when the
// page starts its worker.
const filesScript = `<script src="files.js"></script>` + "\n"

var headEnd = regexp.MustCompile(`(?i)</head>`)

// servedPage is the viewer page with the file manager's script named in its
// head. The viewer page is also the WebSocket carrier's, which has no tab
// and no such script, so it does not name one itself.
func servedPage() (page []byte) {
	at := headEnd.FindIndex(viewer.IndexHTML)
	if at == nil {
		// TestServedPageNamesTheFileManager keeps this from shipping.
		return viewer.IndexHTML
	}
	page = make([]byte, 0, len(viewer.IndexHTML)+len(filesScript))
	page = append(page, viewer.IndexHTML[:at[0]]...)
	page = append(page, filesScript...)
	return append(page, viewer.IndexHTML[at[0]:]...)
}

// Assets returns the files by the name a bundle serves them under. The map is
// new on each call; the byte slices are shared and must not be written.
//
// worker.mjs is the worker joined with its shim ([Worker]), so a served tab
// and a single-file one run the same script; bridge.mjs is served beside it
// for a page that brings a worker of its own.
func Assets() (files map[string][]byte) {
	worker := joinedWorker
	if joinErr != nil {
		// TestWorkerIsJoined keeps this from shipping; a served tab still
		// runs the two files as modules.
		worker = workerMjs
	}
	return map[string][]byte{
		"index.html": servedPage(),
		"worker.mjs": worker,
		"bridge.mjs": bridgeMjs,
		"files.js":   filesJs,
	}
}

var (
	exportKeyword = regexp.MustCompile(`(?m)^export `)
	moduleSyntax  = regexp.MustCompile(`(?m)^(import|export)\b`)
	shimImport    = regexp.MustCompile(`(?m)^import \{[^}]*\} from '\./bridge\.mjs';\n`)

	joinedWorker, joinErr = joinWorker()
)

// Worker returns the worker and its shim as one script with no import and no
// export, which a browser runs as a module worker and as a classic one. A
// page opened from disk may start a worker only from a blob and only as a
// classic script, and a blob could not import the shim; a served page starts
// the same script by URL. The slice is shared and must not be written.
func Worker() (script []byte, err error) {
	return joinedWorker, joinErr
}

// joinWorker puts the shim's declarations, without their export keywords, in
// front of the worker's body, without its import, inside one strict async
// function, which is what the worker's top-level awaits need in a classic
// script.
//
// The rewrite is textual and holds only for how the two files are written:
// one import in the worker, of the shim, and exports only at the start of a
// line. It fails when either stops being true.
func joinWorker() (script []byte, err error) {
	shim := exportKeyword.ReplaceAll(bridgeMjs, nil)
	if len(shimImport.FindAll(workerMjs, -1)) != 1 {
		return nil, eh.Errorf("web: worker.mjs does not import the shim exactly once")
	}
	body := shimImport.ReplaceAll(workerMjs, nil)
	if moduleSyntax.Match(shim) || moduleSyntax.Match(body) {
		return nil, eh.Errorf("web: an import or export is left after joining the worker and its shim")
	}
	var b bytes.Buffer
	b.WriteString("(async () => {\n\"use strict\";\n")
	b.Write(shim)
	b.WriteString("\n")
	b.Write(body)
	b.WriteString("\n})();\n")
	return b.Bytes(), nil
}

// SingleFilePage returns the page a single-file tab is written from: the
// viewer page as it is, since what a served page loads beside it is carried
// in the file's boot script. The slice is shared and must not be written.
func SingleFilePage() (page []byte) {
	return viewer.IndexHTML
}

// SingleFileBoot returns the script a single-file tab starts with: it defines
// the function the viewer page calls for its worker, and then the file
// manager, which a served page loads as files.js. The slice is new on each
// call.
func SingleFileBoot() (script []byte) {
	script = make([]byte, 0, len(singleFileJs)+1+len(filesJs))
	script = append(script, singleFileJs...)
	script = append(script, '\n')
	return append(script, filesJs...)
}
