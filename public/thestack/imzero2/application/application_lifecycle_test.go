//go:build !(js || wasip1)

package application

import (
	"bufio"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config"
	fffiruntime "github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostwake"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
)

func TestStepStopsOnRenderLoopDomainError(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in")
	outPath := filepath.Join(dir, "out")
	require.NoError(t, os.WriteFile(inPath, nil, 0o600))
	require.NoError(t, os.WriteFile(outPath, nil, 0o600))

	u := fffiruntime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	app := NewApplication(&Config{
		ImZeroCmdInFile:  inPath,
		ImZeroCmdOutFile: outPath,
	}, u)
	require.NoError(t, app.Launch())
	defer app.CloseAll()

	want := errors.New("render failure")
	calls := 0
	app.RenderLoopHandler = func() error {
		calls++
		return want
	}
	err := app.Run()
	assert.ErrorIs(t, err, want)
	assert.Equal(t, 1, calls, "loop must stop on first domain error rather than spinning")
}

func TestLaunchCleansUpInFileWhenOutFileFails(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in")
	require.NoError(t, os.WriteFile(inPath, nil, 0o600))

	u := fffiruntime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	app := NewApplication(&Config{
		ImZeroCmdInFile:  inPath,
		ImZeroCmdOutFile: filepath.Join(dir, "does-not-exist", "out"),
	}, u)
	err := app.Launch()
	require.Error(t, err)
	assert.Empty(t, app.closers, "in-file closer should have been closed and cleared on out-file open error")
}

func TestCloseAllTerminatesChildProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh child")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-client.sh")
	// Reads stdin until EOF and exits cleanly.
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\n"), 0o700))

	u := fffiruntime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	app := NewApplication(&Config{
		ClientBinary:  script,
		DiscoverFonts: false,
	}, u)
	require.NoError(t, app.Launch())

	done := make(chan struct{})
	go func() {
		app.CloseAll()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CloseAll did not finish reaping child")
	}
	select {
	case <-app.proc.cmdExited:
	default:
		t.Fatal("child process did not exit before CloseAll returned")
	}
	// Idempotent second call.
	app.CloseAll()
}

// A client that is alive and reads nothing leaves the flush blocked on a full
// pipe; CloseAll still gets to closing the pipe and ending the client.
func TestCloseAllEndsAClientThatDoesNotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh child")
	}
	script := filepath.Join(t.TempDir(), "deaf-client.sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nexec sleep 60\n"), 0o700))
	app := NewApplication(&Config{ClientBinary: script}, fffiruntime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil))
	require.NoError(t, app.Launch())
	app.stdout = bufio.NewWriterSize(app.proc.cmdIn, 1<<20)
	_, err := app.stdout.Write(make([]byte, 1<<19))
	require.NoError(t, err)
	done := make(chan struct{})
	go func() { app.CloseAll(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * childShutdownGrace):
		t.Fatal("CloseAll hangs on the flush")
	}
}

// A profiler writes its report after the client it ran has gone, which takes
// longer than a client is given to exit.
func TestCloseAllWaitsForAProfilersReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh child")
	}
	dir := t.TempDir()
	report := filepath.Join(dir, "report")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "heaptrack"),
		[]byte("#!/bin/sh\ncat >/dev/null\nsleep 3\necho done >"+report+"\n"), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	imzero2env.DebugMode.Override("heaptrack")
	t.Cleanup(imzero2env.DebugMode.ClearOverride)
	app := NewApplication(&Config{ClientBinary: "client"}, fffiruntime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil))
	require.NoError(t, app.Launch())
	app.CloseAll()
	assert.FileExists(t, report)
}

func TestConfigToCliFlagsNilSubConfigAndPrefixComposition(t *testing.T) {
	var cfg Config
	flags := cfg.ToCliFlags(config.IdentityNameTransf, config.IdentityNameTransf)
	assert.NotEmpty(t, flags, "nil ImZeroSkiaClientConfig must not panic")

	cfg.ImZeroSkiaClientConfig = &ImZeroClientConfig{}
	prefix := func(s string) string { return "ui_" + s }
	prefixed := cfg.ToCliFlags(prefix, prefix)
	found := false
	for _, f := range prefixed {
		for _, n := range f.Names() {
			if n == "ui_clientAppTitle" {
				found = true
			}
		}
	}
	assert.True(t, found, "client sub-flags should compose outer nameTransf with clientPrefixNameTransf")
	assert.Equal(t, "client", clientPrefixNameTransf(""))
}

func TestHostwakeAttachCASPreventsClobber(t *testing.T) {
	var hits int
	detach1 := hostwake.Attach(func() { hits += 1 })
	detach2 := hostwake.Attach(func() { hits += 10 })
	defer detach2()

	// Detaching the superseded first hook must not remove the second hook.
	detach1()
	hostwake.Wake()
	assert.Equal(t, 10, hits)

	detach2()
	hostwake.Wake()
	assert.Equal(t, 10, hits)
}
