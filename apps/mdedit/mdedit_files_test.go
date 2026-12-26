package mdedit

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/fs/lading/ladingsftp/sftptree"
	"github.com/stergiotis/boxer/public/identity/identifier"
)

// testRef is the snapshot the tests' documents are read from.
var testRef = snapshotRef{mount: identifier.TaggedId(0x84000003A3EC7AEA), snap: time.Unix(0, 1761574725307515194)}

// drainLoadUntil pumps drainSnapshotLoad the way frames would, until the
// pending load lands or the deadline passes.
func drainLoadUntil(t *testing.T, inst *App) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		inst.drainSnapshotLoad()
		if inst.files.loadKey == "" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("snapshot load did not land in time")
}

// TestSnapshotLoad_ReplacesTheBufferLikeAnOpen: the loaded document lands the
// Open trio (rebind, checkpoint, autosave carry) plus the snapshot identity.
func TestSnapshotLoad_ReplacesTheBufferLikeAnOpen(t *testing.T) {
	inst := &App{}
	fsys := fstest.MapFS{"notes/readme.md": {Data: []byte("# From the snapshot\n")}}

	inst.requestSnapshotLoad(fsys, "docs", testRef, "notes/readme.md")
	require.NotEmpty(t, inst.files.loadKey, "a clean buffer loads on the first activation")
	drainLoadUntil(t, inst)

	assert.Equal(t, "# From the snapshot\n", inst.src)
	assert.False(t, inst.dirty())
	assert.True(t, inst.rebindSrc, "a loaded buffer is a rebind the editor must be told about")
	assert.True(t, inst.readFromSnapshot)
	assert.Equal(t, "docs:notes/readme.md @ latest", inst.readName)
	assert.False(t, inst.fileBound(), "a snapshot source is not somewhere to save")

	label, tip, show := inst.fileBadge()
	require.True(t, show)
	assert.Equal(t, "docs:notes/readme.md @ latest", label)
	assert.Equal(t, tipFileSnapshot, tip, "the badge states the snapshot contract, not the Powerbox one")
}

// A document read from a snapshot offers the command that mounts that
// snapshot, and no other document does.
func TestASnapshotDocumentOffersItsMountCommand(t *testing.T) {
	inst := &App{}
	_, ok := inst.mountCommand()
	assert.False(t, ok)
	inst.requestSnapshotLoad(fstest.MapFS{"a.md": {Data: []byte("# a\n")}}, "docs", testRef, "a.md")
	drainLoadUntil(t, inst)
	cmd, ok := inst.mountCommand()
	require.True(t, ok)
	assert.Equal(t, sftptree.RcloneMount(testRef.mount, testRef.snap, mountCommandDir), cmd)
	assert.Contains(t, cmd, "/84000003a3ec7aea/"+sftptree.SnapshotName(testRef.snap), "the snapshot read, not latest")

	inst.adoptDocument("# other\n", "other")
	_, ok = inst.mountCommand()
	assert.False(t, ok, "another document has no snapshot behind it")
}

// TestSnapshotLoad_SharesTheOpenGuard: a dirty buffer refuses the first
// activation and arms; the second means it.
func TestSnapshotLoad_SharesTheOpenGuard(t *testing.T) {
	inst := &App{src: "typed, unsaved"}
	fsys := fstest.MapFS{"a.md": {Data: []byte("# a\n")}}

	inst.requestSnapshotLoad(fsys, "docs", testRef, "a.md")
	assert.Empty(t, inst.files.loadKey, "the first activation on a dirty buffer refuses")
	assert.True(t, inst.confirmDiscard)
	assert.Contains(t, inst.status, "unsaved changes")

	// Typing disarms — the standing clearDiscardConfirm rule.
	inst.src = "typed more"
	inst.clearDiscardConfirm()
	assert.False(t, inst.confirmDiscard)

	// Armed and repeated straight after: proceed.
	inst.requestSnapshotLoad(fsys, "docs", testRef, "a.md")
	require.True(t, inst.confirmDiscard)
	inst.requestSnapshotLoad(fsys, "docs", testRef, "a.md")
	require.NotEmpty(t, inst.files.loadKey)
	drainLoadUntil(t, inst)
	assert.Equal(t, "# a\n", inst.src)
}

