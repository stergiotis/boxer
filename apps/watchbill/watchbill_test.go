package watchbill

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/watchbill/launchcfg"
	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opfsm"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/keelsonqueryreply"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/keelsonqueryrequest"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	wb "github.com/stergiotis/boxer/public/keelson/runtime/watchbill"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// fixture is the window mounted beside a worker over the memory store on
// one in-proc bus, with a consumer client that enqueues what the window
// then manages.
type fixture struct {
	a        *App
	store    *wb.MemStore
	consumer *wb.Client
	release  chan struct{}
}

func newFixture(t *testing.T) (f *fixture) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	f = &fixture{store: wb.NewMemStore(), release: make(chan struct{})}
	reg := wb.NewRegistry()
	require.NoError(t, reg.Register(wb.HandlerFunc{KindName: "mgr.kind", RunFunc: func(ctx context.Context, job watchbillstore.Job, h task.HandleI) error {
		if job.Subject == "fail" {
			return context.DeadlineExceeded
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.release:
			return nil
		}
	}}))
	w, err := wb.New(wb.Config{
		Store: f.store, Handlers: reg, RunId: "run-mgr", Bus: bus.NewClient(wb.WorkerAppId, wb.WorkerCaps()),
		Poll: time.Hour, Keep: time.Hour, AbandonAfter: time.Minute,
	})
	require.NoError(t, err)
	require.NoError(t, w.Start(context.Background()))
	t.Cleanup(w.Stop)
	f.consumer = wb.NewClient(bus.NewClient("apps/consumer", wb.ClientCapsFor("mgr.")))
	// The tables answer empty: the fixture is about the verbs, and a
	// window that reads nothing must still refresh clean.
	stubTables(t, bus, func(table string, _ string) any {
		if table == wb.TableEvent {
			return eventCols{}
		}
		return workerCols{}
	})

	id := app.AppIdT(manifest.Id)
	mc := app.NewStaticMountContext(id, zerolog.Nop(), nil, bus.NewClient(id, manifest.Caps), nil)
	f.a = newApp()
	require.NoError(t, f.a.Mount(mc))
	t.Cleanup(func() { _ = f.a.Unmount(mc) })
	return
}

func (f *fixture) eventuallyState(t *testing.T, id string, state string) {
	t.Helper()
	require.Eventually(t, func() bool {
		j, _, _ := f.store.Get(context.Background(), id)
		return j.State == state
	}, 3*time.Second, 10*time.Millisecond, "job %s should reach %s", id, state)
}

func (f *fixture) eventuallyListed(t *testing.T, n int) (s snapshot) {
	t.Helper()
	require.Eventually(t, func() bool {
		s = f.a.snapshot()
		return f.a.problems.Snapshot().Empty() && !s.refreshed.IsZero() && len(s.jobs) == n
	}, 3*time.Second, 10*time.Millisecond, "the window should list %d job(s)", n)
	return
}

func TestManifest(t *testing.T) {
	patterns := make([]string, 0, len(manifest.Caps))
	for _, cp := range manifest.Caps {
		patterns = append(patterns, cp.Pattern)
	}
	assert.Contains(t, patterns, wb.SubjectJobAll)
	assert.Contains(t, patterns, task.PatternAll)
	assert.Contains(t, patterns, task.PatternCancelAll)
	assert.Equal(t, launchcfg.Kind, manifest.LaunchKind)
	assert.Equal(t, launchcfg.AppId, string(manifest.Id))
	require.NoError(t, manifest.Validate())
}

