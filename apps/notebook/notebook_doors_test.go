package notebook

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// dialogBus answers the host's file dialogs: a read hands out file, a write
// keeps what it was given. It answers at once; grant false is a dialog the
// person closed.
type dialogBus struct {
	mu    sync.Mutex
	grant bool
	name  string
	file  []byte
	wrote []byte
	asked string
	waits map[string]time.Duration
}

var _ app.BusI = (*dialogBus)(nil)

func (inst *dialogBus) Publish(subject string, payload []byte) (err error) { return }
func (inst *dialogBus) Subscribe(subject string, handler app.MsgHandlerFunc) (unsubscribe func(), err error) {
	return
}

func (inst *dialogBus) Request(ctx context.Context, subject string, payload []byte) (reply []byte, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.waits == nil {
		inst.waits = map[string]time.Duration{}
	}
	if dl, has := ctx.Deadline(); has {
		inst.waits[subject] = time.Until(dl).Round(time.Second)
	}
	const handle = "runtime.fs.handle.h1"
	switch subject {
	case fsbroker.SubjectDialogRead, fsbroker.SubjectDialogWrite:
		if subject == fsbroker.SubjectDialogWrite {
			req, dErr := fsbroker.UnmarshalDialogRequest(payload)
			if dErr != nil {
				return nil, dErr
			}
			inst.asked = req.SuggestedName
		}
		if !inst.grant {
			return fsbroker.MarshalDialogReply(fsbroker.DialogReply{})
		}
		return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: true, HandleSubjectPrefix: handle, DisplayName: inst.name})
	case handle + ".read":
		return inst.file, nil
	case handle + ".write":
		inst.wrote = append([]byte(nil), payload...)
		return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: true})
	}
	return nil, fmt.Errorf("dialogBus: unexpected subject %q", subject)
}

// withDialogs gives a window that was not mounted what the file door needs
// of a host.
func withDialogs(t *testing.T, inst *App, bus *dialogBus) {
	t.Helper()
	inst.ioCtx, inst.bus = t.Context(), bus
	inst.scope, inst.ownScope = lifetime.New(nil), true
}

// settle waits for the file door's round trip and lands it.
func settle(t *testing.T, inst *App) {
	t.Helper()
	require.Eventually(t, func() bool { return inst.doorBusy() == "" }, 60*time.Second, 5*time.Millisecond)
	inst.landDoors()
}

// The notebooks committed with a build are listed by book and path and
// opened with the files their book stores; a page of prose in a book is
// not a notebook.
func TestCommittedNotebooksAreListedAndOpened(t *testing.T) {
	t.Cleanup(egui2test.Install())
	const book = "doors-test"
	require.NoError(t, appbook.RegisterBook(app.KindNotebooklet, book, samples.FS(), []app.TopicT{app.TopicData}))

	inst := newApp()
	list, err := query[Committed](t, inst.Operations(), opListCommitted)
	require.NoError(t, err)
	var mine []string
	for _, n := range list.Notebooks {
		if n.Book == book {
			mine = append(mine, n.Path)
		}
	}
	assert.Contains(t, mine, "minimal.md")
	assert.Contains(t, mine, "report.md")

	require.NoError(t, command(t, inst.Operations(), opOpenCommitted, OpenCommittedArgs{Book: book, Path: "minimal.md"}))
	doc, err := query[Document](t, inst.Operations(), opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "book "+book+" · minimal.md", doc.Origin)
	read(t, inst)
	ck, err := query[CheckReport](t, inst.Operations(), opCheckNotebook)
	require.NoError(t, err)
	assert.True(t, ck.Sealed, "the book's files are the notebook's: %v", ck.Problems)

	// What no book holds is refused, and the document stays.
	require.Error(t, command(t, inst.Operations(), opOpenCommitted, OpenCommittedArgs{Book: book, Path: "no-such.md"}))
	require.Error(t, command(t, inst.Operations(), opOpenCommitted, OpenCommittedArgs{Book: book}))
	doc, err = query[Document](t, inst.Operations(), opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "minimal.md", doc.Name)
	require.NoError(t, inst.Unmount(nil))
}

