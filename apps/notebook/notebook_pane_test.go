package notebook

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/clickhouse/logcomment"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// storedServer answers a record's statement with what the notebook stores
// for it: the record whose statement ends the one sent. failOn names a
// record it answers with an error instead.
func storedServer(t *testing.T, text []byte, fsys fs.FS, failOn string, asked *[]string) mdnotebook.RunFunc {
	t.Helper()
	nb, err := mdnotebook.Read(text)
	require.NoError(t, err)
	var mu sync.Mutex
	return func(_ context.Context, statement string) ([]byte, error) {
		mu.Lock()
		*asked = append(*asked, statement)
		mu.Unlock()
		sent := strings.TrimSpace(strings.TrimSuffix(statement, "FORMAT ArrowStream"))
		for i := range nb.Cells {
			cell := &nb.Cells[i]
			if cell.Kind != mdnotebook.CellKindRecord || !strings.HasSuffix(sent, strings.TrimSpace(cell.Body)) {
				continue
			}
			if cell.Name == failOn {
				return nil, errors.New("the server is gone")
			}
			ref, found := nb.Record(cell.Name)
			require.True(t, found, cell.Name)
			return mdnotebook.ReadBlob(fsys, ref.Blob)
		}
		t.Errorf("no record ends the statement %q", statement)
		return nil, errors.New("no such record")
	}
}

func sampleText(t *testing.T, name string) []byte {
	t.Helper()
	text, err := fs.ReadFile(samples.FS(), name+".md")
	require.NoError(t, err)
	return text
}

// ran polls the window until the run that was started has ended.
func ran(t *testing.T, inst *App) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for inst.poll() || inst.cells.runDone < inst.cells.runSeq || inst.cells.next != nil {
		require.True(t, time.Now().Before(deadline), "the run did not end in time")
		time.Sleep(2 * time.Millisecond)
	}
	inst.poll()
}

// settledAs polls the window until a call has settled, and gives its result.
func settledAs[T any](t *testing.T, inst *App, writer string, op string, args any) (out T, err error) {
	t.Helper()
	raw, err := buscodec.Encode(args)
	require.NoError(t, err)
	h, ok := inst.Operations().(app.OperationsAsyncI)
	require.True(t, ok)
	deadline := time.Now().Add(10 * time.Second)
	for {
		settled, res, sErr := h.SettleAsync(app.OperationCall{Writer: writer}, op, raw)
		if settled || sErr != nil {
			if sErr != nil {
				return out, sErr
			}
			out, err = buscodec.Decode[T](res)
			require.NoError(t, err)
			return out, nil
		}
		require.True(t, time.Now().Before(deadline), "%s did not settle", op)
		inst.poll()
		time.Sleep(time.Millisecond)
	}
}

// states are the records' states by name.
func states(r Reading) (out map[string]string) {
	out = make(map[string]string)
	for _, st := range r.Records {
		out[st.Record] = st.State
	}
	return
}

// A sample is run: each record is sent once, the notebook shows what was
// computed, and show_stored returns to what is stored.
func TestASampleRunsAndReturnsToWhatItStores(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	var asked []string
	inst.run = storedServer(t, sampleText(t, "minimal"), samples.FS(), "", &asked)
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	read(t, inst)
	require.Equal(t, phaseStored, inst.observePhase())

	st, err := query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"readings": "current", "totals": "current"}, states(st))
	assert.Zero(t, st.Records[0].ResultId, "a stored result is of no run of this window")
	assert.Equal(t, "read", st.Class)
	assert.Empty(t, st.Refusal)

	// Nothing needs it, so all of them run.
	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	require.Empty(t, inst.cells.runErr)
	assert.Len(t, asked, 2, "one statement per record")
	st, err = query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	require.Len(t, st.Records, 2)
	for _, r := range st.Records {
		assert.EqualValues(t, 1, r.ResultId, r.Record)
		assert.False(t, r.RunAt.IsZero(), r.Record)
	}
	assert.Equal(t, phaseUnstored, inst.observePhase())

	// Named, a record runs with the ones it belongs with.
	require.ErrorContains(t, command(t, h, opRunLive, RunArgs{Queries: []string{"nope"}}), "nope")
	require.NoError(t, command(t, h, opRunLive, RunArgs{Queries: []string{"totals"}}))
	ran(t, inst)
	assert.Len(t, asked, 4, "totals reads readings: their results are of one run")

	require.NoError(t, command(t, h, opShowStored, struct{}{}))
	read(t, inst)
	st, err = query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	assert.Zero(t, st.Records[0].ResultId)
	assert.Equal(t, phaseStored, inst.observePhase())
	require.NoError(t, inst.Unmount(nil))
}