// The list follows the state filter, the kind filter is the window's own,
// and retry and cancel land on the row with the window in the note.
func TestListFilterRetryAndCancel(t *testing.T) {
	f := newFixture(t)
	running, err := f.consumer.Enqueue(t.Context(), wb.Request{Kind: "mgr.kind", Subject: "hold"})
	require.NoError(t, err)
	failed, err := f.consumer.Enqueue(t.Context(), wb.Request{Kind: "mgr.kind", Subject: "fail"})
	require.NoError(t, err)
	f.eventuallyState(t, running.ID, watchbillstore.StateRunning)
	f.eventuallyState(t, failed.ID, watchbillstore.StateDiscarded)
	require.NoError(t, f.store.Enqueue(context.Background(), watchbillstore.Job{ID: "other", Kind: "other.kind", State: watchbillstore.StateQueued, RunAfter: time.Now().Add(time.Hour)}))
	f.a.markDirty()
	s := f.eventuallyListed(t, 3)
	assert.True(t, s.reads, "the window reads the tables through the bus it was mounted with")

	f.a.filters.kind = "MGR"
	assert.Len(t, f.a.visibleJobs(s.jobs), 2)
	f.a.filters.kind = ""

	f.a.setFilters([]string{watchbillstore.StateRunning}, "")
	s = f.eventuallyListed(t, 1)
	assert.Equal(t, running.ID, s.jobs[0].ID)
	f.a.setFilters(nil, "")
	f.eventuallyListed(t, 3)

	f.a.select_(failed.ID)
	f.a.retry(failed.ID)
	require.Eventually(t, func() bool { return f.a.snapshot().lastNote == "Put back in the queue: "+f.a.named(failed.ID) }, 2*time.Second, 10*time.Millisecond)
	f.eventuallyState(t, failed.ID, watchbillstore.StateDiscarded)
	evs := f.store.Events(failed.ID)
	require.GreaterOrEqual(t, len(evs), 3)
	assert.Equal(t, "asked by "+string(manifest.Id)+": "+noteFrom, evs[2].Event.Note)

	f.a.cancel(running.ID)
	f.eventuallyState(t, running.ID, watchbillstore.StateCancelled)
	f.a.cancel(running.ID)
	require.Eventually(t, func() bool { return f.a.snapshot().lastNote == "Cancel did not apply to "+f.a.named(running.ID) }, 2*time.Second, 10*time.Millisecond)
}

func TestLaunchConfigSelectsAndFilters(t *testing.T) {
	a := newApp()
	a.applyLaunch(launchcfg.WatchbillLaunch{JobId: "j-9", Kind: "tender", State: watchbillstore.StateDiscarded})
	assert.Equal(t, "j-9", a.selectedID)
	assert.Equal(t, "tender", a.filters.kind)
	assert.Equal(t, []string{watchbillstore.StateDiscarded}, a.filters.stateList())
}

// Clear drops the pills and the kind text together and asks for a fresh
// list; with nothing set it asks for nothing.
func TestClearFilters(t *testing.T) {
	a := newApp()
	a.applyLaunch(launchcfg.WatchbillLaunch{Kind: "tender", State: watchbillstore.StateDiscarded})
	a.kindDraft = "tender"
	a.clearFilters()
	assert.Empty(t, a.filters.stateList())
	assert.Empty(t, a.filters.kind)
	assert.Empty(t, a.kindDraft)
	select {
	case <-a.dirty:
	default:
		t.Fatal("a clear that changed something asks for a refresh")
	}
	a.clearFilters()
	select {
	case <-a.dirty:
		t.Fatal("a clear with nothing to clear asks for nothing")
	default:
	}
}

// stubTables stands in for the host's keelson.query service: it answers
// every table read with the ArrowStream body of the columns answer returns for the
// subject's table and the statement, so the reader is exercised without a
// clickhouse-local.
func stubTables(t *testing.T, bus *inprocbus.Inst, answer func(table string, sql string) any) (lastSQL func() string) {
	t.Helper()
	var last string
	svc := bus.NewClient(keelsonquery.ServiceAppId, keelsonquery.ServiceCaps("introspect"))
	unsub, err := svc.Subscribe(keelsonquery.SubjectAll, func(msg *app.Msg) {
		req, derr := buscodec.Decode[keelsonqueryrequest.KeelsonQueryRequest](msg.Payload)
		require.NoError(t, derr)
		last = req.Sql
		table := strings.TrimPrefix(msg.Subject, keelsonquery.SubjectPrefix)
		require.Equal(t, table, req.Table)
		require.Equal(t, keelsonquery.FormatArrowStream, req.Format)
		var body bytes.Buffer
		require.NoError(t, chrows.EncodeStream(&body, answer(table, req.Sql)))
		payload, eerr := buscodec.Encode(keelsonqueryreply.KeelsonQueryReply{Ok: true, Body: body.Bytes()})
		require.NoError(t, eerr)
		require.NoError(t, svc.Publish(msg.Reply, payload))
	})
	require.NoError(t, err)
	t.Cleanup(unsub)
	return func() string { return last }
}

