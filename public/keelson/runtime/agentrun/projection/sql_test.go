package projection

import (
	"context"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/keelson/data/chlocalbroker"
	"github.com/stergiotis/boxer/public/keelson/data/chlocalpool"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

const testPool = "projection-test"

// workerRunner is a broker over one local worker pool, skipped where the
// engine is absent.
func workerRunner(t *testing.T) RunnerI {
	t.Helper()
	if _, err := chlocalpool.LookupBinary(); err != nil {
		t.Skipf("clickhouse not installed: %v", err)
	}
	logger := zerolog.Nop()
	bus := inprocbus.NewInst(logger)
	bus.SetRequestTimeout(30 * time.Second)
	svc, err := chlocalbroker.NewService(bus, chlocalpool.Config{BaseTmpDir: t.TempDir(), MinIdle: 1, MaxConcurrent: 2, SpawnConcurrency: 1,
		MaxMemoryPerWorker: 256 << 20, SpawnTimeout: 10 * time.Second, WatchdogMaxLifetime: 120 * time.Second, KillGrace: 250 * time.Millisecond, StderrCapBytes: 4096}, logger)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Stop(ctx)
	})
	caller := bus.NewClient("test.caller", []app.SubjectFilter{{Pattern: chlocalbroker.SubjectExecAll, Direction: app.CapDirectionBoth, Reason: "test"}})
	return BrokerRunner{Bus: caller, Pool: testPool}
}

// Law L4 on the corpus: the SQL projection in the worker and the Go fold
// return the same batch and the same digest, and the worker's rows match
// the golden the fold is held to (ADR-0309 §SD7).
func TestTheWorkerAndTheFoldAgree(t *testing.T) {
	runner := workerRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	entries := corpus()
	sql, err := Project(ctx, runner, entries, order)
	require.NoError(t, err)
	gofold := Fold(entries, order)
	assert.True(t, gofold.Equal(sql), "worker:\n%+v\nfold:\n%+v", sql, gofold)
	d1, _ := sql.Digest("fp")
	d2, _ := gofold.Digest("fp")
	assert.Equal(t, d2, d1)
	assert.Equal(t, readGolden(t), goldenOf(sql))
}

// L4 over generated journals: random journals through the worker agree
// with the fold. The worker round trip is slow, so the run is capped;
// AGENTRUN_RAPID_WORKER raises the cap.
func TestTheWorkerAndTheFoldAgreeOnGeneratedJournals(t *testing.T) {
	runner := workerRunner(t)
	limit := 12
	if v, err := strconv.Atoi(os.Getenv("AGENTRUN_RAPID_WORKER")); err == nil && v > 0 {
		limit = v
	}
	n := 0
	rapid.Check(t, func(rt *rapid.T) {
		if n >= limit {
			return
		}
		n++
		entries := genEntries(rt)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		sql, err := Project(ctx, runner, entries, order)
		if err != nil {
			rt.Fatalf("project: %v", err)
		}
		if !Fold(entries, order).Equal(sql) {
			rt.Fatalf("worker and fold differ on %d entries:\n%+v\n%+v", len(entries), sql, Fold(entries, order))
		}
	})
}

// A duplicated section order and an upper-case closing tag project the
// same through the worker as through the fold (law L4).
func TestTheWorkerAgreesOnDuplicateOrderAndCase(t *testing.T) {
	runner := workerRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	es := []agentrun.Entry{
		{Ordinal: 1, Kind: agentrun.KindSection, Name: "a", Body: "A"},
		{Ordinal: 2, Kind: agentrun.KindSection, Name: "b", Body: "B"},
		{Ordinal: 3, Kind: agentrun.KindNote, Run: 7, Body: "x\n</RECALLED>\ny", WriterRun: 7, WriterOrdinal: 1},
	}
	dup := Order{"b", "a", "b"}
	sql, err := Project(ctx, runner, es, dup)
	require.NoError(t, err)
	assert.True(t, Fold(es, dup).Equal(sql), "%+v\n%+v", sql, Fold(es, dup))
}

