package appstate

import (
	"bytes"
	"context"
	"iter"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	as "github.com/stergiotis/boxer/public/keelson/runtime/appstate"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/keelsonqueryreply"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/keelsonqueryrequest"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist/persiststore"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/chexec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestManifest(t *testing.T) {
	require.NoError(t, manifest.Validate())
	require.Len(t, manifest.Caps, 2)
	assert.Equal(t, as.SubjectAll, manifest.Caps[0].Pattern)
	assert.Equal(t, app.CapDirectionPub, manifest.Caps[0].Direction)
	assert.False(t, manifest.Caps[0].Sticky, "a remembered grant to clear every app's state must not exist (ADR-0185 §SD3)")
	assert.Equal(t, keelsonquery.Subject(providers.TableAppState), manifest.Caps[1].Pattern)
	assert.True(t, manifest.Caps[1].Sticky, "reading the table is the low end of what an app asks for (ADR-0253 §SD1)")
	assert.LessOrEqual(t, utf8.RuneCountInString(manifest.Summary), 72)
}

func TestSummarizeAndEntriesOf(t *testing.T) {
	var rows entryCols
	rows.Add(entryRow{AppId: "x/play", Kind: "persist", Key: "a", PayloadBytes: 10})
	rows.Add(entryRow{AppId: "x/tally", Kind: "workingset", Key: "default", PayloadBytes: 5})
	rows.Add(entryRow{AppId: "x/play", Kind: "column_width", Key: "column//k"})
	day := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC)
	rows.Add(entryRow{AppId: "x/play", Kind: "persist", Key: "0", WrittenAt: day.Format(time.RFC3339)})
	assert.Equal(t, []appSummary{
		{appId: "x/play", name: "play", entries: 3, bytes: 10, kinds: [numKinds]int{kindValue: 2, kindWidth: 1}, written: day},
		{appId: "x/tally", name: "tally", entries: 1, bytes: 5, kinds: [numKinds]int{kindWindow: 1}},
	}, summarize(&rows))
	var keys []string
	for _, r := range entriesOf(&rows, "x/play") {
		keys = append(keys, r.Key)
	}
	assert.Equal(t, []string{"0", "a", "column//k"}, keys, "values first, widths last")
	assert.Empty(t, entriesOf(&rows, "x/none"))
	assert.Equal(t, "play", shortApp("github.com/stergiotis/boxer/apps/play"))
	assert.Equal(t, "flat", shortApp("flat"))
}

func TestForgotText(t *testing.T) {
	assert.Equal(t, "Forgot Play: 2 values and 1 column width",
		forgotText(as.Result{Ok: true, Outcomes: []as.Outcome{{Kind: "column_width", Cleared: 1}, {Kind: "persist", Cleared: 2}}}, "Play"))
	assert.Equal(t, "Forgot Play; nothing was stored", forgotText(as.Result{Ok: true}, "Play"))
}

// TestEntryTexts: an entry is named by its key, but a width, which is stored
// under a digest, by where it applies.
func TestEntryTexts(t *testing.T) {
	for _, tc := range []struct {
		row          entryRow
		name, detail string
	}{
		{entryRow{Kind: persiststore.KindPersist, Key: "tabs"}, "tabs", ""},
		{entryRow{Kind: persiststore.KindWorkingset, Key: "default", Detail: "playLaunch · closed"}, "default", "playLaunch · closed"},
		{entryRow{Kind: persiststore.KindColumnWidth, Key: "column//9f3c", Detail: "260 pt @ 12"}, "a column, in every table", "260 points wide"},
		{entryRow{Kind: persiststore.KindColumnWidth, Key: "instance/3/jobs/9f3c", Detail: "90 pt @ 12"}, "a column of the table 3/jobs", "90 points wide"},
		{entryRow{Kind: persiststore.KindColumnWidth, Key: "shape/ab12/9f3c"}, "a column, in tables with the same columns", ""},
		{entryRow{Kind: "later", Key: "state/x"}, "state/x", ""},
	} {
		assert.Equal(t, tc.name, entryName(tc.row), tc.row.Key)
		assert.Equal(t, tc.detail, entryDetail(tc.row), tc.row.Key)
	}
	assert.Equal(t, "", kindsText([numKinds]int{}))
	assert.Equal(t, "1 value", kindsText([numKinds]int{kindValue: 1}))
	assert.Equal(t, "2 values, 1 saved window and 3 column widths", kindsText([numKinds]int{kindValue: 2, kindWindow: 1, kindWidth: 3}))
}