// A text file is opened alone, with what that costs said; a file that is
// no notebook is refused with the reason, and a closed dialog asks for
// nothing.
func TestTheFileDoorOpensATextAlone(t *testing.T) {
	t.Cleanup(egui2test.Install())
	text, err := fs.ReadFile(samples.FS(), "minimal.md")
	require.NoError(t, err)

	inst := newApp()
	bus := &dialogBus{grant: true, name: "mine.md", file: text}
	withDialogs(t, inst, bus)
	inst.openFile()
	settle(t, inst)
	require.NotNil(t, inst.doc)
	assert.Equal(t, "file mine.md", inst.doc.origin)
	assert.Contains(t, inst.note, "text alone")
	assert.Empty(t, inst.problemText(sourceFileDoor))
	bus.mu.Lock()
	assert.Equal(t, fsbroker.DialogTimeout, bus.waits[fsbroker.SubjectDialogRead], "the dialog waits on a person")
	bus.mu.Unlock()

	bus.mu.Lock()
	bus.file = []byte("# A page\n\nProse, and no record.\n")
	bus.mu.Unlock()
	inst.openFile()
	settle(t, inst)
	assert.Equal(t, "file mine.md", inst.doc.origin, "the document stays")
	assert.NotEmpty(t, inst.problemText(sourceFileDoor))

	inst.problems.DismissEvents(sourceFileDoor)
	bus.mu.Lock()
	bus.grant = false
	bus.mu.Unlock()
	inst.openFile()
	settle(t, inst)
	assert.Empty(t, inst.problemText(sourceFileDoor), "a closed dialog is no failure")
	require.NoError(t, inst.Unmount(nil))
}

// needsLocal skips the rest of a test where `clickhouse local` is not
// installed: opening an exported file loads it into a scratch store.
// Exporting needs none, so a test exports before it asks.
func needsLocal(t *testing.T) {
	t.Helper()
	store, err := ladinglocal.OpenScratch(t.Context(), exportPolicy().Profile)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	require.NoError(t, err)
	require.NoError(t, store.Close())
}

// A notebook exported to one file is opened from it in another window with
// the results it stores: the file carries what the notebook names.
func TestAnExportedNotebookIsOpenedWithItsResults(t *testing.T) {
	t.Cleanup(egui2test.Install())

	from := newApp()
	bus := &dialogBus{grant: true, name: "report.lading.arrow"}
	withDialogs(t, from, bus)
	require.NoError(t, from.openSample("report"))
	read(t, from)
	require.Empty(t, from.exportable())
	files := notebookFiles(from.nb, from.doc)
	require.Greater(t, len(files), 1, "the report names stored results")
	from.exportFile()
	settle(t, from)
	require.Empty(t, from.problemText(sourceFileDoor))
	assert.Contains(t, from.note, "exported report.md")
	bus.mu.Lock()
	dump := bus.wrote
	assert.Equal(t, "report"+exportSuffix, bus.asked)
	bus.mu.Unlock()
	require.NotEmpty(t, dump)
	require.NoError(t, from.Unmount(nil))

	needsLocal(t)
	to := newApp()
	withDialogs(t, to, &dialogBus{grant: true, name: "report.lading.arrow", file: dump})
	to.openFile()
	settle(t, to)
	require.Empty(t, to.problemText(sourceFileDoor))
	require.NotNil(t, to.doc)
	assert.Equal(t, "file report.lading.arrow · report.md", to.doc.origin)
	read(t, to)
	ck, err := query[CheckReport](t, to.Operations(), opCheckNotebook)
	require.NoError(t, err)
	assert.True(t, ck.Sealed, "the file's results are the notebook's: %v", ck.Problems)
	for p, want := range files {
		got, rErr := fs.ReadFile(to.doc.fsys, p)
		require.NoError(t, rErr, p)
		assert.Equal(t, want, got, p)
	}
	assert.False(t, strings.Contains(to.note, "text alone"))

	// The file is held while the document reads it and let go when the
	// window turns to another.
	require.Len(t, to.doors.held, 1)
	held := to.doors.held[0]
	require.NoError(t, to.openSample("minimal"))
	assert.Empty(t, to.doors.held)
	assert.Nil(t, held.dump)
	require.NoError(t, to.Unmount(nil))
}