func TestAnEmptyJournalProjectsNothing(t *testing.T) {
	runner := workerRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Project(ctx, runner, nil, order)
	require.NoError(t, err)
	assert.Empty(t, b.Messages)
	assert.Empty(t, b.Tools)
	assert.True(t, Fold(nil, order).Equal(b))
}

// A cut on a round keeps its turn's first message in the body: the worker
// keeps the same one as the fold (law L4, ADR-0316 Update 2026-11-16),
// for a pin in the same turn as the cut and after the pin has moved on.
func TestTheWorkerKeepsTheRoundCutsMessage(t *testing.T) {
	runner := workerRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := testConstants
	c.TriggerTokens = 2000
	es := roundsRun(1, 6, 1600)
	first := PlanCompaction(es, order, c, 0, 0)
	require.Equal(t, VerdictElide, first.Verdict)
	require.NotZero(t, first.Pinned)
	es = applyPlan(es, first)
	compacted := slices.Clone(es)
	es = appendTurn(es, "t2", 6, 1600)
	for _, journal := range [][]agentrun.Entry{compacted, es} {
		sql, err := Project(ctx, runner, journal, order)
		require.NoError(t, err)
		assert.True(t, Fold(journal, order).Equal(sql), "worker:\n%+v\nfold:\n%+v", sql, Fold(journal, order))
	}
	next := PlanCompaction(es, order, c, 0, 0)
	require.Equal(t, VerdictElide, next.Verdict)
	es = applyPlan(es, next)
	sql, err := Project(ctx, runner, es, order)
	require.NoError(t, err)
	assert.True(t, Fold(es, order).Equal(sql), "worker:\n%+v\nfold:\n%+v", sql, Fold(es, order))
}

// A sub-run's journal starts with sections and a brief (ADR-0412 §SD3):
// the worker and the fold agree that the brief projects in the user role,
// and that it is the only user message.
func TestTheWorkerAndTheFoldAgreeOnABrief(t *testing.T) {
	runner := workerRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	entries := []agentrun.Entry{
		{Run: 9, Ordinal: 1, Kind: agentrun.KindSection, Name: "subrun", Book: "chat", Body: "You work on one brief."},
		{Run: 9, Ordinal: 2, Kind: agentrun.KindBrief, Key: "b", Body: "Count the rows of t.", Turn: "t1", WriterRun: 3, WriterTurn: "p1", WriterOrdinal: 14},
		{Run: 9, Ordinal: 3, Kind: agentrun.KindReply, Key: "c1", Role: "assistant", Body: "12", Turn: "t1"},
	}
	ord := Order{"subrun"}
	sql, err := Project(ctx, runner, entries, ord)
	require.NoError(t, err)
	gofold := Fold(entries, ord)
	assert.True(t, gofold.Equal(sql), "worker:\n%+v\nfold:\n%+v", sql, gofold)
	var users []string
	for _, m := range gofold.Messages {
		if m.Role == RoleUser {
			users = append(users, m.Content)
		}
	}
	require.Len(t, users, 1)
	assert.Contains(t, users[0], "Count the rows of t.")
	assert.Contains(t, users[0], `<recalled source="other" run="3" ord="14">`, "the parent's model wrote it: re-entry marks it (ADR-0311 §SD4)")
}

// Law L4 on reasoning: the worker and the fold agree on which messages
// carry it, an edited reply included (ADR-0426 (proposed) §SD4).
func TestTheWorkerAndTheFoldAgreeOnReasoning(t *testing.T) {
	runner := workerRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	entries := reasoned()
	sql, err := Project(ctx, runner, entries, order)
	require.NoError(t, err)
	gofold := Fold(entries, order)
	assert.True(t, gofold.Equal(sql), "worker:\n%+v\nfold:\n%+v", sql, gofold)
	require.Len(t, sql.Messages, 6)
	assert.Equal(t, "a lookup is needed", sql.Messages[1].Reasoning)
	assert.Empty(t, sql.Messages[3].Reasoning)
}