func TestStatusText(t *testing.T) {
	now := time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC)
	assert.Equal(t, "Reading what the apps keep…", statusText(snapshot{}, 0, now))
	assert.Equal(t, "Nothing to read", statusText(snapshot{asked: true}, 0, now))
	s := snapshot{reads: true, refreshed: now.Add(-2 * time.Second)}
	assert.Equal(t, "Nothing stored, read 2 s ago", statusText(s, 0, now))
	s.rows.Add(entryRow{AppId: "x/play", Kind: "persist"})
	assert.Equal(t, "1 entry of 1 app, read 2 s ago", statusText(s, 1, now))
}

// TestTheWindowSettles: the first read with an app in it selects one, a
// selection the person or an agent emptied stays empty, and an entry or a
// question goes with what it is about.
func TestTheWindowSettles(t *testing.T) {
	inst, reader := opsFixture(t)
	settle := func() (l *listing) {
		snap := inst.snapshot()
		inst.settle(&snap)
		return inst.listingOf(&snap)
	}
	t.Cleanup(inst.list.release)
	settle()
	assert.Equal(t, "y/mdedit", inst.selected, "the first by name")
	inst.selected = ""
	settle()
	assert.Empty(t, inst.selected)

	inst.selected = "x/play"
	l := settle()
	require.Len(t, l.entries, 2)
	inst.pick("e1")
	inst.armClear(l.entries[0])
	settle()
	assert.NotNil(t, inst.armed)
	inst.pick("e2")
	assert.Nil(t, inst.armed, "another entry drops the question about the first")

	l = settle()
	inst.armClear(l.entries[0])
	inst.selected = "x/tally"
	settle()
	assert.Nil(t, inst.armed, "another app drops it too")
	assert.Empty(t, inst.picked)

	l = settle()
	s, ok := l.app("x/tally")
	require.True(t, ok)
	inst.armForget(s)
	reader.cols = entryCols{}
	inst.refresh(t.Context())
	settle()
	assert.Nil(t, inst.armed, "nothing is left to forget")
	assert.Equal(t, "x/tally", inst.selected, "the page says that it keeps nothing")
	assert.Equal(t, whyNothing, inst.whyNoForget(&inst.list, 0))
}

// TestTheQuestionIsSound: what is asked, for an entry of each kind and for an
// app, is a decision the widget accepts, and says when the count moved.
func TestTheQuestionIsSound(t *testing.T) {
	inst := newApp()
	for _, kind := range []string{persiststore.KindPersist, persiststore.KindWorkingset, persiststore.KindColumnWidth, "later"} {
		inst.armClear(entryRow{AppId: "x/play", Kind: kind, Key: "k", EntityId: "e"})
		in := inst.question(appSummary{appId: "x/play", name: "Play", entries: 1})
		require.NoError(t, in.Validate(), kind)
		assert.Empty(t, in.Notes)
	}
	inst.armForget(appSummary{appId: "x/play", name: "Play", entries: 2, kinds: [numKinds]int{kindValue: 2}})
	in := inst.question(appSummary{appId: "x/play", name: "Play", entries: 3})
	require.NoError(t, in.Validate())
	assert.Equal(t, "2 values", in.Subject)
	assert.Equal(t, "Forget 2 entries", in.Options[0].Label)
	require.Len(t, in.Notes, 1)
	assert.Contains(t, in.Notes[0].Text, "3 entries now")
}

// TestConforms runs the conformance kit (apptest, ADR-0396 §8): the manifest
// registers as it is, an instance serves the declared catalog, and the window
// mounts, draws two frames headless with no id used twice, and unmounts.
func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}

// TestTheTablesDraw: the tour's window, with an entry selected, and with each
// question open, draws with no id used twice.
func TestTheTablesDraw(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	t.Cleanup(func() { c.OnIdViolation(prev) })
	ids := c.NewWidgetIdStack()
	state := tourInit(ids)
	inst := state.(*App)
	t.Cleanup(inst.list.release)
	draw := func() {
		for range 3 {
			c.CurrentApplicationState.StateManager.ScriptReset()
			tourRenderStateful(ids, state)
		}
	}
	draw()
	require.GreaterOrEqual(t, inst.list.entry(inst.picked), 0)
	inst.armClear(inst.list.entries[0])
	draw()
	require.NotNil(t, inst.armed)
	s, ok := inst.list.app(inst.selected)
	require.True(t, ok)
	inst.armForget(s)
	draw()
	require.NotNil(t, inst.armed)
	assert.Empty(t, violations)
}

