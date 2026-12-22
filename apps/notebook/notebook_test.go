package notebook

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebook/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout/nowplaying"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestTheCatalogRegisters(t *testing.T) {
	require.NoError(t, manifest.Operations.Validate())
	m, ok := app.LookupManifest(AppId)
	require.True(t, ok)
	require.NotNil(t, m.Operations)
	for _, name := range []string{opGetDocument, opCheckNotebook, opSetRecords, opShowView, opShowCell, opReplaceCell, opGetSelection, opOpenSample, opOpenSnapshot, opCollectNotebook, opRunLive, opShowStored, opGetReading, "notebook_state", "notebook_machine"} {
		spec, found := m.Operations.Lookup(name)
		require.True(t, found, name)
		assert.True(t, spec.Agents, name)
	}
}

func query[T any](t *testing.T, h app.OperationsHandlerI, op string) (out T, err error) {
	t.Helper()
	res, err := h.Snapshot().Query(op, nil)
	if err != nil {
		return out, err
	}
	out, dErr := buscodec.Decode[T](res)
	require.NoError(t, dErr)
	return out, nil
}

func command(t *testing.T, h app.OperationsHandlerI, op string, args any) error {
	t.Helper()
	raw, err := buscodec.Encode(args)
	require.NoError(t, err)
	_, err = h.ApplyCommand(app.OperationCall{Writer: "task:t"}, op, raw)
	return err
}

// read polls the window until the text on hand and its stored results are
// read.
func read(t *testing.T, inst *App) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for inst.poll() || inst.cells.loading || (inst.nb != nil && inst.cells.readsNow() == nil) {
		require.True(t, time.Now().Before(deadline), "the notebook was not read in time")
		time.Sleep(2 * time.Millisecond)
	}
}

// changed writes a text as the person.
func changed(t *testing.T, inst *App, text string) {
	t.Helper()
	was, err := inst.setText(thePerson, []byte(text), "")
	require.NoError(t, err)
	require.True(t, was)
}

// A sample is opened with its stored results, and its records worked on: a
// buffer written back changes the record cells alone, and the check then
// names what a run owes.
func TestASampleIsReadCheckedAndItsRecordsSet(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()

	_, err := query[Document](t, h, opGetDocument)
	require.ErrorContains(t, err, "no notebook is open")
	require.ErrorContains(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "nope"}), "no sample of that name")
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))

	doc, err := query[Document](t, h, opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "minimal.md", doc.Name)
	assert.Equal(t, "sample minimal.md", doc.Origin)
	assert.Equal(t, []string{"readings", "totals"}, doc.Records)
	assert.False(t, doc.Edited)

	read(t, inst)
	ck, err := query[CheckReport](t, h, opCheckNotebook)
	require.NoError(t, err)
	assert.True(t, ck.Ready, "%+v", ck)

	// The notebook's own buffer changes nothing.
	nb, err := mdnotebook.Read([]byte(doc.Text))
	require.NoError(t, err)
	sql, err := mdnotebook.Buffer(nb)
	require.NoError(t, err)
	require.NoError(t, command(t, h, opSetRecords, SetRecordsArgs{Sql: sql}))
	same, err := query[Document](t, h, opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, doc.Revision, same.Revision)
	assert.False(t, same.Edited)

	// One statement edited.
	require.NoError(t, command(t, h, opSetRecords, SetRecordsArgs{Sql: strings.Replace(sql, "numbers(24)", "numbers(12)", 1)}))
	edited, err := query[Document](t, h, opGetDocument)
	require.NoError(t, err)
	assert.Greater(t, edited.Revision, doc.Revision)
	assert.True(t, edited.Edited)
	assert.Contains(t, edited.Text, "numbers(12)")
	read(t, inst)
	ck, err = query[CheckReport](t, h, opCheckNotebook)
	require.NoError(t, err)
	assert.False(t, ck.Ready)
	assert.Equal(t, []string{"readings: edited", "totals: reads readings, which was edited since"}, ck.NeedsRun)

	// A buffer no notebook holds, and one that drops a record.
	require.ErrorContains(t, command(t, h, opSetRecords, SetRecordsArgs{Sql: "SELECT {x:Int64} AS a"}), "parameter")
	require.ErrorContains(t, command(t, h, opSetRecords, SetRecordsArgs{Sql: "SELECT 1 AS hours, 1.0 AS mean_ms"}), "does not hold the record readings")

	require.ErrorContains(t, command(t, h, opShowView, ShowViewArgs{View: "both"}), "a view is")
	require.NoError(t, command(t, h, opShowView, ShowViewArgs{View: "changes"}))
	assert.Contains(t, inst.views.open(), "changes")
	require.NoError(t, inst.Unmount(nil))
}