// The two introspection reads travel as keelson.query requests on the
// table's own subject, decode ArrowStream from the reply, and the trail
// query carries the escaped job id.
func TestTableReads(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	lastSQL := stubTables(t, bus, func(table string, _ string) any {
		switch table {
		case wb.TableEvent:
			return eventCols{JobId: []string{"j1", "j1"}, At: []string{"2026-09-15T10:00:00Z", "2026-09-15T10:00:03Z"},
				State: []string{"running", "discarded"}, Attempt: []int64{1, 1}, WorkerRun: []string{"r1", "r1"},
				Note: []string{"", "attempts exhausted"}, Error: []string{"", "boom\nat x"}}
		default:
			return workerCols{RunId: []string{"r1"}, Host: []string{"box"}, Kinds: [][]string{{"a", "b"}}, Queues: [][]string{{}},
				MaxWorkers: []int64{2}, StartedAt: []string{"2026-09-15T09:00:00Z"}, Alive: []bool{true}, Local: []bool{true},
				Running: [][]string{{"j1"}}, LastTick: []string{"2026-09-15T10:00:00Z"}, PollMs: []int64{5000},
				Serving: []bool{true}, Sweeping: []bool{false}}
		}
	})
	reader := newTableReader(bus.NewClient("apps/reader", keelsonquery.ClientCaps(wb.TableEvent, wb.TableWorker)))
	require.NotNil(t, reader)
	evs, err := reader.events(context.Background(), "j'1")
	require.NoError(t, err)
	assert.Contains(t, lastSQL(), `'j\'1'`)
	assert.NotContains(t, lastSQL(), "FORMAT", "the format is the request's, not the statement's")
	require.Equal(t, 2, evs.Len())
	assert.Equal(t, "discarded", evs.State[1])
	assert.Equal(t, "boom", firstLine(evs.Error[1]))
	ws, err := reader.workers(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, ws.Len())
	w := ws.Row(0)
	assert.Equal(t, []string{"a", "b"}, w.Kinds)
	assert.Empty(t, w.Queues)
	assert.True(t, w.Serving)
	assert.False(t, w.Sweeping)

	// Without the grant the bus refuses the publish, and the window shows
	// that rather than rows.
	ungranted := newTableReader(bus.NewClient("apps/ungranted", nil))
	_, err = ungranted.workers(context.Background())
	require.Error(t, err)
	assert.Nil(t, newTableReader(nil), "no bus is nil, not a reader that fails")
}

// The header sort orders the list by the record's sort keys: text by the
// value, attempt numerically, ties in the listed order, three clicks back
// to the listed order.
func TestSortJobs(t *testing.T) {
	jobs := []watchbillstore.Job{{ID: "b", Attempt: 2, Kind: "x"}, {ID: "a", Attempt: 1, Kind: "y"}, {ID: "c", Attempt: 2, Kind: "x"}}
	rec := jobsRecord(jobs)
	defer rec.Release()
	var s recordtable.SortState
	ids := func() (out []string) {
		order := s.OrderFor(rec, rec.NumRows())
		for pos := range int64(len(jobs)) {
			out = append(out, jobs[s.RowAt(order, pos)].ID)
		}
		return
	}
	assert.Equal(t, []string{"b", "a", "c"}, ids(), "no sort keeps the listed order")
	s.Clicked(7)
	assert.Equal(t, []string{"a", "b", "c"}, ids())
	assert.Equal(t, " ▲", s.Glyph(7))
	s.Clicked(7)
	assert.Equal(t, []string{"c", "b", "a"}, ids())
	assert.Equal(t, " ▼", s.Glyph(7))
	s.Clicked(7)
	assert.False(t, s.Active)
	s.Clicked(4)
	assert.Equal(t, []string{"a", "b", "c"}, ids(), "numeric ascending, stable among equals")
	s.Clicked(1)
	assert.Equal(t, []string{"b", "c", "a"}, ids(), "another column starts ascending")
}

