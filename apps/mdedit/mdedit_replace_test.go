package mdedit

// Tests for what may replace the window's document, and what it takes along:
// the kept document's restore, an Open, a snapshot load, a Save as.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
)

// memStore is a store in memory whose reads fail with getErr.
type memStore struct {
	app.StorageI
	mu     sync.Mutex
	doc    string
	getErr error
}

func (s *memStore) Get(context.Context, string) (value []byte, found bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return nil, false, s.getErr
	}
	return []byte(s.doc), true, nil
}

func (s *memStore) Set(_ context.Context, _ string, value []byte) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doc = string(value)
	return nil
}

func (s *memStore) kept() (doc string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doc
}

// restoring is a window whose restore from st is still out.
func restoring(t *testing.T, st *memStore) (inst *App) {
	t.Helper()
	inst = newApp()
	inst.ioCtx = t.Context()
	inst.store = st
	inst.restoreBusy = true
	return
}

// settlePersist runs an autosave and waits for its write, if it made one.
func settlePersist(t *testing.T, inst *App) {
	t.Helper()
	inst.lastPersistAt = time.Time{}
	inst.autosave()
	require.Eventually(t, func() bool { return !inst.persistInFlight() }, 2*time.Second, time.Millisecond)
	inst.drainAsync()
}

// hookBus runs after once a request has been answered.
type hookBus struct {
	app.BusI
	after func(subject string)
}

func (b *hookBus) Request(ctx context.Context, subject string, payload []byte) (reply []byte, err error) {
	reply, err = b.BusI.Request(ctx, subject, payload)
	b.after(subject)
	return
}

// refusesWrite reports whether the broker no longer takes a write through
// handle.
func refusesWrite(t *testing.T, inst *App, handle string) (yes bool) {
	t.Helper()
	ack, err := app.RequestWithin(t.Context(), inst.bus, time.Second, handle+opWrite, []byte("x"))
	if err != nil {
		return true
	}
	wr, err := fsbroker.UnmarshalDialogReply(ack)
	return err == nil && !wr.Granted
}

func bindTo(t *testing.T, inst *App, svc *fsbroker.Service, path string) {
	t.Helper()
	inst.saveFile(false)
	resolveOnce(t, svc, path)
	drainFile(t, inst)
	require.True(t, inst.fileBound())
}

// ---------------------------------------------------------------------------
// The kept document
// ---------------------------------------------------------------------------

func TestRestore_AnUnreadableDocumentIsNeverWrittenOver(t *testing.T) {
	st := &memStore{doc: "weeks of notes", getErr: errors.New("timeout")}
	inst := restoring(t, st)
	inst.restore()
	inst.applyRestore()
	assert.Equal(t, codeRestoreFailed, worstOf(t, inst, sourceRestore).Code)

	inst.src = "x"
	settlePersist(t, inst)
	require.NoError(t, inst.Unmount(nil))
	assert.Equal(t, "weeks of notes", st.kept())
	assert.Equal(t, "x", inst.src)
}

func TestRestore_TypingAheadOfItLosesNeitherText(t *testing.T) {
	st := &memStore{doc: "weeks of notes"}
	inst := restoring(t, st)
	inst.src = "x"
	settlePersist(t, inst)
	assert.Equal(t, "weeks of notes", st.kept(), "nothing is written while the restore is out")

	inst.restore()
	inst.applyRestore()
	assert.Equal(t, "x", inst.src)
	assert.Equal(t, codeRestoreLate, worstOf(t, inst, sourceRestore).Code)
	inst.src = "xy"
	settlePersist(t, inst)
	require.NoError(t, inst.Unmount(nil))
	assert.Equal(t, "weeks of notes", st.kept())
}

func TestRestore_AnUntouchedWindowTakesTheDocumentAndAutosaves(t *testing.T) {
	st := &memStore{doc: "notes"}
	inst := restoring(t, st)
	inst.restore()
	inst.applyRestore()
	assert.Equal(t, "notes", inst.src)
	assert.False(t, inst.dirty())
	assert.True(t, inst.rebindSrc)

	inst.src = "notes, more"
	settlePersist(t, inst)
	assert.Equal(t, "notes, more", st.kept())
}

