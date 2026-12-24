package notebook

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// The follow runs against a real broker over the in-process bus, with the
// caps the manifest declares, and real file-system events: what is most
// likely wrong is the window's belief about the broker.
func newFollowSetup(t *testing.T) (inst *App, svc *fsbroker.Service) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	bus := inprocbus.NewInst(zerolog.Nop())
	bus.SetRequestTimeout(2 * time.Second)
	svc, err := fsbroker.NewService(bus, zerolog.Nop())
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	inst = newApp()
	inst.ioCtx = t.Context()
	inst.bus = bus.NewClient(AppId, manifest.Caps)
	inst.scope, inst.ownScope = lifetime.New(nil), true
	t.Cleanup(func() { _ = inst.Unmount(nil) })
	return
}

// openFollowed opens path by Open file… and waits for the watch to start.
func openFollowed(t *testing.T, inst *App, svc *fsbroker.Service, path string) {
	t.Helper()
	inst.openFile()
	require.Eventually(t, func() bool { return len(svc.Pending()) == 1 }, 2*time.Second, time.Millisecond)
	_, err := svc.Resolve(svc.Pending()[0].Id, path)
	require.NoError(t, err)
	settle(t, inst)
	require.Empty(t, inst.problemText(sourceFileDoor))
	require.Eventually(t, func() bool {
		inst.fol.mu.Lock()
		defer inst.fol.mu.Unlock()
		return inst.fol.unsub != nil
	}, 2*time.Second, time.Millisecond, "the opened file is followed")
}

// framesUntil runs the follow's part of frames until cond holds.
func framesUntil(t *testing.T, inst *App, what string, cond func() bool) {
	t.Helper()
	require.Eventually(t, func() bool {
		inst.drainFollow()
		inst.landDoors()
		return cond()
	}, 5*time.Second, 10*time.Millisecond, what)
}

func sampleBytes(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(samples.FS(), name)
	require.NoError(t, err)
	return b
}

func writeDumpFile(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	mount, err := ladingpublish.MintMount(mountTag)
	require.NoError(t, err)
	var dump bytes.Buffer
	_, _, _, err = ladingdump.WriteTree(t.Context(), treeOf(files), mount, exportPolicy(), &dump)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, dump.Bytes(), 0o644))
}

// A dump that changes on disk is read again, and the notebook that was on
// screen is shown from the new contents.
func TestAFollowedFileIsReloadedOnTheSameNotebook(t *testing.T) {
	inst, svc := newFollowSetup(t)
	minimal, report := sampleBytes(t, "minimal.md"), sampleBytes(t, "report.md")
	path := filepath.Join(t.TempDir(), "two.lading.arrow")
	writeDumpFile(t, path, map[string][]byte{"a.md": minimal, "more/b.md": report})
	openFollowed(t, inst, svc, path)
	require.NoError(t, inst.openInFile("more/b.md"))

	changed := append(append([]byte(nil), report...), "\nA paragraph added on disk.\n"...)
	writeDumpFile(t, path, map[string][]byte{"a.md": minimal, "more/b.md": changed})
	framesUntil(t, inst, "the file is read again", func() bool {
		return inst.doc != nil && bytes.Contains(inst.doc.text, []byte("added on disk"))
	})
	assert.Equal(t, "more/b.md", inst.doc.inFile, "the same notebook is shown again")
	assert.Contains(t, inst.note, "changed on disk")
	assert.Empty(t, inst.problemText(sourceFileDoor))
}

// A window that holds an edit of the file is not reloaded; the note says
// the file changed.
func TestAnEditedFollowedFileIsNotReloaded(t *testing.T) {
	inst, svc := newFollowSetup(t)
	path := filepath.Join(t.TempDir(), "minimal.md")
	minimal := sampleBytes(t, "minimal.md")
	require.NoError(t, os.WriteFile(path, minimal, 0o644))
	openFollowed(t, inst, svc, path)
	changed(t, inst, string(minimal)+"\nMine.\n")

	require.NoError(t, os.WriteFile(path, append(append([]byte(nil), minimal...), "\nMore.\n"...), 0o644))
	framesUntil(t, inst, "the change is noted", func() bool { return strings.Contains(inst.note, "your edits stay") })
	assert.Contains(t, string(inst.doc.text), "Mine.")
	assert.Equal(t, "", inst.doorBusy(), "nothing is read again")
}

// The follow ends when a document of something else takes the window.
func TestTheFollowEndsWithItsDocument(t *testing.T) {
	inst, svc := newFollowSetup(t)
	path := filepath.Join(t.TempDir(), "minimal.md")
	require.NoError(t, os.WriteFile(path, sampleBytes(t, "minimal.md"), 0o644))
	openFollowed(t, inst, svc, path)

	require.NoError(t, inst.openSample("report"))
	assert.False(t, inst.drainFollow())
	inst.fol.mu.Lock()
	defer inst.fol.mu.Unlock()
	assert.Empty(t, inst.fol.handle)
}
