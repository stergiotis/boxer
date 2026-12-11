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

// The one test that opens a tab in a browser. It builds boxer's own tab
// bundle, packs it into a single file and opens that from disk in headless
// Chromium, with no server and no switch, until the page reports painted
// frames. A served tab runs the same page, worker and shim (web.Assets), so
// this is their check too: that the worker reads its bundle, the two modules
// agree on the bindings and compile, and the mesh reaches the painter.
//
// It skips where there is no Chromium or no cargo to build the browser host
// with.
func TestSingleFileTabOpensFromDisk(t *testing.T) {
	browser := ""
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			browser = p
			break
		}
	}
	if browser == "" {
		t.Skip("no Chromium on PATH")
	}
	if _, available := extbin.Cargo.Resolve(); !available {
		t.Skip("no cargo to build the browser host with")
	}
	work := browserReadableDir(t)

	bundleDir := t.TempDir()
	require.NoError(t, writeBundle(bundleSpec{
		out:      bundleDir,
		pkg:      boxerModule + "/public/thestack/cmd/imzero2tab",
		hostFrom: hostFromSource,
		// No fonts: the tab draws with egui's faces, and the file stays small.
		fonts: t.TempDir(),
	}))
	page := filepath.Join(work, "tab.html")
	// The in-process endpoint, so the tab reaches no server.
	require.NoError(t, packSingleFile(bundleDir, page, "app="+boxerModule+"/apps/play&env=CLICKHOUSE_URL%3D"+KeelsonSQLURL))

	devtools := startBrowser(t, browser, filepath.Join(work, "profile"))
	var created struct{ TargetId string }
	devtools.call(t, "", "Target.createTarget", map[string]any{"url": "file://" + page}, &created)
	var attached struct{ SessionId string }
	devtools.call(t, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetId, "flatten": true}, &attached)

	status := ""
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		var evaluated struct{ Result struct{ Value string } }
		devtools.call(t, attached.SessionId, "Runtime.evaluate", map[string]any{
			"expression": `(document.getElementById("statusmsg") || {}).textContent || ""`, "returnByValue": true,
		}, &evaluated)
		status = evaluated.Result.Value
		if strings.Contains(status, "frames painted") {
			return
		}
		require.NotContains(t, status, "worker error", "the worker stopped")
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("the tab did not paint within two minutes; the page's status line reads %q", status)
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