// A window closed before its restore was applied still decides by it.
func TestRestore_UnmountWaitsForIt(t *testing.T) {
	st := &memStore{doc: ""}
	inst := restoring(t, st)
	inst.src = "typed"
	inst.restore()
	require.NoError(t, inst.Unmount(nil))
	assert.Equal(t, "typed", st.kept(), "nothing was kept, so the typed text is")
}

func TestFile_AnOpenedEmptyFileReachesTheStore(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	st := &memStore{doc: "old"}
	inst.store = st
	inst.src, inst.saved, inst.persistedSrc = "old", "old", "old"

	path := filepath.Join(t.TempDir(), "empty.md")
	require.NoError(t, os.WriteFile(path, nil, 0o644))
	openAndFollow(t, inst, svc, path)
	settlePersist(t, inst)
	assert.Empty(t, st.kept())
}

// ---------------------------------------------------------------------------
// Save as
// ---------------------------------------------------------------------------

func TestFile_ARefusedSaveAsKeepsTheSaveTarget(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	dir := t.TempDir()
	inst.src = "# d\n"
	bindTo(t, inst, svc, filepath.Join(dir, "good.md"))
	bound := inst.writeHandle

	inst.src = "# d2\n"
	inst.saveFile(true)
	resolveOnce(t, svc, filepath.Join(dir, "missing", "x.md"))
	drainFile(t, inst)
	assert.Equal(t, codeSaveFailed, worstOf(t, inst, sourceFile).Code)
	assert.Equal(t, bound, inst.writeHandle)
	assert.Equal(t, "good.md", inst.boundName)

	inst.saveFile(false)
	drainFile(t, inst)
	got, err := os.ReadFile(filepath.Join(dir, "good.md"))
	require.NoError(t, err)
	assert.Equal(t, "# d2\n", string(got))
}

func TestFile_ASaveAsGivesThePreviousTargetBack(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	dir := t.TempDir()
	inst.src = "# d\n"
	bindTo(t, inst, svc, filepath.Join(dir, "a.md"))
	before := inst.writeHandle

	inst.saveFile(true)
	resolveOnce(t, svc, filepath.Join(dir, "b.md"))
	drainFile(t, inst)
	require.NotEqual(t, before, inst.writeHandle)
	assert.Eventually(t, func() bool { return refusesWrite(t, inst, before) }, 2*time.Second, 10*time.Millisecond)

	inst.src = "# d2\n"
	inst.saveFile(false)
	drainFile(t, inst)
	assert.False(t, inst.dirty(), "the new target still takes a save")
}

// ---------------------------------------------------------------------------
// Open and snapshot load
// ---------------------------------------------------------------------------

func TestFile_TextTypedDuringAnOpenIsKept(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	path := filepath.Join(t.TempDir(), "in.md")
	require.NoError(t, os.WriteFile(path, []byte("incoming"), 0o644))

	inst.openFile()
	inst.src = "typed meanwhile"
	resolveOnce(t, svc, path)
	drainFile(t, inst)
	assert.Equal(t, "typed meanwhile", inst.src)
	assert.False(t, inst.followActive)
	assert.Contains(t, inst.status, "kept what you typed")

	// The refusal armed the second click.
	openAndFollow(t, inst, svc, path)
	assert.Equal(t, "incoming", inst.src)
}

func TestSnapshotLoad_TextTypedMeanwhileIsKept(t *testing.T) {
	inst := &App{}
	fsys := fstest.MapFS{"a.md": {Data: []byte("# a\n")}}
	inst.requestSnapshotLoad(fsys, "docs", testRef, "a.md")
	inst.src = "typed meanwhile"
	drainLoadUntil(t, inst)
	assert.Equal(t, "typed meanwhile", inst.src)
	assert.Contains(t, inst.status, "kept what you typed")

	inst.requestSnapshotLoad(fsys, "docs", testRef, "a.md")
	drainLoadUntil(t, inst)
	assert.Equal(t, "# a\n", inst.src, "the refusal armed the second click")
}