// A window with no host has no file dialog: the door says so and does not
// wait.
func TestTheFileDoorNeedsAHost(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	inst.openFile()
	assert.Equal(t, "", inst.doorBusy())
	assert.NotEmpty(t, inst.problemText(sourceFileDoor))
	require.NoError(t, inst.Unmount(nil))
}

// Reading a file says each phase it is in, and a cancelled read stops
// before it searches for notebooks.
func TestReadingAFileReportsItsPhases(t *testing.T) {
	text, err := fs.ReadFile(samples.FS(), "minimal.md")
	require.NoError(t, err)
	var notes []string
	f, err := readNotebookFile(t.Context(), "mine.md", text, func(_ uint64, _ uint64, note string) { notes = append(notes, note) })
	require.NoError(t, err)
	require.NotNil(t, f)
	assert.Empty(t, notes, "a text alone is read at once")

	from := newApp()
	bus := &dialogBus{grant: true, name: "report.lading.arrow"}
	withDialogs(t, from, bus)
	require.NoError(t, from.openSample("report"))
	read(t, from)
	from.exportFile()
	settle(t, from)
	bus.mu.Lock()
	dump := bus.wrote
	bus.mu.Unlock()
	require.NotEmpty(t, dump)
	require.NoError(t, from.Unmount(nil))

	needsLocal(t)
	notes = nil
	f, err = readNotebookFile(t.Context(), "report.lading.arrow", dump, func(_ uint64, _ uint64, note string) { notes = append(notes, note) })
	require.NoError(t, err)
	t.Cleanup(f.close)
	assert.Contains(t, notes, "loading report.lading.arrow into a scratch store")
	assert.Contains(t, notes, "reading the snapshot")
	assert.Contains(t, notes, "looking for notebooks")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = readNotebookFile(ctx, "report.lading.arrow", dump, nil)
	require.Error(t, err, "a cancelled read opens nothing")
}

// The job row reads the door's phase, and Cancel lets go of what the round
// trip opened and says so.
func TestTheDoorRowReadsThePhaseAndCancels(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	job := doorJob{app: inst}
	assert.Equal(t, bgjob.StateIdle, job.Snapshot().State, "no round trip, no row")

	release := make(chan struct{})
	started := make(chan struct{})
	withDialogs(t, inst, &dialogBus{grant: true})
	inst.startDoor(doorOpening, func(ctx context.Context, report bgjob.Reporter) (*fileOpened, string, string, error) {
		report(0, 0, "")
		close(started)
		<-release
		report(1, 4, "looking for notebooks")
		<-ctx.Done()
		return nil, "", "", ctx.Err()
	})
	<-started
	assert.Equal(t, bgjob.StateIdle, job.Snapshot().State, "no row while a dialog is open")
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for job.Snapshot().State != bgjob.StateRunning {
		require.True(t, time.Now().Before(deadline))
		time.Sleep(time.Millisecond)
	}
	snap := job.Snapshot()
	assert.Equal(t, "looking for notebooks", snap.Note)
	assert.InDelta(t, 0.25, snap.Fraction, 1e-6)

	job.Cancel()
	settle(t, inst)
	assert.Contains(t, inst.note, "cancelled")
	assert.Empty(t, inst.problemText(sourceFileDoor), "a cancel is no failure")
	require.NoError(t, inst.Unmount(nil))
}
