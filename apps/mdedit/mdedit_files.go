package mdedit

// The files pane: browse lading snapshots (ADR-0198's fs snapshot store,
// through ADR-0200's fsbrowser widget — this app is the widget's third host
// after tally and play) and load a file into the buffer.
//
// The source is a SNAPSHOT, pinned and read-only: activating a file loads its
// snapshotted bytes through the same dirty guard Open uses, the loaded
// document is not file-bound (saving it means Save as, through the Powerbox),
// and there is no follow — the snapshot cannot change. The first cut browses
// each mount's LATEST snapshot only; snapshot archaeology is tally's job.
// deferred: a snapshot picker, if reading old snapshots in the editor turns
// out to be wanted.
//
// The connection is lazy — nothing connects until the pane is first shown —
// and its failure renders as a hint inside the pane while the rest of the app
// stays untouched. Directory listings read on the render thread through
// ladingview.Locked (tally's arrangement; ADR-0198 calls the surface
// batch-shaped); only file loads leave the frame, on a lane.

import (
	"context"
	"fmt"
	"io/fs"
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingview"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fsbrowser"
)

const (
	// filesFallbackPaneH stands in before the pane probe reports, for the
	// same reason the outline's does: without SOME height the browser's
	// etable takes the interpreter's auto-fit cap.
	filesFallbackPaneH = float32(360)

	// maxSnapshotDocBytes bounds a load. An editor buffer is not a place for
	// a blob; past this the pane refuses with the size in the status.
	maxSnapshotDocBytes = int64(4 << 20)

	// filesMountSlackPx is what the picker leaves of the panel's width for
	// its own frame; filesMountMinPx is the least it takes in a narrow panel.
	filesMountSlackPx = float32(8)
	filesMountMinPx   = float32(80)
	// filesRefreshPx is what it leaves for the Refresh button beside it.
	filesRefreshPx = float32(100)

	// filesConnectTimeout bounds the lazy connect and the mount listing.
	filesConnectTimeout = 15 * time.Second
)

const (
	tipFiles = "Browse the lading snapshot store (boxer fs snapshot) and load a file into the editor. Read-only: the source is a pinned snapshot, so a loaded document is not bound to any file — Save as gives it one."

	tipFilesRefresh = "Read the list of folders and their latest snapshots again."

	tipFilesMount = "Which mount to browse, at its latest snapshot. Names come from the mount policy; unnamed mounts show their id."

	tipFileSnapshot = "The snapshot entry this document was loaded from (mount:path). A snapshot is pinned and read-only — the document is not bound to any file, and the first Save asks where."
)

// filesState is the pane's own state, one field on App.
type filesState struct {
	conn   bgjob.Keyed[*storeConn]
	mounts bgjob.Keyed[[]mountRow]
	load   bgjob.Keyed[string]

	// mountKey pins the selection across mount-list refreshes; "" means the
	// first mount.
	mountKey string

	st    fsbrowser.State
	paneH float32

	// One load at a time: key identifies it into the lane, label is what the
	// document will be called once it lands.
	loadKey   string
	loadLabel string
	// loadFS and loadPath are the snapshot and path of the load, which the
	// landed document's images are read from; loadRef names the snapshot.
	loadFS   fs.FS
	loadPath string
	loadRef  snapshotRef
	// loadBase is the text the load was asked to replace, so edits made
	// while it ran are kept. loadHanded marks a handover's load, whose base
	// is the text the launch carried.
	loadBase   string
	loadHanded bool
	// loadLocation is a handover's location, queued again when its text
	// lands (mdedit_link.go).
	loadLocation string
}

