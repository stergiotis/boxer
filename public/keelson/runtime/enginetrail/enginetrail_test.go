package enginetrail_test

import (
	"context"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/enginetrail"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/chexec"
)

// localFacts provisions boxer.facts on clickhouse-local, or skips.
func localFacts(t *testing.T) (exec *chexec.LocalExecutor, ctx context.Context) {
	t.Helper()
	exec, err := chexec.NewLocalExecutor(t.TempDir(), nil)
	if err != nil {
		t.Skipf("clickhouse unavailable: %v", err)
	}
	ctx = context.Background()
	setup, err := chstore.ComposeSetupSQL(chstore.Config{Database: factsschema.DatabaseName, Table: factsschema.TableName}, "")
	require.NoError(t, err)
	for stmt := range strings.SplitSeq(setup, ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			require.NoError(t, exec.Exec(ctx, stmt))
		}
	}
	return
}

func scan(t *testing.T, rec *trail.Recorder, pick func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error]) []*trail.TrailEntity {
	t.Helper()
	ents, err := rec.Scan(pick)
	require.NoError(t, err)
	return ents
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "observability", "enginelog", "testdata", name))
	require.NoError(t, err)
	return string(b)
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(s)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// Over clickhouse-local: the lines of both logs land as rows of the three
// kinds, each with its line's time, file and offset; a second reader over
// the same store continues where the first stopped; and lines read twice
// are the rows they were.
func TestLinesBecomeRowsAndAReaderContinuesFromTheStore(t *testing.T) {
	exec, ctx := localFacts(t)
	dir := t.TempDir()
	requests, experts := filepath.Join(dir, "requests.jsonl"), filepath.Join(dir, "experts.jsonl")
	all := strings.SplitAfter(fixture(t, "requests.jsonl"), "\n")
	appendTo(t, requests, strings.Join(all[:6], ""))
	appendTo(t, experts, fixture(t, "experts.jsonl"))

	rec := trail.NewRecorder(exec, "run-1", zerolog.Nop())
	r, err := enginetrail.New(enginetrail.Config{RequestLog: requests, ExpertLog: experts, BatchLines: 4}, rec, zerolog.Nop())
	require.NoError(t, err)
	// The batch bound: four lines of each file a pass, until nothing is new.
	passes := 0
	for {
		rows, perr := r.Pass(ctx)
		require.NoError(t, perr)
		if rows == 0 {
			break
		}
		passes++
	}
	assert.Equal(t, 2, passes)

	pickRuns := func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanEngineRun(ctx, recordstore.ScanOpts{})
	}
	pickRequests := func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanEngineRequest(ctx, recordstore.ScanOpts{})
	}
	pickExperts := func(st *trail.TrailStore) iter.Seq2[*trail.TrailEntity, error] {
		return st.ScanEngineExperts(ctx, recordstore.ScanOpts{})
	}

	runs := scan(t, rec, pickRuns)
	require.Len(t, runs, 1)
	start := runs[0]
	assert.Equal(t, time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC), start.Ts.UTC(), "the row's time is the line's")
	assert.Equal(t, "start", start.EngineRun.Val.Event)
	assert.Equal(t, uint64(0), start.EngineRun.Val.Offset)
	assert.Equal(t, option.Some("example-moe"), start.EngineRun.Val.Model)
	assert.Equal(t, option.Some(uint32(2)), start.EngineRun.Val.Slots)
	assert.Equal(t, option.Some(uint64(65536)), start.EngineRun.Val.ContextTokens)
	assert.Equal(t, strings.TrimSuffix(all[0], "\n"), start.EngineRun.Val.Line, "the line is kept as written")
	assert.Equal(t, trail.Origin{Id: start.ID, Run: "run-1", App: string(enginetrail.AppId)}, start.Origin.Val)
	file := start.EngineRun.Val.File
	assert.Len(t, file, 16)

	reqs := scan(t, rec, pickRequests)
	require.Len(t, reqs, 5)
	var full, evict *trail.EngineRequest
	offsets := map[uint64]bool{}
	for _, e := range reqs {
		q := e.EngineRequest.Val
		assert.Equal(t, file, q.File)
		offsets[q.Offset] = true
		switch q.ResponseId.Val {
		case "chatcmpl-aaa":
			full = &q
		}
		if q.SlotRoute.Val == "evict" {
			evict = &q
		}
	}
	assert.Len(t, offsets, 5, "every line has its own offset")
	require.NotNil(t, full)
	assert.Equal(t, option.Some("conv-1"), full.Session)
	assert.Equal(t, option.Some(uint32(1)), full.Turn)
	assert.Equal(t, option.Some(uint32(0)), full.Step, "a zero the server wrote is stored as zero")
	assert.Equal(t, option.Some(uint32(1200)), full.PromptTokens)
	assert.Equal(t, option.Some(uint32(0)), full.CachedTokens)
	assert.False(t, full.EvictedTokens.Has, "a member the server left out stays absent")
	assert.Equal(t, option.Some(0.0), full.QueueMs)
	assert.Equal(t, option.Some("tool_calls"), full.Finish)
	assert.Contains(t, full.Line, `"chatcmpl-aaa"`)
	require.NotNil(t, evict)
	assert.Equal(t, option.Some(uint32(1420)), evict.EvictedTokens)

	xs := scan(t, rec, pickExperts)
	require.Len(t, xs, 4, "two of the six lines are malformed")
	var first *trail.EngineExperts
	for _, e := range xs {
		if x := e.EngineExperts.Val; x.Offset == 0 {
			first = &x
		}
		assert.NotEqual(t, file, e.EngineExperts.Val.File, "another file, another identity")
	}
	require.NotNil(t, first)
	assert.Equal(t, [3]uint32{3, 4, 2}, [3]uint32{first.Sites, first.Experts, first.K})
	assert.Equal(t, option.Some("conv-1"), first.Session)
	n := len(first.UseKind)
	require.Equal(t, 5, n)
	assert.Equal(t, []int{n, n, n, n, n}, []int{len(first.Phase), len(first.Site), len(first.Expert), len(first.Selections), len(first.Weight)}, "the matrix's arrays are parallel")
	assert.Equal(t, []string{"uses", "prefill"}, []string{first.UseKind[0], first.Phase[0]})
	assert.Equal(t, []uint32{0, 0, 1}, first.Site[:3])
	assert.Equal(t, []uint32{1, 2, 0}, first.Expert[:3])
	assert.Equal(t, []uint64{3, 3, 6}, first.Selections[:3])
	assert.Equal(t, []float64{1.5, 1.5, 3}, first.Weight[:3])
	assert.Equal(t, len(first.RowsPhase), len(first.Rows))
	assert.Equal(t, "prefill", first.RowsPhase[0])
	assert.Equal(t, uint64(3), first.Rows[0])

	st := r.Stats()
	assert.EqualValues(t, 10, st.Rows)
	assert.EqualValues(t, 2, st.Malformed)
	rec.Close()

	// The server wrote more, and another process takes over: it asks the
	// store and reads only what is new.
	appendTo(t, requests, strings.Join(all[6:], ""))
	rec2 := trail.NewRecorder(exec, "run-2", zerolog.Nop())
	defer rec2.Close()
	r2, err := enginetrail.New(enginetrail.Config{RequestLog: requests, ExpertLog: experts}, rec2, zerolog.Nop())
	require.NoError(t, err)
	rows, err := r2.Pass(ctx)
	require.NoError(t, err)
	// Of the eight lines appended, three are malformed and one names an
	// event the trail has no kind for; nothing of the expert log is new.
	assert.Equal(t, 4, rows)
	st2 := r2.Stats()
	assert.EqualValues(t, 3, st2.Malformed)
	assert.EqualValues(t, 1, st2.Unstored)
	assert.Len(t, scan(t, rec2, pickRuns), 3, "start, stop, start")
	assert.Len(t, scan(t, rec2, pickRequests), 7)
	assert.Len(t, scan(t, rec2, pickExperts), 4)

	// The store's place for the file is its last line's offset, and a
	// further pass finds nothing.
	last, err := rec2.EngineLogPlace(ctx, file)
	require.NoError(t, err)
	assert.Equal(t, option.Some(uint64(len(strings.Join(all[:13], "")))), last)
	rows, err = r2.Pass(ctx)
	require.NoError(t, err)
	assert.Zero(t, rows)

	// A line stored twice, as after an insert whose outcome was not
	// learnt, is two rows under one id, file and offset: the pair names
	// the line, and the table does not fold them.
	again := start.EngineRun.Val
	require.NoError(t, rec2.EngineRun(ctx, start.Ts, trail.Context{Origin: rec2.OriginOf(enginetrail.AppId, 0)}, again))
	require.NoError(t, rec2.Flush(ctx))
	twice := 0
	for _, e := range scan(t, rec2, pickRuns) {
		if e.EngineRun.Val.Offset == 0 {
			twice++
			assert.Equal(t, start.ID, e.ID)
			assert.Equal(t, file, e.EngineRun.Val.File)
		}
	}
	assert.Equal(t, 2, twice)
}

func TestAReaderNeedsAFileAndAStore(t *testing.T) {
	_, err := enginetrail.New(enginetrail.Config{}, nil, zerolog.Nop())
	require.ErrorIs(t, err, enginetrail.ErrNoLog)
	_, err = enginetrail.New(enginetrail.Config{RequestLog: "requests.jsonl"}, trail.NewRecorder(nil, "run", zerolog.Nop()), zerolog.Nop())
	require.ErrorIs(t, err, enginetrail.ErrNotDurable)
}