// The list record is rebuilt only when the list or the filter moves, and a
// cell shows the job's own text and tone, not the sort key.
func TestListRecord(t *testing.T) {
	inst := &App{}
	at := time.Now()
	jobs := []watchbillstore.Job{{ID: "a", Attempt: 1, MaxAttempts: 3, State: watchbillstore.StateFailed}}
	rec := inst.listRecord(jobsRecKey{refreshed: at, n: 1}, jobs)
	assert.Same(t, rec, inst.listRecord(jobsRecKey{refreshed: at, n: 1}, jobs), "an unchanged key reuses the record")
	assert.NotSame(t, rec, inst.listRecord(jobsRecKey{refreshed: at, kind: "x", n: 1}, jobs), "a filter rebuilds it")
	defer inst.listRec.Release()

	cols := jobGridColumns(jobs, at, allJobWidths(), false)
	attempt := cols[4].Cell(0)
	assert.Equal(t, "1/3", attempt.Text, "the cell shows the job's text; the record holds the attempt to sort by")
	assert.False(t, attempt.LeftAlign, "numbers centre")
	state := cols[0].Cell(0)
	assert.True(t, state.Toned, "the state cell keeps its tone")
	assert.True(t, state.LeftAlign)
}

func allJobWidths() (w [jobColumnCount]float32) {
	for i, col := range jobColumns {
		w[i] = col.width
	}
	return
}

// The list has the columns its pane has room for: the four a person scans for
// always, and nothing past the pane's edge.
func TestJobWidths(t *testing.T) {
	kind, subject := textWidth("tender.download"), textWidth("digest-2026-12-32")
	sum := func(w [jobColumnCount]float32) (s float32) {
		for _, x := range w {
			s += x
		}
		return
	}
	for _, tc := range []struct {
		pane  float32
		last  int
		brief bool
	}{{400, jobWhen, true}, {460, jobWhen, true}, {540, jobWhen, false}, {640, jobAttempt, false}, {880, jobError, false}, {1600, jobRun, false}} {
		w, brief := jobWidths(tc.pane, kind, subject)
		assert.Equal(t, tc.brief, brief, "%v", tc.pane)
		assert.LessOrEqual(t, sum(w), tc.pane-gridMargin+0.1, "%v", tc.pane)
		for i := range w {
			assert.Equal(t, i <= tc.last, w[i] > 0, "%v: %s", tc.pane, jobColumns[i].header)
		}
	}
	w, _ := jobWidths(2000, textWidth(strings.Repeat("x", 500)), subject)
	assert.EqualValues(t, nameMax, w[jobKind], "one long name does not take the list")
}

// A worker's row keeps who it is and what it does; the foot says the rest.
func TestWorkerWidthsAndWords(t *testing.T) {
	host, doing := textWidth("cell-a"), textWidth("this process: takes no jobs")
	w := workerWidths(368, host, doing)
	assert.Zero(t, w[workerKinds])
	assert.LessOrEqual(t, w[workerHost]+w[workerDoing], float32(368-gridMargin))
	w = workerWidths(1000, host, doing)
	assert.Positive(t, w[workerRun])

	assert.Equal(t, []string{"Takes a, b from every queue, at most 2 of a kind at once.", "Run r1, started Sep 15 09:00:00.000 UTC"},
		workerSays(workerRow{RunId: "r1", Kinds: []string{"a", "b"}, MaxWorkers: 2, StartedAt: "2026-09-15T09:00:00Z"}))
	assert.Equal(t, "Takes no kind of job from q, at most 1 of a kind at once.", workerSays(workerRow{Queues: []string{"q"}, MaxWorkers: 1})[0])
}