// renderFiles draws the pane: the mount picker, the browser, and whatever a
// pending load has to say. Callers own the enclosing panel.
func (inst *App) renderFiles() {
	f := &inst.files

	// The lazy connect. The lane caches success forever (dispose closes it if
	// superseded) and failure until retried.
	sc, done, cerr, busy := f.connect()
	switch {
	case busy:
		c.RequestRepaint()
		c.Label("Connecting to the snapshot store…").Selectable(false).Send()
		return
	case !done:
		return
	case cerr != nil:
		// The hint, not a modal: the pane explains itself and the app is
		// otherwise unaffected.
		inst.board().Check(sourceStore, cerr, problems.Problem{Code: codeStoreUnreachable, Anchor: anchorFiles,
			Message: "The snapshot store is not available."})
		inst.renderFilesBadge()
		renderEmptyState(icons.PhFolderDashed, "No snapshot store",
			"This desktop has no store for copies of folders, or it did not answer. Retry asks again. The help (F1) says how one is set up; writing and saving need none.")
		if c.Button(inst.ids.PrepareStr("files-retry"), c.Atoms().Text("Retry").Keep()).
			Small().SendResp().HasPrimaryClicked() {
			f.conn.Invalidate()
		}
		return
	}

	inst.board().Clear(sourceStore)
	rows, done, merr, busy := f.mounts.Demand("mounts", func(ctx context.Context) ([]mountRow, error) {
		cctx, cancel := context.WithTimeout(ctx, filesConnectTimeout)
		defer cancel()
		return sc.listMounts(cctx)
	})
	switch {
	case busy:
		// The standard job row: a store that does not answer can be given
		// up on, and the Retry below is the way back.
		bgjobrow.Render(bgjobrow.Input{
			Job:      &f.mounts,
			Ids:      inst.ids,
			ScopeKey: "files-mounts",
			Cancel:   true,
			Note:     "listing mounts…",
		})
		return
	case !done:
		return
	case merr != nil:
		inst.board().Check(sourceMounts, merr, problems.Problem{Code: codeMountsUnlisted, Anchor: anchorFiles,
			Message: "The snapshot store did not list its mounts. Press Retry to ask again."})
		inst.renderFilesBadge()
		renderEmptyState(icons.PhFolderDashed, "The store did not list its mounts", "Retry asks again; the badge above says why.")
		if c.Button(inst.ids.PrepareStr("files-mounts-retry"), c.Atoms().Text("Retry").Keep()).
			Small().SendResp().HasPrimaryClicked() {
			f.mounts.Invalidate()
		}
		return
	}
	inst.board().Clear(sourceMounts)
	if len(rows) == 0 {
		renderEmptyState(icons.PhFolderDashed, "No snapshots yet",
			"A snapshot is a stored copy of a folder. Exporting from a chat makes one; the help (F1) says how to take one of a folder.")
		inst.renderFilesRefresh()
		return
	}

	var row mountRow
	for range c.Horizontal().KeepIter() {
		row = inst.pickMount(rows)
		inst.renderFilesRefresh()
	}
	snap, ok := row.latest()
	if !ok {
		renderEmptyState(icons.PhFolderDashed, "No complete snapshot",
			"No snapshot of it has finished writing. One still being written is not listed.")
		return
	}
	fsys, verr := sc.view(row.id, snap.Snap)
	inst.board().Check(sourceSnapshot, verr, problems.Problem{Code: codeSnapshotNotViewable, Anchor: anchorFiles,
		Message: "The newest snapshot of the mount could not be opened for browsing."})
	if verr != nil {
		inst.renderFilesBadge()
		c.Label("The snapshot could not be opened; the badge says why.").Send()
		return
	}
	inst.renderFilesBadge()

	// A pending load: poll it here (the pane is where the gesture lives) and
	// keep frames coming while it runs. The APPLY happens in renderBody's
	// drain, before the source pane renders — a rebind issued from this pane
	// would miss the frame's databinding override.
	if f.loadKey != "" {
		c.RequestRepaint()
	}

	if _, h, ok := c.CapturePaneSize(inst.paneProbeSeq("files-pane")); ok && h > 0 {
		f.paneH = h
	}
	paneH := f.paneH
	if paneH <= 0 {
		paneH = filesFallbackPaneH
	}

	res := fsbrowser.Render(fsbrowser.Input{
		Ids:      inst.ids,
		ScopeKey: "files",
		FS:       fsys,
		// The picker above names the mount; the breadcrumb starts at its
		// root, so a long mount name is not drawn twice.
		RootLabel: "latest",
		CacheKey:  fmt.Sprintf("%x@%d", row.id.Value(), snap.Snap.UnixNano()),
		State:     &f.st,
		Mode:      fsbrowser.ModeList,
		Striped:   true,
		MaxHeight: paneH,
		// Spanning the panel, the name column giving way: fixed columns
		// wider than the panel would push it past the window's edge.
		FillWidth: true,
	})
	inst.board().Check(sourceBrowse, res.Err, problems.Problem{Code: codeFolderUnlisted, Anchor: anchorFiles,
		Message: "The folder could not be listed."})
	if res.Activated >= 0 && res.Activated < len(res.Rows) {
		e := res.Rows[res.Activated]
		if !e.IsDir {
			inst.requestSnapshotLoad(fsys, row.label(), snapshotRef{mount: row.id, snap: snap.Snap}, e.Path)
		}
	}
}