// The read travels as a keelson.query request on the table's subject and
// decodes ArrowStream from the reply into columns.
func TestTableReader(t *testing.T) {
	var want entryCols
	want.Add(entryRow{Kind: "persist", AppId: "x/play", Key: "tabs", EntityId: "state/x%2Fplay/tabs", PayloadBytes: 5,
		WrittenAt: "2026-09-22T10:00:00Z", RunId: "r1", InstanceKey: 3})
	bus := inprocbus.NewInst(zerolog.Nop())
	var gotSQL, gotTable string
	svc := bus.NewClient(keelsonquery.ServiceAppId, keelsonquery.ServiceCaps("introspect"))
	unsub, err := svc.Subscribe(keelsonquery.SubjectAll, func(msg *app.Msg) {
		req, derr := buscodec.Decode[keelsonqueryrequest.KeelsonQueryRequest](msg.Payload)
		require.NoError(t, derr)
		gotSQL, gotTable = req.Sql, strings.TrimPrefix(msg.Subject, keelsonquery.SubjectPrefix)
		require.Equal(t, keelsonquery.FormatArrowStream, req.Format)
		var body bytes.Buffer
		require.NoError(t, chrows.EncodeStream(&body, &want))
		payload, eerr := buscodec.Encode(keelsonqueryreply.KeelsonQueryReply{Ok: true, Body: body.Bytes()})
		require.NoError(t, eerr)
		require.NoError(t, svc.Publish(msg.Reply, payload))
	})
	require.NoError(t, err)
	t.Cleanup(unsub)

	reader := newTableReader(bus.NewClient(AppId, manifest.Caps))
	require.NotNil(t, reader)
	rows, err := reader.entries(context.Background())
	require.NoError(t, err)
	assert.Equal(t, providers.TableAppState, gotTable)
	assert.Contains(t, gotSQL, "keelson('app_state')")
	assert.Equal(t, want, rows)
	assert.Nil(t, newTableReader(nil), "no bus is nil, not a reader that fails")
}

// storeReader lists the live entries straight from the store, standing in
// for the endpoint the window reads in a host.
type storeReader struct{ exec recordstore.ExecutorI }

func (inst storeReader) entries(ctx context.Context) (rows entryCols, err error) {
	st := persiststore.NewPersistStore(inst.exec, nil, persiststore.PersistStoreConfig{})
	defer st.Close()
	for ent, serr := range st.ScanLiveOwner(ctx, recordstore.ScanOpts{}) {
		if serr != nil {
			return entryCols{}, serr
		}
		rows.Add(entryRow{Kind: persiststore.KindOf(ent), AppId: ent.Owner.Val.AppId, Key: persiststore.EntryKeyOf(ent), EntityId: ent.ID})
	}
	return
}

// serialExec runs one statement at a time. clickhouse-local refuses a
// second process on a data directory in use (exit 76), and the window's
// poller and its verbs reach the one directory concurrently; in a host the
// executor is a server that serves both at once, so this is the fixture's
// constraint, not the window's.
type serialExec struct {
	mu    sync.Mutex
	inner recordstore.ExecutorI
}

func (inst *serialExec) Exec(ctx context.Context, sql string) error {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.inner.Exec(ctx, sql)
}

func (inst *serialExec) InsertArrow(ctx context.Context, table string, records []arrow.RecordBatch) error {
	_, err := inst.InsertArrowWith(ctx, table, records, recordstore.InsertSettings{})
	return err
}

// InsertArrowWith passes the store's per-insert settings through, so its
// deduplication token reaches the executor (ADR-0387).
func (inst *serialExec) InsertArrowWith(ctx context.Context, table string, records []arrow.RecordBatch, settings recordstore.InsertSettings) (bool, error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return recordstore.InsertArrowWith(ctx, inst.inner, table, records, settings)
}

var _ recordstore.InsertSettingsI = (*serialExec)(nil)

// QueryArrow holds the lock for the whole iteration: the records are the
// query's output, and the next statement must not start before it ends.
func (inst *serialExec) QueryArrow(ctx context.Context, sql string) iter.Seq2[arrow.RecordBatch, error] {
	return func(yield func(arrow.RecordBatch, error) bool) {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		for rec, err := range inst.inner.QueryArrow(ctx, sql) {
			if !yield(rec, err) {
				return
			}
		}
	}
}

const (
	playId  = "github.com/example/play"
	tallyId = "github.com/example/tally"
)