func TestDiscardConfirm_HoldsForOneGestureAndNotForLong(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	fsys := fstest.MapFS{"a.md": {Data: []byte("# a\n")}, "b.md": {Data: []byte("# b\n")}}
	inst.src = "unsaved"

	inst.openFile()
	inst.clearDiscardConfirm()
	inst.requestSnapshotLoad(fsys, "docs", testRef, "a.md")
	assert.Empty(t, inst.files.loadKey, "armed by Open, not by this file")
	inst.requestSnapshotLoad(fsys, "docs", testRef, "b.md")
	assert.Empty(t, inst.files.loadKey, "armed by a.md, not by b.md")

	inst.openFile()
	inst.clearDiscardConfirm()
	require.True(t, inst.discardArmed(discardOpen), "a frame does not disarm it")
	inst.confirmDiscardAt = inst.confirmDiscardAt.Add(-discardConfirmFor)
	inst.clearDiscardConfirm()
	inst.openFile()
	assert.Empty(t, svc.Pending(), "an old confirmation raises no dialog")
	assert.Equal(t, "unsaved", inst.src)
}

func TestFile_NonUTF8IsRefused(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	latin1 := "caf\xe9\n"
	path := filepath.Join(t.TempDir(), "latin1.md")
	require.NoError(t, os.WriteFile(path, []byte(latin1), 0o644))
	inst.openFile()
	resolveOnce(t, svc, path)
	drainFile(t, inst)
	assert.Empty(t, inst.src)
	assert.False(t, inst.followActive)
	e := worstOf(t, inst, sourceFile)
	assert.Equal(t, codeOpenFailed, e.Code)
	assert.Contains(t, e.CauseText, "not UTF-8")

	inst = &App{}
	inst.requestSnapshotLoad(fstest.MapFS{"l.md": {Data: []byte(latin1)}}, "docs", testRef, "l.md")
	drainLoadUntil(t, inst)
	assert.Empty(t, inst.src)
	assert.Contains(t, worstOf(t, inst, sourceLoad).CauseText, "not UTF-8")
}

// A change made while the open is still being put together is neither missed
// nor dropped with the state it was filed in.
func TestFile_FollowSeesAChangeMadeDuringTheOpen(t *testing.T) {
	for _, op := range []string{".watch", opRead} {
		t.Run(strings.TrimPrefix(op, "."), func(t *testing.T) {
			inst, svc, cleanup := newFileSetup(t)
			defer cleanup()
			path := filepath.Join(t.TempDir(), "a.md")
			require.NoError(t, os.WriteFile(path, []byte("v1"), 0o644))
			var once sync.Once
			inst.bus = &hookBus{BusI: inst.bus, after: func(subject string) {
				if strings.HasPrefix(subject, fsbroker.HandleSubjectPrefix) && strings.HasSuffix(subject, op) {
					once.Do(func() {
						assert.NoError(t, os.WriteFile(path, []byte("v2"), 0o644))
						time.Sleep(50 * time.Millisecond) // the event arrives before the open lands
					})
				}
			}}
			openAndFollow(t, inst, svc, path)
			drainFollowUntil(t, inst, "the change", func() bool { return inst.src == "v2" })
		})
	}
}

// awaitFileResult waits for a gesture to finish without applying it, as at
// the end of the frame it finished in.
func awaitFileResult(t *testing.T, inst *App) {
	t.Helper()
	require.Eventually(t, func() bool {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		return inst.fileDone
	}, 2*time.Second, time.Millisecond)
}

func TestFile_ASaveDoesNotOverrunAnOpenThatJustFinished(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.md"), filepath.Join(dir, "b.md")
	require.NoError(t, os.WriteFile(b, []byte("doc B"), 0o644))
	inst.src = "doc A"
	bindTo(t, inst, svc, a)

	inst.openFile()
	resolveOnce(t, svc, b)
	awaitFileResult(t, inst)
	inst.saveFile(false)
	inst.mu.Lock()
	busy := inst.fileBusy
	inst.mu.Unlock()
	assert.False(t, busy, "the save waits for the open to be applied")
	drainFile(t, inst)
	assert.Equal(t, "doc B", inst.src)
	assert.False(t, inst.fileBound())
}

// An open nobody applied ends its follow with the window.
func TestFile_UnmountClosesAnOpenNotYetApplied(t *testing.T) {
	inst, svc, cleanup := newFileSetup(t)
	defer cleanup()
	path := filepath.Join(t.TempDir(), "a.md")
	require.NoError(t, os.WriteFile(path, []byte("v1"), 0o644))
	inst.openFile()
	resolveOnce(t, svc, path)
	awaitFileResult(t, inst)
	require.NotNil(t, inst.fileRes.follow)
	handle := inst.fileRes.follow.handle
	require.NoError(t, inst.Unmount(nil))
	_, err := inst.readHandle(handle)
	assert.Error(t, err)
}