// A dragged width survives the app: observed after the settle window, it
// is flushed to the facts store and a fresh resolver over the same store
// resolves it in place of the default (ADR-0151).
func TestColumnWidthsPersist(t *testing.T) {
	store := statestore.NewMemory()
	appId := app.AppIdT(manifest.Id)
	minW, maxW := float64(recordtable.DragMinWidth(0)), float64(recordtable.MaxColumnWidth)
	res, err := colwidth.New(t.Context(), store, colwidth.Opts{AppId: appId, MinPoints: minW, MaxPoints: maxW, Debounce: time.Millisecond})
	require.NoError(t, err)
	require.NoError(t, res.Load())
	cols := recordtable.WidthColumns(jobsSchema, jobGridColumns(nil, time.Now(), allJobWidths(), false), "", false)
	// A column's identity is its header and its type, not its place, so a
	// width dragged before the columns were reordered is still found.
	assert.Equal(t, []colwidth.Column{
		{Name: "state", Type: "text"}, {Name: "kind", Type: "text"},
		{Name: "subject", Type: "text"}, {Name: "when", Type: "text"}, {Name: "attempt", Type: "number"},
		{Name: "last error", Type: "text"}, {Name: "queue", Type: "text"}, {Name: "id", Type: "text"},
		{Name: "worker run", Type: "text"},
	}, cols)
	defaults := make([]float64, 0, len(jobColumns))
	for _, col := range jobColumns {
		defaults = append(defaults, float64(col.width))
	}
	got := res.Resolve(jobsTableTag, cols, 0, defaults)
	assert.Equal(t, defaults, got, "nothing stored resolves to the defaults")

	// The first report is the fit and is not a drag; a later, different
	// report is one.
	now := time.Now()
	res.Observe(jobsTableTag, cols, defaults, 0, true, now)
	for i := 0; i < 4; i++ {
		res.Resolve(jobsTableTag, cols, 0, defaults)
		res.Observe(jobsTableTag, cols, defaults, 0, false, now.Add(time.Duration(i+1)*time.Second))
	}
	dragged := append([]float64(nil), defaults...)
	dragged[2] = 260
	res.Observe(jobsTableTag, cols, dragged, 0, false, now.Add(10*time.Second))
	_, err = res.Flush(now.Add(20 * time.Second))
	require.NoError(t, err)

	again, err := colwidth.New(t.Context(), store, colwidth.Opts{AppId: appId, MinPoints: minW, MaxPoints: maxW})
	require.NoError(t, err)
	require.NoError(t, again.Load())
	got = again.Resolve(jobsTableTag, cols, 0, defaults)
	assert.Equal(t, 260.0, got[2], "the dragged subject column is stored")
	assert.Equal(t, defaults[1], got[1], "an untouched column keeps its default")
}