// renderFilesRefresh is the way to a snapshot taken since the list was read:
// the lane keeps its first answer until it is invalidated.
func (inst *App) renderFilesRefresh() {
	if c.Button(inst.ids.PrepareStr("files-refresh"), c.Atoms().Text("Refresh").Keep()).
		Small().HoverText(tipFilesRefresh).SendResp().HasPrimaryClicked() {
		inst.files.mounts.Invalidate()
	}
}

// pickMount renders the mount picker and resolves the pinned selection
// against the current rows: the picked mount when it still exists, else the
// first.
func (inst *App) pickMount(rows []mountRow) (row mountRow) {
	f := &inst.files
	sel := 0
	for i := range rows {
		if fmt.Sprintf("%016x", rows[i].id.Value()) == f.mountKey {
			sel = i
			break
		}
	}
	row = rows[sel]
	for range c.HoverText(tipFilesMount).KeepIter() {
		// Fitted to the panel and truncated, with no label beside it (the
		// tooltip says what it picks): a mount is named by its policy, a chat
		// export by its conversation's title, and content wider than the
		// panel grows it under the preview.
		for range c.ComboBox(inst.ids.PrepareStr("files-mount"),
			c.WidgetText().Text("").Keep(),
			c.WidgetText().Text(row.label()).Keep()).
			Width(max(inst.filesInnerWidth()-filesMountSlackPx-filesRefreshPx, filesMountMinPx)).Truncate().
			KeepIter() {
			for i := range rows {
				clicked := c.Button(inst.ids.PrepareStr("fm-"+fmt.Sprintf("%016x", rows[i].id.Value())),
					c.Atoms().Text(rows[i].label()).Keep()).
					Frame(false).
					Selected(i == sel).
					SendResp().HasPrimaryClicked()
				if clicked {
					f.mountKey = fmt.Sprintf("%016x", rows[i].id.Value())
				}
			}
		}
	}
	return
}

// requestSnapshotLoad routes an activation through the shared replace guard
// (the two-click arming Open uses — a snapshot load replaces the buffer the
// same way) and starts the read on a lane. fsys is a Locked view, safe from
// the lane's goroutine.
func (inst *App) requestSnapshotLoad(fsys fs.FS, label string, ref snapshotRef, path string) {
	if !inst.confirmReplace(snapshotLoadKey(ref, path), "activate again to discard them") {
		return
	}
	inst.handedSnap = nil
	inst.startSnapshotLoad(fsys, label+":"+path+" @ latest", ref, path)
}

// cancelSnapshotLoad drops a load in flight: another document replaced the
// buffer, and the load would replace that one when it landed.
func (inst *App) cancelSnapshotLoad() {
	f := &inst.files
	if f.loadKey != "" {
		f.load.Invalidate()
	}
	f.loadKey, f.loadLabel, f.loadFS, f.loadPath, f.loadRef = "", "", nil, "", snapshotRef{}
	f.loadBase, f.loadHanded, f.loadLocation = "", false, ""
	inst.handedSnap = nil
}

// snapshotLoadKey names the load of path from the snapshot ref names.
func snapshotLoadKey(ref snapshotRef, path string) (key string) {
	return fmt.Sprintf("%016x@%d:%s", ref.mount.Value(), ref.snap.UnixNano(), path)
}

// startSnapshotLoad starts the read of path from fsys, the snapshot ref
// names, on the lane; drainSnapshotLoad lands it as the document called label.
func (inst *App) startSnapshotLoad(fsys fs.FS, label string, ref snapshotRef, path string) {
	f := &inst.files
	f.loadKey = snapshotLoadKey(ref, path)
	f.loadLabel = label
	f.loadFS, f.loadPath, f.loadRef = fsys, path, ref
	f.loadBase, f.loadHanded = inst.src, false
	inst.setStatus("loading " + path + "…")
	// Kick off the load now; the render path polls the result.
	_, _, _, _ = f.load.Demand(f.loadKey, func(ctx context.Context) (string, error) {
		h, err := ladingview.ReadHead(fsys, path, maxSnapshotDocBytes, 0)
		if err != nil {
			return "", err
		}
		if h.IsDir {
			return "", eb.Build().Str("path", path).Errorf("mdedit: a directory cannot be loaded")
		}
		if h.Truncated {
			return "", eb.Build().Str("path", path).Int64("size", h.Size).Int64("cap", maxSnapshotDocBytes).
				Errorf("mdedit: file exceeds the editor's size cap")
		}
		return documentText(h.Data)
	})
}

