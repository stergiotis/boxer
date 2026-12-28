//go:build integration

package tabhost

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/extbin"
)

// The test that opens a tab in a browser. It builds boxer's own tab bundle,
// packs it into a single file and opens that from disk in headless Chromium,
// with no server and no switch, until the page reports painted frames. A
// served tab runs the same page, worker and shim (web.Assets), so this is
// their check too: that the worker reads its bundle, the two modules agree
// on the bindings and compile, and the mesh reaches the painter.
//
// The tab binary serves files (ADR-0418, proposed), so the same page is then given a
// file as a drop would give it, and opened again: the file manager lists
// the file both times, which takes the module asking for the tree, the
// worker keeping it in the browser's storage, and the manager's script
// running under the policy of a page opened from disk. Last, the page is
// handed a text as the worker hands it one an app copied, and the browser's
// clipboard holds it.
//
// It skips where there is no Chromium or no cargo to build the browser host
// with.
func TestSingleFileTabOpensFromDisk(t *testing.T) {
	browser := chromiumOrSkip(t)
	if _, available := extbin.Cargo.Resolve(); !available {
		t.Skip("no cargo to build the browser host with")
	}
	work := browserReadableDir(t)

	bundleDir := t.TempDir()
	require.NoError(t, writeBundle(t.Context(), bundleSpec{
		out:      bundleDir,
		pkg:      boxerModule + "/public/thestack/cmd/imzero2tab",
		hostFrom: hostFromSource,
		// No fonts: the tab draws with egui's faces, and the file stays small.
		fonts: t.TempDir(),
	}))
	page := filepath.Join(work, "tab.html")
	// The in-process endpoint, so the tab reaches no server.
	require.NoError(t, packSingleFile(bundleDir, page, "app="+boxerModule+"/apps/play&env=CLICKHOUSE_ENDPOINT%3D"+KeelsonSQLURL))

	devtools := startBrowser(t, browser, filepath.Join(work, "profile"))
	var created struct{ TargetId string }
	devtools.call(t, "", "Target.createTarget", map[string]any{"url": "file://" + page}, &created)
	var attached struct{ SessionId string }
	devtools.call(t, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetId, "flatten": true}, &attached)

	// The whole status bar: the page's status line, and the file manager's
	// link with its count of files.
	const statusBar = `(document.getElementById("status") || {}).textContent || ""`
	awaitStatus := func(what string, parts ...string) {
		status := ""
		deadline := time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			status = devtools.evaluate(t, attached.SessionId, statusBar)
			ready := true
			for _, part := range parts {
				ready = ready && strings.Contains(status, part)
			}
			if ready {
				return
			}
			require.NotContains(t, status, "worker error", "the worker stopped")
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("%s within two minutes; the page's status bar reads %q", what, status)
	}
	awaitStatus("the tab did not paint and list its files", "frames painted", "Files (0)")

	devtools.evaluate(t, attached.SessionId, `(() => {
		const given = new DataTransfer();
		given.items.add(new File(["# kept\n"], "kept.md"));
		window.dispatchEvent(new DragEvent("drop", { dataTransfer: given, cancelable: true }));
		return "";
	})()`)
	awaitStatus("the file given to the page was not listed", "Files (1)")
	// Stored a moment after it changed: opened again only once the manager
	// says nothing is waiting to be saved.
	deadline := time.Now().Add(30 * time.Second)
	for strings.Contains(devtools.evaluate(t, attached.SessionId, `document.body.textContent`), "Saving…") {
		require.True(t, time.Now().Before(deadline), "the file was not stored within 30 s")
		time.Sleep(100 * time.Millisecond)
	}
	var reloaded struct{}
	devtools.call(t, attached.SessionId, "Page.reload", map[string]any{}, &reloaded)
	awaitStatus("the tab opened again did not list the file it had kept", "frames painted", "Files (1)")

	// What an app copies reaches the page as a message of the worker's, and
	// the page writes it to the browser's clipboard: by the clipboard API
	// and, on a page that has none, by the document's copy command. Both
	// are asked here as that message asks them, with the page counted as
	// acted on, as it is after the click on a Copy button.
	var granted struct{}
	devtools.call(t, "", "Browser.grantPermissions", map[string]any{"permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}}, &granted)
	held := func() string { return devtools.evaluateActed(t, attached.SessionId, `navigator.clipboard.readText()`) }
	devtools.evaluateActed(t, attached.SessionId, `(onClipboard("by the clipboard API"), "")`)
	require.Eventually(t, func() bool { return held() == "by the clipboard API" }, 10*time.Second, 100*time.Millisecond)
	require.Equal(t, "true", devtools.evaluateActed(t, attached.SessionId, `String(copyBySelection("by the copy command"))`))
	require.Equal(t, "by the copy command", held())
	require.Equal(t, "false", devtools.evaluate(t, attached.SessionId, `String(document.activeElement === document.getElementById("pasteTrap"))`),
		"the field the copy command went through does not keep the focus")
	require.Equal(t, "none", devtools.evaluate(t, attached.SessionId, `getComputedStyle(document.getElementById("clipnote")).display`), "no copy is waiting")
}

// chromiumOrSkip is the Chromium on PATH; the test is skipped without one.
func chromiumOrSkip(t *testing.T) (browser string) {
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("no Chromium on PATH")
	return
}

// browserReadableDir is a scratch directory the browser can read. A Chromium
// installed as a snap sees a /tmp of its own and, of the home directory, its
// own data directory; where that exists the scratch directory is made in it.
func browserReadableDir(t *testing.T) (dir string) {
	home, err := os.UserHomeDir()
	if err == nil {
		snap := filepath.Join(home, "snap", "chromium", "common")
		if st, statErr := os.Stat(snap); statErr == nil && st.IsDir() {
			dir, err = os.MkdirTemp(snap, "boxer-tab-test-")
			require.NoError(t, err)
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			return
		}
	}
	return t.TempDir()
}

// devtoolsPipe is a browser driven over its DevTools pipe: JSON messages
// ended by a NUL byte, commands on the browser's fd 3 and replies on its
// fd 4.
type devtoolsPipe struct {
	toBrowser *os.File
	replies   chan []byte
	nextId    int
}

// startBrowser starts a headless browser with a profile of its own and ends
// it with the test.
func startBrowser(t *testing.T, browser string, profile string) (inst *devtoolsPipe) {
	commandsR, commandsW, err := os.Pipe()
	require.NoError(t, err)
	repliesR, repliesW, err := os.Pipe()
	require.NoError(t, err)
	// --enable-unsafe-swiftshader: WebGL 2 with no GPU, which a headless run has not.
	cmd := exec.Command(browser, "--headless=new", "--no-first-run", "--enable-unsafe-swiftshader",
		"--remote-debugging-pipe", "--user-data-dir="+profile, "about:blank")
	cmd.ExtraFiles = []*os.File{commandsR, repliesW}
	require.NoError(t, cmd.Start())
	_ = commandsR.Close()
	_ = repliesW.Close()
	inst = &devtoolsPipe{toBrowser: commandsW, replies: make(chan []byte, 64)}
	go func() {
		defer close(inst.replies)
		r := bufio.NewReaderSize(repliesR, 1<<16)
		for {
			msg, readErr := r.ReadBytes(0)
			if readErr != nil {
				return
			}
			inst.replies <- msg[:len(msg)-1]
		}
	}()
	t.Cleanup(func() {
		// The browser ends when asked to, or when its pipe closes; killing it
		// is for one that does neither.
		_, _ = commandsW.Write([]byte(`{"id":0,"method":"Browser.close"}` + "\x00"))
		_ = commandsW.Close()
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		_ = repliesR.Close()
	})
	return
}

// evaluate returns what a JavaScript expression that yields a string evaluates
// to in the session's page.
func (inst *devtoolsPipe) evaluate(t *testing.T, session string, expression string) (value string) {
	var evaluated struct{ Result struct{ Value string } }
	inst.call(t, session, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true}, &evaluated)
	return evaluated.Result.Value
}