// The split follows a drag, ignores a window resize, re-asserts itself for
// two frames after one, and clamps to keep both panes reachable.
func TestSplitState(t *testing.T) {
	s := newSplitState()
	exact, w := s.frame(1200, true, 0, false)
	assert.False(t, exact)
	assert.Equal(t, float32(defaultSplit), w)
	// The panel reports; nothing moved.
	_, w = s.frame(1200, true, 630, true)
	assert.Equal(t, float32(defaultSplit), w)
	// A drag: the window stood still, the panel moved.
	exact, w = s.frame(1200, true, 530, true)
	assert.False(t, exact)
	assert.Equal(t, float32(540), w)
	assert.True(t, s.takeDirty())
	assert.False(t, s.takeDirty())
	// A window resize shrinks the panel: not a drag, and the kept width
	// is re-asserted for two frames.
	exact, w = s.frame(700, true, 300, true)
	assert.True(t, exact)
	assert.Equal(t, float32(700-minDetail), w, "drawn clamped so the detail keeps its minimum")
	exact, _ = s.frame(700, true, 290, true)
	assert.True(t, exact)
	exact, _ = s.frame(700, true, 290, true)
	assert.False(t, exact)
	assert.False(t, s.takeDirty(), "a resize is not a drag")
	// Growing back re-asserts the width the user left, not the clamped one.
	exact, w = s.frame(1200, true, 290, true)
	assert.True(t, exact)
	assert.Equal(t, float32(540), w)
	assert.Equal(t, float32(540), s.Width)

	// A window that opens too narrow for the kept width is brought to the
	// clamped one as soon as the body has reported.
	narrow := newSplitState()
	exact, _ = narrow.frame(0, false, 0, false)
	assert.False(t, exact)
	exact, w = narrow.frame(880, true, 640, true)
	assert.True(t, exact)
	assert.Equal(t, float32(880-minDetail), w)
	assert.Equal(t, float32(defaultSplit), narrow.Width)

	assert.Equal(t, "540.0", string(encodeSplit(540)))
	got, ok := decodeSplit([]byte(" 612.5\n"))
	assert.True(t, ok)
	assert.Equal(t, float32(612.5), got)
	_, ok = decodeSplit([]byte("nope"))
	assert.False(t, ok)
	assert.Contains(t, manifest.PersistedKeys, splitKey)
}

func TestTheCatalogRegisters(t *testing.T) {
	m, ok := app.LookupManifest(manifest.Id)
	require.True(t, ok)
	require.NotNil(t, m.Operations)
	cancel, found := m.Operations.Lookup(opCancel)
	require.True(t, found)
	assert.Equal(t, app.OperationEffectConsequential, cancel.Effect, "cancel writes outside the window")
}

func TestSetFiltersThroughTheCatalog(t *testing.T) {
	inst := newApp()
	h := ops.Bind(inst)
	args, err := buscodec.Encode(SetFiltersArgs{States: []string{"failed"}, Kind: "mail"})
	require.NoError(t, err)
	_, err = h.ApplyCommand(app.OperationCall{Writer: "task:t"}, opSetFilter, args)
	require.NoError(t, err)
	assert.Equal(t, []string{"failed"}, inst.filters.stateList())
	assert.Equal(t, "mail", inst.kindDraft)
	assert.Equal(t, "failed|mail", h.ResourceValue(resFilters))

	bad, err := buscodec.Encode(SetFiltersArgs{States: []string{"exploded"}})
	require.NoError(t, err)
	_, err = h.ApplyCommand(app.OperationCall{}, opSetFilter, bad)
	require.Error(t, err)
}

// The job machine is mounted: job_state reports nothing until a job is
// selected, then that job's state and where it can go.
func TestTheSelectedJobsMachineIsMounted(t *testing.T) {
	inst := newApp()
	h := ops.Bind(inst)
	read := func() opfsm.State {
		raw, err := h.Snapshot().Query("job_state", nil)
		require.NoError(t, err)
		st, err := buscodec.Decode[opfsm.State](raw)
		require.NoError(t, err)
		return st
	}
	assert.Empty(t, read().Current, "no job selected")
	inst.select_("j1")
	inst.mirror(watchbillstore.Job{ID: "j1", State: watchbillstore.StateFailed})
	st := read()
	assert.Equal(t, watchbillstore.StateFailed, st.Current)
	require.Len(t, st.Next, 1)
	assert.Equal(t, opfsm.Edge{From: watchbillstore.StateFailed, To: watchbillstore.StateQueued, Label: "policy"}, st.Next[0])
	assert.Empty(t, st.History, "the machine mirrors whichever job is selected, so its steps are left out")
	assert.Equal(t, watchbillstore.StateFailed, h.ResourceValue("job_state"))

	inst.select_("j2")
	assert.Empty(t, read().Current, "the machine still mirrors j1, so j2 reports no state")
	assert.Equal(t, "", h.ResourceValue("job_state"))
}