// drainSnapshotLoad lands a finished load, called from renderBody BEFORE the
// panes — the rebind's databinding override needs the editor's emit after it
// in the same frame. Free of c.* calls, so the flow is drivable from plain
// tests; the pane keeps frames coming while a load runs.
func (inst *App) drainSnapshotLoad() {
	f := &inst.files
	// Landing under a running save would bind the saved document's file to
	// this one; the load waits, and an Open that lands first cancels it.
	if f.loadKey == "" || inst.fileUnsettled() {
		return
	}
	text, done, err, busy := f.load.Demand(f.loadKey, nil)
	if busy || !done {
		return
	}
	key, label, base, handed, location := f.loadKey, f.loadLabel, f.loadBase, f.loadHanded, f.loadLocation
	fsys, ref := f.loadFS, f.loadRef
	ref.path = f.loadPath
	inst.cancelSnapshotLoad()
	switch {
	case err != nil && handed:
		inst.reportHandedSnapshot(err)
	case err != nil:
		inst.fail(sourceLoad, problems.Problem{Code: codeLoadFailed, Cause: err,
			Message: "The file was not loaded from the snapshot; the document on screen is unchanged."})
	case handed && inst.src != base:
		// Typed into while the read ran: the edits stay, and the images
		// still come from the snapshot the text was handed with.
		inst.setSnapshotImages(newSnapshotImages(fsys, ref.path, key))
		inst.snapRef = &ref
		inst.setStatus("kept your edits to the handed-over text; its images come from " + label)
	case handed && base != "" && base != text:
		// The handed text already carried edits relative to the snapshot (for
		// example from the notebook window): keep the handed text and attach
		// only the snapshot's images and reference.
		inst.setSnapshotImages(newSnapshotImages(fsys, ref.path, key))
		inst.snapRef = &ref
		inst.setStatus("kept the handed-over edits; its images come from " + label)
	case inst.editedSince(base):
		inst.armDiscard(key, "kept what you typed; "+label+" was not loaded — activate it again to discard your edits")
	default:
		inst.replaceDocument(newDocument{text: text, name: label, snapshot: &ref, images: newSnapshotImages(fsys, ref.path, key)})
		inst.setStatus("loaded " + label)
		// The handed text may have differed from the snapshot's; the
		// location refers to the latter, so it is resolved again over it.
		inst.queueLocation(location)
	}
}

// connect demands the lazy connection. The lane caches success forever
// (dispose closes it if superseded) and failure until retried.
func (f *filesState) connect() (sc *storeConn, done bool, err error, busy bool) {
	return f.conn.Demand("connect", func(ctx context.Context) (*storeConn, error) {
		cctx, cancel := context.WithTimeout(ctx, filesConnectTimeout)
		defer cancel()
		return connectLading(cctx)
	})
}

// snapshotRef names the snapshot a document was read from: its mount and
// instant, which are also its directory in the store's SFTP tree.
type snapshotRef struct {
	mount identifier.TaggedId
	snap  time.Time
	// path is the document's path in the snapshot, what a link to it
	// carries (mdedit_link.go); "" when the document is not one file of it.
	path string
}

// handedSnapshot is the lading snapshot a handed-over document came with
// (ADR-0342 §SD5), and the text the launch carried.
type handedSnapshot struct {
	mount identifier.TaggedId
	snap  time.Time
	path  string
	name  string
	text  string
	// location is the launch's location, applied again once the snapshot's
	// text is in the buffer (ADR-0347 §SD3).
	location string
}

// pollHandedSnapshot connects to the store and starts reading the handed-over
// document from its snapshot, so its images come from there too. The text
// the launch carried stays when the snapshot cannot be read. busy says the
// connection is still being made.
func (inst *App) pollHandedSnapshot() (busy bool) {
	h := inst.handedSnap
	if h == nil {
		return
	}
	sc, done, err, busy := inst.files.connect()
	if busy || !done {
		return busy
	}
	inst.handedSnap = nil
	if err != nil {
		inst.reportHandedSnapshot(err)
		return
	}
	fsys, err := sc.view(h.mount, h.snap)
	if err != nil {
		inst.reportHandedSnapshot(err)
		return
	}
	inst.startHandedLoad(fsys, h)
	return
}

// startHandedLoad reads the handed-over document from fsys, its snapshot.
func (inst *App) startHandedLoad(fsys fs.FS, h *handedSnapshot) {
	inst.startSnapshotLoad(fsys, h.name, snapshotRef{mount: h.mount, snap: h.snap}, h.path)
	inst.files.loadBase, inst.files.loadHanded, inst.files.loadLocation = h.text, true, h.location
}
