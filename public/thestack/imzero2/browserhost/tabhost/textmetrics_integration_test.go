//go:build integration

package tabhost

import (
	"bytes"
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost/web"
)

// lockedBuffer is a log sink the server writes and the test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (inst *lockedBuffer) Write(p []byte) (int, error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.b.Write(p)
}

func (inst *lockedBuffer) String() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.b.String()
}

// The test that a tab measures text as its host draws it (ADR-0419). It
// builds boxer's own tab bundle with the faces the repository carries,
// serves it, and opens it in headless Chromium with the module's log
// forwarded to the server. The module is handed the faces by the worker,
// shapes with them, and in its first frames asks the Rust host to measure
// the same texts: the test waits for the line that says the two agree.
// That takes the worker's hand-over, the shaper building and running under
// wasip1, and the two ports of the shaper agreeing in the browser's build
// of the host.
//
// It skips where there is no Chromium or no cargo to build the browser host
// with.
func TestTabMeasuresTextAsItsHostDraws(t *testing.T) {
	browser := chromiumOrSkip(t)
	if _, available := extbin.Cargo.Resolve(); !available {
		t.Skip("no cargo to build the browser host with")
	}
	work := browserReadableDir(t)

	// The repository's own faces: the same on every machine, and small.
	wd, err := os.Getwd()
	require.NoError(t, err)
	assets := filepath.Join(wd, "..", "..", "..", "..", "..", "rust", "imzero2", "assets", "fonts")
	fonts := t.TempDir()
	for slot, file := range map[string]string{
		"main":     filepath.Join("iosevka-aile", "IosevkaAile-Regular.ttf"),
		"mono":     filepath.Join("ids-mono", "IDSMono-Regular.ttf"),
		"phosphor": filepath.Join("phosphor", "Phosphor.ttf"),
	} {
		require.NoError(t, copyFile(filepath.Join(assets, file), filepath.Join(fonts, slot+".ttf")))
	}
	bundleDir := t.TempDir()
	require.NoError(t, writeBundle(bundleSpec{
		out:      bundleDir,
		pkg:      boxerModule + "/public/thestack/cmd/imzero2tab",
		hostFrom: hostFromSource,
		fonts:    fonts,
	}))

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	listening := make(chan net.Addr, 1)
	moduleLog := &lockedBuffer{}
	go func() {
		served <- browserhost.Serve(ctx, browserhost.ServeConfig{
			Dir:      bundleDir,
			Listen:   "127.0.0.1:0",
			ChURL:    "http://127.0.0.1:1/", // nothing is asked of it: the tab's SQL is in-process
			OnListen: func(addr net.Addr) { listening <- addr },
			Assets:   web.Assets(),
		}, zerolog.New(moduleLog))
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-served:
		case <-time.After(10 * time.Second):
		}
	})
	var addr net.Addr
	select {
	case addr = <-listening:
	case err = <-served:
		require.NoError(t, err, "the server did not start")
	case <-time.After(30 * time.Second):
		t.Fatal("the server did not listen within 30 s")
	}

	worker := "worker.mjs?log=1&arg=" + url.QueryEscape("--logLevel=info") +
		"&app=" + url.QueryEscape(boxerModule+"/apps/play") +
		"&env=" + url.QueryEscape("CLICKHOUSE_URL="+KeelsonSQLURL)
	page := "http://" + addr.String() + "/index.html?worker=" + url.QueryEscape(worker)

	devtools := startBrowser(t, browser, filepath.Join(work, "profile"))
	var created struct{ TargetId string }
	devtools.call(t, "", "Target.createTarget", map[string]any{"url": page}, &created)
	var attached struct{ SessionId string }
	devtools.call(t, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetId, "flatten": true}, &attached)

	const agree = "the Go side's widths agree with the host's"
	deadline := time.Now().Add(2 * time.Minute)
	for {
		logged := moduleLog.String()
		if at := strings.Index(logged, agree); at >= 0 {
			// The line the server logged for it, with the count of texts.
			from := strings.LastIndexByte(logged[:at], '\n') + 1
			line := logged[from:]
			if end := strings.IndexByte(line, '\n'); end >= 0 {
				line = line[:end]
			}
			t.Log(line)
			require.Contains(t, line, `texts\":16`, "every probe was measured in the faces handed over")
			return
		}
		require.NotContains(t, logged, "differs from the host's", "the tab's shaper and its host disagree")
		require.NotContains(t, logged, "a face could not be read", "the module could not read a face the worker handed over")
		require.NotContains(t, logged, "the host measured no text", "the host never answered")
		if time.Now().After(deadline) {
			status := devtools.evaluate(t, attached.SessionId, `(document.getElementById("status") || {}).textContent || ""`)
			t.Fatalf("the tab did not report that its widths agree with the host's within two minutes; the page's status reads %q and the module logged:\n%s", status, tail(logged, 4000))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// tail is the last n bytes of s.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