// A run in which a record fails says so of the record, and every other
// result stays on screen.
func TestAFailedRunKeepsTheEarlierResults(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	var asked []string
	inst.run = storedServer(t, sampleText(t, "minimal"), samples.FS(), "totals", &asked)
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	read(t, inst)

	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	st, err := query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	assert.Equal(t, "failed", states(st)["totals"])
	assert.Contains(t, st.LastRun, "totals")
	assert.Contains(t, st.LastRun, "the server is gone")
	assert.Len(t, inst.cells.held, 2, "every record keeps a result")
	assert.Equal(t, phaseNeedsRun, inst.observePhase())

	// The failure is the run's condition on the window's board.
	e, ok := inst.problems.Snapshot().Source(sourceRun).Worst()
	require.True(t, ok)
	assert.Equal(t, codeRunFailed, e.Code)
	assert.Equal(t, problems.LifeCondition, e.Life)
	assert.Contains(t, e.CauseText, "totals")
	assert.NotContains(t, e.Message, "the server is gone", "the sentence is plain; the cause is verbatim")
	assert.False(t, inst.problems.Dismiss(e.Id), "a condition is not dismissed")

	// The next run that answers clears it.
	inst.run = storedServer(t, sampleText(t, "minimal"), samples.FS(), "", &asked)
	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	st, err = query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	assert.Empty(t, st.LastRun)
	assert.True(t, inst.problems.Snapshot().Source(sourceRun).Empty())
	require.NoError(t, inst.Unmount(nil))
}

// The board keeps a cause's first lines; what an agent reads of a failed run
// is the server's answer at length, since the statement is mended from it,
// and a run that failed leaves what a command on the results is held to.
func TestAFailedRunQuotesTheServerAtLength(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	tail := "the part past what a board keeps"
	long := "Code: 47. DB::Exception: " + strings.Repeat("a long scope ", 2*problems.MaxMessageRunes/13) + tail
	inst.run = func(context.Context, string) ([]byte, error) { return nil, errors.New(long) }
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	read(t, inst)
	before := inst.cells.gen

	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	st, err := query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	assert.Contains(t, st.LastRun, tail)
	assert.Equal(t, before, inst.cells.gen, "the results on screen are the earlier ones")
	_, sErr := settledAs[RunOutcome](t, inst, "task:t", opRunLive, RunArgs{})
	require.ErrorContains(t, sErr, tail)
	e, ok := inst.problems.Snapshot().Source(sourceRun).Worst()
	require.True(t, ok)
	assert.NotContains(t, e.CauseText, tail)
	require.NoError(t, inst.Unmount(nil))
}

// A live run sends each record as the window's rewrite leaves it — play's
// stage, on the server's own connection — and a failed record says what
// the rewrite passed over, which is where a refused macro went wrong.
func TestALiveRunSendsWhatTheRewriteLeaves(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	text := sampleText(t, "minimal")
	var asked []string
	stored := storedServer(t, text, samples.FS(), "", &asked)
	var mu sync.Mutex
	var sent []string
	inst.run = func(ctx context.Context, statement string) ([]byte, error) {
		mu.Lock()
		sent = append(sent, statement)
		mu.Unlock()
		return stored(ctx, strings.ReplaceAll(statement, "/* as sent */ ", ""))
	}
	inst.rewrite = func(_ context.Context, statement string) (string, []string) {
		return "/* as sent */ " + statement, nil
	}
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	read(t, inst)
	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	require.Empty(t, inst.cells.runFailed, inst.cells.runErr)
	require.Len(t, sent, len(asked))
	require.NotEmpty(t, sent)
	for _, statement := range sent {
		assert.Contains(t, statement, "/* as sent */ ", "every record goes through the rewrite")
	}

	inst.run = func(context.Context, string) ([]byte, error) { return nil, errors.New("Unknown function gloss") }
	inst.rewrite = func(_ context.Context, statement string) (string, []string) {
		return statement, []string{"GlossExpand: not a media type"}
	}
	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)
	require.NotEmpty(t, inst.cells.runFailed)
	assert.Contains(t, inst.cells.runFailed[0].Error, "Unknown function gloss")
	assert.Contains(t, inst.cells.runFailed[0].Error, "passed over: GlossExpand: not a media type")
}

// A text that is not a notebook is the document's condition, and the next
// text that reads clears it.
func TestATextThatIsNotANotebookIsOnTheBoard(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	inst.setDocument(&document{name: "bad.md", origin: "test bad", text: []byte("---\n" + mdnotebook.FormatKey + ": -1\n---\n# x\n"), fsys: samples.FS()})
	require.Nil(t, inst.nb)
	e, ok := inst.problems.Snapshot().Source(sourceDocument).Worst()
	require.True(t, ok)
	assert.Equal(t, codeNotANotebook, e.Code)
	assert.NotEmpty(t, inst.problemText(sourceDocument))
	require.NoError(t, inst.openSample("minimal"))
	assert.True(t, inst.problems.Snapshot().Source(sourceDocument).Empty())
}