// list_jobs is a function of its own arguments and the snapshot (A2): the
// kind battery and the state list narrow the held rows, and the person's
// filter row is not read.
func TestListJobsTakesItsOwnArguments(t *testing.T) {
	inst := newApp()
	inst.snap.jobs = []watchbillstore.Job{
		{ID: "a", Kind: "mail.send", State: watchbillstore.StateQueued},
		{ID: "b", Kind: "mail.fetch", State: watchbillstore.StateFailed},
		{ID: "c", Kind: "index.walk", State: watchbillstore.StateQueued},
	}
	inst.filters.kind = "index"
	h := ops.Bind(inst)
	list := func(in ListJobsArgs) (out JobList) {
		args, err := buscodec.Encode(in)
		require.NoError(t, err)
		raw, err := h.Snapshot().Query(opListJobs, args)
		require.NoError(t, err)
		out, err = buscodec.Decode[JobList](raw)
		require.NoError(t, err)
		return
	}
	assert.Len(t, list(ListJobsArgs{}).Jobs, 3, "the person's kind box is not the query's filter")
	assert.Equal(t, 3, list(ListJobsArgs{}).Held)
	got := list(ListJobsArgs{Kind: "MAIL fetch"})
	require.Len(t, got.Jobs, 1)
	assert.Equal(t, "b", got.Jobs[0].Id)
	assert.Len(t, list(ListJobsArgs{States: []string{watchbillstore.StateQueued}}).Jobs, 2)
	assert.True(t, list(ListJobsArgs{Limit: 1}).Truncated)

	bad, err := buscodec.Encode(ListJobsArgs{States: []string{"exploded"}})
	require.NoError(t, err)
	_, err = h.Snapshot().Query(opListJobs, bad)
	require.Error(t, err)
}

// cancel_job is asynchronous (ADR-0358): it applies, settles once the
// store answered, and says whether the verb applied; a job the window
// knows to be ineligible is refused before the round trip.
func TestCancelSettlesWithTheStoresAnswer(t *testing.T) {
	f := newFixture(t)
	running, err := f.consumer.Enqueue(t.Context(), wb.Request{Kind: "mgr.kind", Subject: "hold"})
	require.NoError(t, err)
	f.eventuallyState(t, running.ID, watchbillstore.StateRunning)
	f.a.markDirty()
	f.eventuallyListed(t, 1)

	h := ops.Bind(f.a)
	settler, ok := h.(app.OperationsAsyncI)
	require.True(t, ok, "an async command settles through the handler")
	args, err := buscodec.Encode(JobArgs{Id: running.ID})
	require.NoError(t, err)
	call := app.OperationCall{Writer: "task:t", Key: "k1"}
	_, err = h.ApplyCommand(call, opCancel, args)
	require.NoError(t, err)
	var out VerbOutcome
	require.Eventually(t, func() bool {
		settled, raw, sErr := settler.SettleAsync(call, opCancel, args)
		require.NoError(t, sErr)
		if !settled {
			return false
		}
		out, sErr = buscodec.Decode[VerbOutcome](raw)
		require.NoError(t, sErr)
		return true
	}, 3*time.Second, 10*time.Millisecond, "the cancel settles when the store answers")
	assert.True(t, out.Applied)
	assert.Equal(t, running.ID, out.Id)
	f.eventuallyState(t, running.ID, watchbillstore.StateCancelled)

	f.a.markDirty()
	require.Eventually(t, func() bool {
		j, _ := findJob(f.a.snapshot().jobs, running.ID)
		return j.State == watchbillstore.StateCancelled
	}, 3*time.Second, 10*time.Millisecond)
	_, err = h.ApplyCommand(call, opCancel, args)
	require.Error(t, err, "a cancelled job is refused before the round trip")
	assert.Contains(t, err.Error(), "cancel applies to queued or running jobs")

	_, _, err = settler.SettleAsync(call, opCancel, mustEncode(t, JobArgs{Id: "never-asked"}))
	require.Error(t, err, "a job no verb was asked for has nothing to settle")
}

func mustEncode(t *testing.T, v any) (b []byte) {
	t.Helper()
	b, err := buscodec.Encode(v)
	require.NoError(t, err)
	return
}