// TestSnapshotLoad_RefusesAnOversizeFile: the size gate is a refusal with the
// size in it, never a partial load.
func TestSnapshotLoad_RefusesAnOversizeFile(t *testing.T) {
	inst := &App{}
	big := strings.Repeat("x", int(maxSnapshotDocBytes)+1)
	fsys := fstest.MapFS{"big.md": {Data: []byte(big)}}

	inst.requestSnapshotLoad(fsys, "docs", testRef, "big.md")
	require.NotEmpty(t, inst.files.loadKey)
	drainLoadUntil(t, inst)

	assert.Empty(t, inst.src, "no partial load")
	assert.Equal(t, codeLoadFailed, worstOf(t, inst, sourceLoad).Code)
}

// TestSnapshotLoad_EndsAnActiveFollow: the loaded document is a different
// one; following the previous file would reload the wrong text over it.
func TestSnapshotLoad_EndsAnActiveFollow(t *testing.T) {
	inst := &App{followActive: true, diskChanged: true}
	inst.logger = inst.logger.Level(0)
	fsys := fstest.MapFS{"b.md": {Data: []byte("# b\n")}}

	inst.requestSnapshotLoad(fsys, "docs", testRef, "b.md")
	drainLoadUntil(t, inst)

	assert.False(t, inst.followActive)
	assert.False(t, inst.diskChanged)
	assert.Equal(t, "# b\n", inst.src)
}

// TestSnapshotLoad_UnbindsTheSaveTarget: the next Save must ask, not write the
// loaded document over the file the previous one was saved to.
func TestSnapshotLoad_UnbindsTheSaveTarget(t *testing.T) {
	inst := &App{writeHandle: "runtime.fs.handle.x", boundName: "mine.md"}
	fsys := fstest.MapFS{"b.md": {Data: []byte("# b\n")}}

	inst.requestSnapshotLoad(fsys, "docs", testRef, "b.md")
	// A save in flight holds the load: landing under it would bind the saved
	// document's file to this one.
	inst.fileBusy = true
	time.Sleep(20 * time.Millisecond)
	inst.drainSnapshotLoad()
	assert.Empty(t, inst.src)
	assert.True(t, inst.fileBound())

	inst.fileBusy = false
	drainLoadUntil(t, inst)
	assert.Equal(t, "# b\n", inst.src)
	assert.False(t, inst.fileBound())
	label, _, _ := inst.fileBadge()
	assert.Equal(t, "docs:b.md @ latest", label)
}

// A handover's read of its snapshot loads the snapshot's text when the launch
// carried none (or matching text), preserves edits when the launch already
// carried edited text or the person typed while it ran, and cancels on
// switching documents.
func TestAHandedSnapshotReplacesOnlyTheTextItCameWith(t *testing.T) {
	fsys := fstest.MapFS{"artefact.md": {Data: []byte("# From the snapshot\n")}}
	start := func(handedText string) *App {
		inst := &App{}
		inst.adoptDocument(handedText, "handed")
		inst.startHandedLoad(fsys, &handedSnapshot{mount: testRef.mount, snap: testRef.snap, name: "handed", path: "artefact.md", text: handedText})
		return inst
	}

	// Empty launch text: snapshot text loads into the buffer.
	inst := start("")
	drainLoadUntil(t, inst)
	assert.Equal(t, "# From the snapshot\n", inst.src)
	assert.NotNil(t, inst.snapImages)

	// Launch carried edits differing from the snapshot: edits stay, images attach.
	inst = start("# handed\n")
	drainLoadUntil(t, inst)
	assert.Equal(t, "# handed\n", inst.src)
	assert.NotNil(t, inst.snapImages)
	assert.NotNil(t, inst.snapRef)
	assert.Contains(t, inst.status, "kept the handed-over edits")

	// Typed into while the read ran: typed edits stay, images attach.
	inst = start("# From the snapshot\n")
	inst.src = "# handed, and typed into\n"
	drainLoadUntil(t, inst)
	assert.Equal(t, "# handed, and typed into\n", inst.src)
	assert.NotNil(t, inst.snapImages, "the images still come from the snapshot")
	_, ok := inst.mountCommand()
	assert.True(t, ok, "and the snapshot can still be mounted")
	assert.Contains(t, inst.status, "kept your edits")

	// Another document opened meanwhile: cancels the read.
	inst = start("# handed\n")
	inst.adoptDocument("# another\n", "another")
	assert.Empty(t, inst.files.loadKey, "the other document cancelled the read")
	assert.Nil(t, inst.handedSnap)
	inst.drainSnapshotLoad()
	assert.Equal(t, "# another\n", inst.src)
}