func TestSnapshotRef(t *testing.T) {
	ref, err := parseSnapshotRef("1f@1731500000000000000:reports/w45.md")
	require.NoError(t, err)
	assert.EqualValues(t, 0x1f, ref.mount.Value())
	assert.EqualValues(t, 1731500000000000000, ref.snap.UnixNano())
	assert.Equal(t, "reports/w45.md", ref.path)
	assert.Equal(t, "1f@1731500000000000000:reports/w45.md", ref.String())
	for _, bad := range []string{"", "1f", "1f@12", "zz@12:a.md", "1f@x:a.md", "1f@12:"} {
		_, err = parseSnapshotRef(bad)
		assert.Error(t, err, bad)
	}
}

// storing polls the window until the notebook that is being stored was.
func storing(t *testing.T, inst *App) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for inst.collect.done < inst.collect.seq {
		require.True(t, time.Now().Before(deadline), "storing did not end in time")
		inst.landCollect()
		time.Sleep(2 * time.Millisecond)
	}
}

// Storing publishes the notebook with the results on screen under the tier
// the caller states, with nothing run, and the window holds the snapshot
// that was written. The server and the store's write path are stood in for:
// what is checked is what the window asks of them.
func TestStoringPublishesWhatIsOnScreenUnderTheStatedTier(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	require.ErrorContains(t, command(t, h, opCollectNotebook, CollectArgs{Tier: "AMBER"}), "no notebook is open")
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	read(t, inst)
	require.ErrorContains(t, command(t, h, opCollectNotebook, CollectArgs{Tier: "AMBER"}), "no bus")

	var asked []string
	inst.run = storedServer(t, []byte(strings.Replace(string(sampleText(t, "minimal")), "numbers(24)", "numbers( 24 )", 1)), samples.FS(), "", &asked)
	var published []ladingpublish.Request
	inst.publish = func(req ladingpublish.Request) (ladingpublish.Result, error) {
		published = append(published, req)
		return ladingpublish.Result{Mount: 0x2a, SnapNanos: 1731500000000000000, ExpiresNanos: 1734092000000000000, Files: uint64(len(req.Files))}, nil
	}
	require.ErrorContains(t, command(t, h, opCollectNotebook, CollectArgs{Tier: "secret"}), "a tier is")

	// An edited query has no current result, so there is nothing to store
	// until it was run.
	sql, err := mdnotebook.Buffer(inst.nb)
	require.NoError(t, err)
	require.NoError(t, command(t, h, opSetRecords, SetRecordsArgs{Sql: strings.Replace(sql, "numbers(24)", "numbers( 24 )", 1)}))
	read(t, inst)
	require.ErrorContains(t, command(t, h, opCollectNotebook, CollectArgs{Tier: "green"}), "2 queries need running first")
	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	require.Len(t, asked, 2, "each query is computed once")
	assert.True(t, strings.HasSuffix(asked[0], "FORMAT ArrowStream"), asked[0])

	require.NoError(t, command(t, h, opCollectNotebook, CollectArgs{Tier: "green"}))
	storing(t, inst)
	require.Empty(t, inst.collect.lastErr)
	assert.Len(t, asked, 2, "storing runs nothing")
	require.Len(t, published, 1)
	req := published[0]
	assert.EqualValues(t, agentrun.TierGreen, req.Tier)
	assert.False(t, req.Confined)
	assert.Zero(t, req.Mount, "the first time mints a mount")
	assert.Equal(t, "minimal", req.Name)

	// What was published is a sealed notebook: its text at the root, its
	// blobs beside it.
	tree := fstest.MapFS{}
	for _, f := range req.Files {
		tree[f.Path] = &fstest.MapFile{Data: f.Data}
	}
	require.Contains(t, tree, "minimal.md")
	require.Len(t, tree, 3)
	nb, err := mdnotebook.Read(tree["minimal.md"].Data)
	require.NoError(t, err)
	ld := mdnotebook.Load(nb, tree)
	defer ld.Release()
	assert.Empty(t, mdnotebook.Problems(nb, ld))
	assert.Empty(t, ld.Stale)
	assert.Contains(t, string(tree["minimal.md"].Data), "numbers( 24 )")
	for _, ref := range nb.Records {
		assert.False(t, ref.At.IsZero(), "%s states when it was computed", ref.Name)
	}

	// The window holds the snapshot, in place, and writes its mount the next
	// time.
	assert.Nil(t, inst.opening)
	assert.Equal(t, "snapshot 2a@1731500000000000000:minimal.md", inst.doc.origin)
	assert.False(t, inst.doc.edited)
	read(t, inst)
	assert.Equal(t, phaseStored, inst.observePhase())
	assert.Contains(t, inst.note, "Stored until")
	assert.EqualValues(t, 0x2a, inst.collect.mount)
	assert.Empty(t, inst.kept.docs)
	inst.syncDoc()
	assert.False(t, inst.doc.edited, "holding the snapshot is no edit")

	// A publish the store refuses is said so, and the notebook stays.
	inst.publish = func(ladingpublish.Request) (ladingpublish.Result, error) {
		return ladingpublish.Result{}, &ladingpublish.RefusedError{Result: ladingpublish.Result{Refused: true, Reason: "the tier is above the store's ceiling"}}
	}
	require.NoError(t, command(t, h, opCollectNotebook, CollectArgs{Tier: "RED"}))
	storing(t, inst)
	assert.Contains(t, inst.collect.lastErr, "above the store's ceiling")
	// The person reads it on the board, as an event that stays until
	// dismissed; the earlier outcome note is let go.
	ev, ok := inst.problems.Snapshot().Source(sourceCollect).Worst()
	require.True(t, ok)
	assert.Equal(t, codeCollectFailed, ev.Code)
	assert.Equal(t, problems.LifeEvent, ev.Life)
	assert.Contains(t, ev.CauseText, "above the store's ceiling")
	assert.Empty(t, inst.note)
	require.True(t, inst.problems.Dismiss(ev.Id))
	assert.True(t, inst.problems.Snapshot().Empty())
	assert.Equal(t, "snapshot 2a@1731500000000000000:minimal.md", inst.doc.origin)
	require.NoError(t, inst.Unmount(nil))
}