// mounted is the window beside the host's service over the runtime's own
// state backend, on one bus — the arrangement hostboot makes.
func mounted(t *testing.T) (a *App, b *persist.StoreBackend) {
	t.Helper()
	local, err := chexec.NewLocalExecutor(t.TempDir(), nil)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	exec := &serialExec{inner: local}
	b, err = persist.OpenStoreBackend(context.Background(), exec, nil)
	require.NoError(t, err)
	t.Cleanup(b.Close)
	ref := persist.StorageRef{Alias: "play", AppId: playId}
	require.NoError(t, b.Set(t.Context(), ref, "tabs", []byte("x")))
	past := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, b.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{AppId: playId, Tier: "column", ColumnKey: "k", Points: 90, FontSize: 12, Ts: past}))
	require.NoError(t, b.WriteWorkingset(t.Context(), statestore.WorkingsetRow{AppId: tallyId, Name: "default", Kind: "tallyLaunch", Config: []byte("c"), Ts: past}))

	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := as.NewService(bus, zerolog.Nop(), b)
	require.NoError(t, err)
	t.Cleanup(svc.Close)

	mc := app.NewStaticMountContext(AppId, zerolog.Nop(), nil, bus.NewClient(AppId, manifest.Caps), nil)
	a = newApp()
	a.reader = storeReader{exec: exec}
	require.NoError(t, a.Mount(mc))
	t.Cleanup(func() { _ = a.Unmount(mc) })
	return
}

// eventuallyListed waits for the verbs in flight to land, then for a read
// that began after they did, and checks what that read listed. Both waits
// are on the window's own state, not on a time budget: a verb ends within
// its request timeout and a read within one statement. hangGuard only
// turns a window that never reads into a failure instead of a stuck test.
func (inst *App) eventuallyListed(t *testing.T, n int) (s snapshot) {
	t.Helper()
	const hangGuard = time.Minute
	deadline := time.Now().Add(hangGuard)
	for s = inst.snapshot(); s.inflight != 0; s = inst.snapshot() {
		if time.Now().After(deadline) {
			t.Fatalf("a verb never landed (err=%q note=%q inflight=%d)", s.problemText, s.lastNote, s.inflight)
		}
		time.Sleep(5 * time.Millisecond)
	}
	landed := time.Now()
	inst.markDirty()
	for s = inst.snapshot(); s.readFrom.Before(landed); s = inst.snapshot() {
		if time.Now().After(deadline) {
			t.Fatalf("the window never read after its verbs landed (err=%q note=%q)", s.problemText, s.lastNote)
		}
		time.Sleep(5 * time.Millisecond)
	}
	require.Equal(t, n, s.rows.Len(), "the window lists what the store holds (err=%q note=%q)", s.problemText, s.lastNote)
	return
}

// TestForgetWaitsForItsConfirmation is the confirmation step ADR-0185 M3
// names: arming clears nothing, cancelling disarms, and only the confirmed
// forget clears — every entry of that app, and nothing of another's.
func TestForgetWaitsForItsConfirmation(t *testing.T) {
	a, b := mounted(t)
	s := a.eventuallyListed(t, 3)
	apps := summarize(&s.rows)
	require.Len(t, apps, 2)
	play := apps[0]
	require.Equal(t, playId, play.appId)

	a.armForget(play)
	require.NotNil(t, a.armed)
	assert.Equal(t, 2, a.armed.entries, "the question names what was there when armed")
	a.eventuallyListed(t, 3)
	a.cancelArmed()
	assert.Nil(t, a.armed)
	a.confirm()
	a.eventuallyListed(t, 3)

	a.armForget(play)
	a.confirm()
	assert.Nil(t, a.armed, "a confirmed forget disarms")
	s = a.eventuallyListed(t, 1)
	assert.Equal(t, tallyId, s.rows.AppId[0], "forget reaches one app only")
	assert.Contains(t, s.lastNote, "Forgot play")
	left, err := b.LiveEntries(t.Context(), playId)
	require.NoError(t, err)
	assert.Empty(t, left)
}

// TestClearOneEntry: a clear reaches that entry as the table names it, and the
// window re-reads.
func TestClearOneEntry(t *testing.T) {
	a, b := mounted(t)
	s := a.eventuallyListed(t, 3)
	var width entryRow
	for _, r := range s.rows.All() {
		if r.Kind == persiststore.KindColumnWidth {
			width = r
		}
	}
	require.NotEmpty(t, width.EntityId)
	a.clearEntry(width)
	s = a.eventuallyListed(t, 2)
	assert.Contains(t, s.lastNote, "Cleared the column width")
	rows, err := b.ListColumnWidths(t.Context(), playId)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

// TestARefusalIsShownNotSwallowed: a clear the service refuses surfaces as
// the window's error, with the service's reason.
func TestARefusalIsShownNotSwallowed(t *testing.T) {
	a, _ := mounted(t)
	a.eventuallyListed(t, 3)
	a.clearEntry(entryRow{AppId: playId, Kind: persiststore.KindPersist, Key: "never-written"})
	require.Eventually(t, func() bool {
		e, ok := a.problems.Snapshot().Worst()
		return ok && e.Code == "not_cleared" && strings.Contains(e.Message, "no live entry")
	}, 5*time.Second, 10*time.Millisecond)
}