// The trail is a record like the list (D1): rebuilt when its key moves, the
// attempt held as a number, the state cell toned.
func TestTrailRecord(t *testing.T) {
	inst := &App{}
	at := time.Now()
	events := &eventCols{JobId: []string{"j"}, At: []string{"2026-01-01T00:00:00Z"}, State: []string{watchbillstore.StateFailed},
		Attempt: []int64{2}, WorkerRun: []string{"run-1"}, Note: []string{"n"}, Error: []string{"boom\nmore"}}
	rec := inst.trailRecordFor(trailRecKey{job: "j", refreshed: at, n: 1}, events)
	assert.Same(t, rec, inst.trailRecordFor(trailRecKey{job: "j", refreshed: at, n: 1}, events), "an unchanged key reuses the record")
	assert.NotSame(t, rec, inst.trailRecordFor(trailRecKey{job: "k", refreshed: at, n: 1}, events), "another job rebuilds it")
	defer inst.trailRec.Release()
	assert.Equal(t, int64(1), inst.trailRec.NumRows())

	cols := trailGridColumns(events, trailWidths(1000))
	assert.Equal(t, "2", cols[2].Cell(0).Text)
	assert.False(t, cols[2].Cell(0).LeftAlign, "numbers centre")
	assert.True(t, cols[1].Cell(0).Toned, "the state cell keeps its tone")
	assert.Equal(t, "boom", cols[3].Cell(0).Text, "the error's first line goes before the note")
	assert.Equal(t, "boom\nmore\nn", cols[3].Cell(0).Hover)
}

// The trail has the columns its pane has room for and never scrolls sideways.
func TestTrailWidths(t *testing.T) {
	for _, tc := range []struct {
		pane      float32
		note, run bool
	}{{0, false, false}, {368, false, false}, {500, true, false}, {760, true, true}, {1400, true, true}} {
		w := trailWidths(tc.pane)
		assert.Equal(t, tc.note, w[trailNote] > 0, "%v", tc.pane)
		assert.Equal(t, tc.run, w[trailRun] > 0, "%v", tc.pane)
		var sum float32
		for _, x := range w {
			sum += x
		}
		if tc.pane > 0 {
			assert.LessOrEqual(t, sum, tc.pane-gridMargin, "%v", tc.pane)
		}
		assert.Len(t, trailGridColumns(&eventCols{}, w), 3+btoi(tc.note)+btoi(tc.run))
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// With no worker on the bus the list read fails: a condition on the board
// that the next good read clears; a verb that does not reach the store is
// an event the person dismisses.
func TestFailuresLandOnTheProblemBoard(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	id := app.AppIdT(manifest.Id)
	mc := app.NewStaticMountContext(id, zerolog.Nop(), nil, bus.NewClient(id, manifest.Caps), nil)
	a := newApp()
	a.timeout = 50 * time.Millisecond
	require.NoError(t, a.Mount(mc))
	t.Cleanup(func() { _ = a.Unmount(mc) })

	a.refresh(context.Background())
	list := a.problems.Snapshot().Source(srcList)
	require.Len(t, list.Entries, 1)
	assert.Contains(t, []string{"list_failed", "no_worker"}, list.Entries[0].Code)
	assert.NotEmpty(t, list.Entries[0].CauseText, "the verbatim error is the cause")

	a.cancel("job-1")
	var ev problems.Entry
	require.Eventually(t, func() bool {
		s := a.problems.Snapshot().Source("cancel")
		if len(s.Entries) == 1 {
			ev = s.Entries[0]
			return true
		}
		return false
	}, 2*time.Second, 10*time.Millisecond)
	assert.Equal(t, "cancel_failed", ev.Code)
	assert.True(t, a.problems.Dismiss(ev.Id))
	assert.Empty(t, a.problems.Snapshot().Source("cancel").Entries)

	assert.Equal(t, "no_worker", listProblem(context.DeadlineExceeded).Code, "a timeout names the missing worker")
}