// A launch config opens the notebook it carries: a text alone is shown
// with no stored result, a snapshot is opened with the text that came
// along kept for when it lands, and bytes that do not decode fail the open.
func TestALaunchConfigHandsANotebookOver(t *testing.T) {
	t.Cleanup(egui2test.Install())
	text, err := fs.ReadFile(samples.FS(), "minimal.md")
	require.NoError(t, err)

	inst := newApp()
	handed, err := inst.handOver(nil)
	require.NoError(t, err)
	assert.False(t, handed)
	_, err = inst.handOver([]byte("not a launch config"))
	require.ErrorContains(t, err, "decode launch config")

	raw, err := buscodec.Encode(launchcfg.NotebookLaunch{Text: string(text), Name: "draft.md"})
	require.NoError(t, err)
	handed, err = inst.handOver(raw)
	require.NoError(t, err)
	require.True(t, handed)
	doc, err := query[Document](t, inst.Operations(), opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "draft.md", doc.Name)
	assert.Equal(t, "handed over as draft.md", doc.Origin)
	read(t, inst)
	ck, err := query[CheckReport](t, inst.Operations(), opCheckNotebook)
	require.NoError(t, err)
	assert.False(t, ck.Ready, "the text has no file beside it: nothing it stores is found")
	assert.NotEmpty(t, ck.Stored)
	require.NoError(t, inst.Unmount(nil))

	other := newApp()
	raw, err = buscodec.Encode(launchcfg.NotebookLaunch{Text: "edited", Mount: 0x2a, SnapNanos: 1731500000000000000, Path: "reports/./w45.md"})
	require.NoError(t, err)
	handed, err = other.handOver(raw)
	require.NoError(t, err)
	require.True(t, handed)
	require.NotNil(t, other.opening)
	assert.Equal(t, "2a@1731500000000000000:reports/w45.md", other.opening.String())
	assert.Equal(t, "edited", other.handed)
	assert.Equal(t, "w45.md", other.handedName)
	assert.Nil(t, other.doc, "the snapshot is read first")
}