// evaluateActed is evaluate with the page counted as acted on by the person,
// and with a promise the expression yields awaited.
func (inst *devtoolsPipe) evaluateActed(t *testing.T, session string, expression string) (value string) {
	var evaluated struct{ Result struct{ Value string } }
	inst.call(t, session, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true, "userGesture": true, "awaitPromise": true}, &evaluated)
	return evaluated.Result.Value
}

// call sends one command, in session when that is not empty, and decodes its
// result into result. Events and other commands' replies are passed over.
func (inst *devtoolsPipe) call(t *testing.T, session string, method string, params map[string]any, result any) {
	inst.nextId++
	msg := map[string]any{"id": inst.nextId, "method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	b, err := json.Marshal(msg)
	require.NoError(t, err)
	_, err = inst.toBrowser.Write(append(b, 0))
	require.NoError(t, err, method)
	timeout := time.After(30 * time.Second)
	for {
		select {
		case raw, open := <-inst.replies:
			require.True(t, open, "the browser closed its DevTools pipe during %s", method)
			var reply struct {
				Id     int
				Result json.RawMessage
				Error  *struct{ Message string }
			}
			if json.Unmarshal(raw, &reply) != nil || reply.Id != inst.nextId {
				continue
			}
			if reply.Error != nil {
				require.NoError(t, errors.New(reply.Error.Message), method)
			}
			require.NoError(t, json.Unmarshal(reply.Result, result), method)
			return
		case <-timeout:
			t.Fatalf("%s: no reply from the browser within 30 s", method)
		}
	}
}
