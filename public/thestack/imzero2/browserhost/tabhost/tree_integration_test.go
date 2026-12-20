//go:build integration

package tabhost

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost/web"
)

// treeCheckPage runs treecheck.wasm, a wasip1 test binary, on the shim with
// a file tree as its file system, as the worker runs a tab's module. Its
// title becomes "exit <code>" and its text what the binary printed.
//
// The page also keeps a copy of the tree the way the worker's store does:
// told of a path, it looks the path up and keeps or drops its entry. A copy
// that differs from the tree at the end fails the run, since a change the
// tree does not announce is one the browser's storage never receives.
const treeCheckPage = `<!doctype html>
<html><head><meta charset="utf-8"><title>running</title></head><body><pre id="out"></pre>
<script type="module">
import { makeQueue, makeTree, makeWasi, wasiImportsFor } from './bridge.mjs';
const out = [], dec = new TextDecoder();
try {
  const bytes = await (await fetch('./treecheck.wasm')).arrayBuffer();
  const tree = makeTree(), copy = new Map();
  const entry = (node) => (node.kids ? 'dir' : 'file ' + node.size);
  tree.onChange((path) => { const node = tree.find(path); if (node) copy.set(path, entry(node)); else copy.delete(path); });
  const queue = makeQueue({ push(b) { out.push(dec.decode(b)); return null; } }, (line) => out.push(line + '\n'));
  const wasi = makeWasi(queue, (b) => out.push(dec.decode(b)), ['treecheck', '-test.v'], [], undefined, tree);
  wasi.serveFiles();
  const module = await WebAssembly.compile(bytes);
  const instance = await WebAssembly.instantiate(module, wasiImportsFor(module, wasi));
  wasi.setMemory(instance.exports.memory);
  let code = 0;
  try { instance.exports._start(); } catch (e) { if (e && e.wasiExit !== undefined) code = e.wasiExit; else throw e; }
  const held = new Map(tree.list().map((e) => [e.path, entry(tree.find(e.path))]));
  const apart = [...new Set([...held.keys(), ...copy.keys()])].filter((p) => held.get(p) !== copy.get(p));
  if (apart.length > 0) { out.push('the tree and a copy kept from its announcements differ at: ' + apart.join(', ') + '\n'); code = code || 1; }
  document.title = 'exit ' + code;
} catch (e) {
  out.push(String(e && e.stack || e));
  document.title = 'failed';
}
document.getElementById('out').textContent = out.join('');
</script></body></html>
`

// The tab's file tree behaves as a file system (ADR-0418, proposed). The checks are
// the Go tests of package treecheck, which use package os; they are compiled
// for wasip1 and run in headless Chromium on the shim the worker uses, over
// a tree as the worker makes one. Nothing else reaches that code: it is
// JavaScript, and the module's file calls exist only in a browser.
//
// It skips where there is no Chromium.
func TestTabFileTreeBehavesAsAFileSystem(t *testing.T) {
	browser := chromiumOrSkip(t)
	boxerDir, err := moduleDir(t.Context(), boxerModule)
	require.NoError(t, err)

	dir := t.TempDir()
	var diag bytes.Buffer
	build, err := extbin.Go.Command(context.Background(), extbin.Opts{
		Dir: boxerDir,
		Env: append(append(os.Environ(), goBuildEnv...), "GOOS=wasip1", "GOARCH=wasm"),
	}, "test", "-c", "-tags", wasmTags(boxerDir), "-o", filepath.Join(dir, "treecheck.wasm"), boxerModule+"/public/thestack/imzero2/browserhost/web/treecheck")
	require.NoError(t, err)
	build.Stdout, build.Stderr = &diag, &diag
	require.NoError(t, build.Run(), diag.String())
	require.NoError(t, os.WriteFile(filepath.Join(dir, "treecheck.html"), []byte(treeCheckPage), 0o644))

	ctx, stop := context.WithCancel(context.Background())
	listening := make(chan net.Addr, 1)
	served := make(chan error, 1)
	go func() {
		served <- browserhost.Serve(ctx, browserhost.ServeConfig{
			Dir:      dir,
			Listen:   "127.0.0.1:0",
			ChURL:    "http://127.0.0.1:9/",
			OnListen: func(addr net.Addr) { listening <- addr },
			Assets:   web.Assets(),
		}, zerolog.Nop())
	}()
	t.Cleanup(func() {
		stop()
		<-served
	})
	var addr net.Addr
	select {
	case addr = <-listening:
	case err = <-served:
		served <- err
		t.Fatalf("the server did not start: %v", err)
	}

	devtools := startBrowser(t, browser, filepath.Join(browserReadableDir(t), "profile"))
	var created struct{ TargetId string }
	devtools.call(t, "", "Target.createTarget", map[string]any{"url": "http://" + addr.String() + "/treecheck.html"}, &created)
	var attached struct{ SessionId string }
	devtools.call(t, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetId, "flatten": true}, &attached)

	title := "running"
	deadline := time.Now().Add(2 * time.Minute)
	for title == "running" && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		title = devtools.evaluate(t, attached.SessionId, `document.title`)
	}
	output := devtools.evaluate(t, attached.SessionId, `document.getElementById("out").textContent`)
	require.Equal(t, "exit 0", title, output)
	require.Contains(t, output, "--- PASS: TestTreeIsAFileSystem", "the binary ran its tests")
}