// A committed notebook is handed over by its place in a registered book,
// so the window reads what the book stores beside the text (ADR-0415 §SD5).
func TestACommittedNotebookIsHandedOverWithItsStoredResults(t *testing.T) {
	t.Cleanup(egui2test.Install())
	const book = "handover-test"
	require.NoError(t, appbook.RegisterBook(app.KindNotebooklet, book, samples.FS(), []app.TopicT{app.TopicData}))
	text, err := fs.ReadFile(samples.FS(), "minimal.md")
	require.NoError(t, err)

	inst := newApp()
	raw, err := buscodec.Encode(launchcfg.NotebookLaunch{Text: string(text), Name: "minimal.md", Book: book, Path: "minimal.md"})
	require.NoError(t, err)
	handed, err := inst.handOver(raw)
	require.NoError(t, err)
	require.True(t, handed)
	doc, err := query[Document](t, inst.Operations(), opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "book "+book+" · minimal.md", doc.Origin)
	read(t, inst)
	ck, err := query[CheckReport](t, inst.Operations(), opCheckNotebook)
	require.NoError(t, err)
	assert.True(t, ck.Ready, "the book's files are the notebook's: %+v", ck)

	// The window is named again by the book, not by a copy of the text.
	inst.touched = true
	cfg, dirty, err := inst.ComposeWorkingset()
	require.NoError(t, err)
	require.True(t, dirty)
	kept, err := buscodec.Decode[launchcfg.NotebookLaunch](cfg)
	require.NoError(t, err)
	assert.Equal(t, book, kept.Book)
	assert.Equal(t, "minimal.md", kept.Path)
	assert.Empty(t, kept.Text, "an unedited committed notebook is named, not copied")
	require.NoError(t, inst.Unmount(nil))

	// A book this build does not hold leaves the text, and says so.
	other := newApp()
	raw, err = buscodec.Encode(launchcfg.NotebookLaunch{Text: string(text), Name: "minimal.md", Book: "no-such-book", Path: "minimal.md"})
	require.NoError(t, err)
	handed, err = other.handOver(raw)
	require.NoError(t, err)
	require.True(t, handed)
	doc, err = query[Document](t, other.Operations(), opGetDocument)
	require.NoError(t, err)
	assert.Equal(t, "handed over as minimal.md", doc.Origin)
	assert.NotEmpty(t, other.problemText(sourceHandOver))
	require.NoError(t, other.Unmount(nil))

	// With no text there is nothing to fall back on.
	empty := newApp()
	raw, err = buscodec.Encode(launchcfg.NotebookLaunch{Book: "no-such-book", Path: "minimal.md"})
	require.NoError(t, err)
	handed, err = empty.handOver(raw)
	require.NoError(t, err)
	assert.False(t, handed)
	assert.Nil(t, empty.doc)
}

// A recording of the notebook is read from where the notebook's files are
// and played by the window's player; a window that turns to another
// document stops it.
func TestARecordingIsPlayedFromTheNotebooksFiles(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	assert.Nil(t, inst.recordings(), "a window that was not mounted plays nothing")
	inst.player = nowplaying.New(nil, nil)
	require.NoError(t, inst.openSample("report"))
	var rec string
	for i := range inst.nb.Cells {
		if cell := &inst.nb.Cells[i]; cell.Kind == mdnotebook.CellKindMedia {
			rec = cell.Path
		}
	}
	require.NotEmpty(t, rec, "the report sample holds a recording")

	r := inst.recordings()
	require.NotNil(t, r)
	assert.False(t, r.State(rec).Active)
	r.Toggle(rec)
	deadline := time.Now().Add(5 * time.Second)
	for st := r.State(rec); !st.Active || st.Opening; st = r.State(rec) {
		require.True(t, time.Now().Before(deadline), "the recording did not open")
		time.Sleep(time.Millisecond)
	}
	st := r.State(rec)
	assert.True(t, st.Playing, st.Note)
	assert.Contains(t, st.Note, "no output device", "a window with no bus plays on a silent clock")
	r.Seek(rec, 0.5)
	assert.InDelta(t, 0.5, r.State(rec).Fraction, 0.05)

	r.Toggle("report.blobs/nothing.wav")
	for st := r.State("report.blobs/nothing.wav"); !st.Active || st.Opening; st = r.State("report.blobs/nothing.wav") {
		require.True(t, time.Now().Before(deadline), "the missing recording did not settle")
		time.Sleep(time.Millisecond)
	}
	assert.Contains(t, r.State("report.blobs/nothing.wav").Note, "not played")

	r.Toggle(rec)
	for st := r.State(rec); !st.Active || st.Opening; st = r.State(rec) {
		require.True(t, time.Now().Before(deadline), "the recording did not open again")
		time.Sleep(time.Millisecond)
	}
	require.NoError(t, inst.openSample("minimal"))
	assert.False(t, r.State(rec).Active, "another document's recording is not this one's")
	require.NoError(t, inst.Unmount(nil))
}