// A text edit leaves the results of a run on screen, and current: they were
// computed from statements the text still holds.
func TestAnEditedTextKeepsTheResultsOfItsQueries(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	h := inst.Operations()
	var asked []string
	text := sampleText(t, "minimal")
	inst.run = storedServer(t, text, samples.FS(), "", &asked)
	require.NoError(t, command(t, h, opOpenSample, OpenSampleArgs{Name: "minimal"}))
	read(t, inst)
	require.NoError(t, command(t, h, opRunLive, RunArgs{}))
	ran(t, inst)

	changed(t, inst, strings.Replace(string(text), "# A notebook of two queries", "# A notebook, edited", 1))
	read(t, inst)
	st, err := query[Reading](t, h, opGetReading)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"readings": "current", "totals": "current"}, states(st))
	assert.EqualValues(t, 1, st.Records[0].ResultId)
	require.NoError(t, inst.Unmount(nil))
}

// The text of a notebook whose record reaches outside the server.
const egressNotebook = "# Out\n\n```sql\nSELECT * FROM url('http://example.invalid/x.csv', CSVWithNames)\n```\n\n^outside\n"

// A query that reaches outside the server is not run, and is not embedded;
// the queries beside it run, without its statement in theirs.
func TestAQueryThatReachesOutsideStandsAlone(t *testing.T) {
	inst, server := windowAsking(t, deskText+strings.TrimPrefix(egressNotebook, "# Out\n")+"\n```sql\nSELECT * FROM outside\n```\n\n^over\n")
	reads := inst.cells.readsNow()
	require.NotNil(t, reads)
	assert.Equal(t, "read-egress", reads.class.String())
	assert.Contains(t, reads.refusalOf("outside"), "from outside the server")
	assert.Contains(t, reads.refusalOf("outside"), "url")
	assert.Contains(t, reads.refusalOf("over"), "it reads outside")
	require.ErrorContains(t, inst.cells.desk.ask("over"), "over cannot run")
	assert.Equal(t, []string{"base", "derived", "alone"}, inst.cells.needed)

	require.NoError(t, inst.cells.desk.ask())
	ran(t, inst)
	require.Len(t, server.asked, 3)
	for _, statement := range server.asked {
		assert.NotContains(t, statement, "url(")
	}
	st := inst.cells.states()
	assert.Equal(t, "current", st["derived"])
	assert.Equal(t, "cannot run", st["outside"])
	assert.Equal(t, "cannot run", st["over"])
	assert.Empty(t, inst.cells.runFailed, "a query that was not sent did not fail")
	assert.Equal(t, phaseNeedsRun, inst.observePhase())
	assert.Contains(t, inst.storable(), "2 queries cannot run")

	_, err := NewEmbedded([]byte(egressNotebook), EmbedConfig{Host: "demo.host", Key: "outside"})
	require.ErrorContains(t, err, "not embedded: the query outside cannot run")
}

// A query that does not parse, and one whose name another has, leave the
// others to run, and each says what is wrong with it.
func TestABrokenQueryLeavesTheOthersToRun(t *testing.T) {
	inst, _ := windowAsking(t, deskText+"\n```sql\nSELECT FROM WHERE (\n```\n\n^broken\n\n```sql\nSELECT 5 AS a\n```\n\n^alone\n")
	assert.Empty(t, inst.cells.whyNoRun())
	require.NoError(t, inst.cells.desk.ask())
	ran(t, inst)
	st := inst.cells.states()
	assert.Equal(t, "current", st["base"])
	assert.Equal(t, "current", st["derived"])
	assert.Equal(t, "cannot run", st["broken"])
	assert.Equal(t, []string{"broken", "alone"}, inst.cells.blocked)
	last := inst.cells.cells[len(inst.nb.Cells)-1]
	assert.Equal(t, queryRefused, last.state)
	assert.Equal(t, nameTakenRefusal, last.failure.Error)
	i := cellOfRecord(inst.nb, "broken")
	assert.Contains(t, inst.cells.cells[i].failure.Error, "line:column")
	assert.Equal(t, queryCurrent, inst.cells.cells[cellOfRecord(inst.nb, "alone")].state, "the first of the name is the name's")

	// With none that can run, Run says so and each cell says why.
	inst, _ = windowAsking(t, "```sql\nSELECT FROM WHERE (\n```\n\n^broken\n")
	assert.Equal(t, "no query can run; each says why", inst.cells.whyNoRun())
}

func mustRead(t *testing.T, text []byte) *mdnotebook.Notebook {
	t.Helper()
	nb, err := mdnotebook.Read(text)
	require.NoError(t, err)
	return nb
}

// An embedded pane runs under its composed identity and declares what a
// run needs, and nothing of collection.
func TestAnEmbeddedPaneRunsUnderItsHostsName(t *testing.T) {
	t.Cleanup(egui2test.Install())
	text := sampleText(t, "minimal")
	var asked []string
	pane, err := NewEmbedded(text, EmbedConfig{Host: "demo.host", Key: "minimal", Files: samples.FS(),
		Run: storedServer(t, text, samples.FS(), "", &asked)})
	require.NoError(t, err)
	assert.Equal(t, "demo.host#minimal", pane.Identity())
	_, err = NewEmbedded(text, EmbedConfig{Host: "demo.host", Key: "two words"})
	require.Error(t, err)

	require.NoError(t, pane.Run())
	settledPane(t, pane)
	assert.Equal(t, readingNameLive, pane.State().Reading, pane.State().LastErr)
	assert.Equal(t, 2, pane.State().Records)
	require.NoError(t, pane.ShowStored())
	assert.Equal(t, readingNameStored, pane.State().Reading)

	var dials, publishes int
	for _, er := range EmbedExternalReads() {
		if er.Target == "clickhouse:records" {
			dials++
		}
	}
	for _, cp := range EmbedCaps() {
		if cp.Pattern == ladingpublish.Subject(mountTag) {
			publishes++
		}
	}
	assert.Equal(t, 1, dials)
	assert.Zero(t, publishes, "a pane does not publish to the store")
}

// What a run sends to the server: readonly set, and the identity of the
// pane in the query log's comment. A result over the byte bound is not
// read whole.
func TestARunIsReadOnlyAndStamped(t *testing.T) {
	blob, err := mdnotebook.ReadBlob(samples.FS(), mustRead(t, sampleText(t, "minimal")).Records[0].Blob)
	require.NoError(t, err)
	var got []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Query().Get("readonly"), r.URL.Query().Get("log_comment"))
		mu.Unlock()
		_, _ = w.Write(blob)
	}))
	defer srv.Close()

	run, _ := serverSend(chclient.Config{URL: srv.URL + "/", User: "default"}, "demo.host#minimal", "run-1", 7, int64(len(blob)))
	stream, err := run(context.Background(), "SELECT 1 FORMAT ArrowStream")
	require.NoError(t, err)
	assert.Equal(t, blob, stream)
	require.Len(t, got, 2)
	assert.Equal(t, "2", got[0])
	var st logcomment.Stamp
	require.NoError(t, json.Unmarshal([]byte(got[1]), &st))
	assert.Equal(t, logcomment.Stamp{RunId: "run-1", App: "demo.host#minimal", Instance: 7, Lane: liveLane}, st)

	short, _ := serverSend(chclient.Config{URL: srv.URL + "/", User: "default"}, "t", "", 0, 16)
	stream, err = short(context.Background(), "SELECT 1 FORMAT ArrowStream")
	require.NoError(t, err)
	assert.Len(t, stream, 17, "one byte past the bound, so Compute fails the record")
}

// settledPane polls the pane until the run it started is on screen.
func settledPane(t *testing.T, pane *EmbeddedPane) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		busy := pane.Poll()
		if started, ended := pane.Runs(); !busy && ended == started {
			return
		}
		require.True(t, time.Now().Before(deadline), "the run did not end in time: %s", pane.State().LastErr)
		time.Sleep(time.Millisecond)
	}
}

// In a pane, as in the window, what answers is shown beside the result a
// failed query had.
func TestAPaneShowsWhatAnswered(t *testing.T) {
	t.Cleanup(egui2test.Install())
	text := sampleText(t, "minimal")
	var asked []string
	pane, err := NewEmbedded(text, EmbedConfig{Host: "demo.host", Key: "minimal", Files: samples.FS(), Run: storedServer(t, text, samples.FS(), "totals", &asked)})
	require.NoError(t, err)
	require.NoError(t, pane.Run(), "a run asked for before the stored results are read waits for them")
	settledPane(t, pane)
	st := pane.State()
	assert.Equal(t, 1, st.Records)
	require.Len(t, st.Failed, 1)
	assert.Equal(t, "totals", st.Failed[0].Record)
	assert.Contains(t, st.LastErr, "the server is gone")
	assert.Len(t, pane.pane.desk.held, 2, "totals keeps its stored result")
	e, ok := pane.pane.desk.board.Snapshot().Source(pane.ProblemSource()).Worst()
	require.True(t, ok)
	assert.Equal(t, codeRunFailed, e.Code)

	// It is drawn as a report and with its queries, the cells of totals dimmed.
	for _, queries := range []bool{false, true} {
		pane.pane.queriesShown = queries
		require.NoError(t, pane.Frame(nil))
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	require.NoError(t, pane.Unmount(nil))
}
