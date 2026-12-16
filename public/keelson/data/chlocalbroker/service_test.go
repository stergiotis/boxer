package chlocalbroker

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/data/chlocalpool"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh/eb/ebtest"
)

func requireBinary(t *testing.T) {
	t.Helper()
	if _, err := chlocalpool.LookupBinary(); err != nil {
		t.Skipf("clickhouse not installed at %s: %v", chlocalpool.DefaultBinaryPath, err)
	}
}

func newTestBroker(t *testing.T) (svc *Service, callerBus *inprocbus.Client) {
	t.Helper()
	requireBinary(t)
	logger := zerolog.New(zerolog.NewTestWriter(t))
	bus := inprocbus.NewInst(logger)
	bus.SetRequestTimeout(15 * time.Second)

	poolCfg := chlocalpool.Config{
		BaseTmpDir:          t.TempDir(),
		MinIdle:             1,
		MaxConcurrent:       3,
		SpawnConcurrency:    1,
		MaxMemoryPerWorker:  256 << 20,
		SpawnTimeout:        5 * time.Second,
		WatchdogMaxLifetime: 60 * time.Second,
		KillGrace:           250 * time.Millisecond,
		StderrCapBytes:      4096,
	}
	s, err := NewService(bus, poolCfg, logger)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Stop(ctx)
	})

	caller := bus.NewClient("test.caller", []app.SubjectFilter{
		{Pattern: SubjectExecAll, Direction: app.CapDirectionBoth, Reason: "test"},
	})

	svc = s
	callerBus = caller
	return
}

func waitForPool(t *testing.T, svc *Service, name string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		stats := svc.Stats()
		if s, ok := stats.PerPool[name]; ok && s.Idle >= 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("waitForPool: pool %q never reached Idle>=1 within %s", name, timeout)
}

func TestNewService_RejectsNilBus(t *testing.T) {
	_, err := NewService(nil, chlocalpool.Config{}, zerolog.Nop())
	require.Error(t, err)
}

func TestExecOnPool_RoundTrip(t *testing.T) {
	svc, caller := newTestBroker(t)

	rep, err := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
		SQL:    "SELECT 1",
		Format: "TabSeparated",
	})
	require.NoError(t, err)
	require.NotNil(t, rep)
	require.NoError(t, rep.Err())

	body, err := io.ReadAll(rep)
	require.NoError(t, err)
	assert.Equal(t, "1\n", string(body))
	assert.Equal(t, "text/tab-separated-values", rep.ContentType)
	assert.Greater(t, rep.Elapsed, time.Duration(0))
	require.NoError(t, rep.Close())

	// The pool for "scratchpad" should now be tracked in the service.
	waitForPool(t, svc, "scratchpad", 3*time.Second)
}

func TestExecOnPool_FormatVariations(t *testing.T) {
	_, caller := newTestBroker(t)

	cases := []struct {
		format string
		want   string
	}{
		{"TabSeparated", "1\n"},
		{"CSV", "1\n"},
		{"JSONEachRow", `{"1":1}`},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			rep, err := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
				SQL:    "SELECT 1",
				Format: tc.format,
			})
			require.NoError(t, err)
			require.NoError(t, rep.Err())
			body, err := io.ReadAll(rep)
			require.NoError(t, err)
			assert.Contains(t, string(body), tc.want)
			require.NoError(t, rep.Close())
		})
	}
}

func TestExecOnPool_BadSQLReturnsErrorWithStderr(t *testing.T) {
	_, caller := newTestBroker(t)

	rep, err := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
		SQL:    "SELECT * FROM nonexistent_table_z_z_z",
		Format: "TabSeparated",
	})
	require.NoError(t, err, "bus request should succeed; worker error surfaces via rep.Err()")
	require.NotNil(t, rep)
	require.Error(t, rep.Err())
	assert.Contains(t, ebtest.Text(t, rep.Err()), "stderr")
}

func TestExecOnPool_StreamingRejectedInM2(t *testing.T) {
	_, caller := newTestBroker(t)

	rep, err := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
		SQL:       "SELECT 1",
		Format:    "TabSeparated",
		Streaming: true,
	})
	require.NoError(t, err)
	require.Error(t, rep.Err())
	assert.Contains(t, ebtest.Text(t, rep.Err()), "streaming")
}

func TestExecOnPool_NoCapDenied(t *testing.T) {
	requireBinary(t)
	logger := zerolog.New(zerolog.NewTestWriter(t))
	bus := inprocbus.NewInst(logger)
	bus.SetRequestTimeout(5 * time.Second)

	poolCfg := chlocalpool.Config{BaseTmpDir: t.TempDir(), MinIdle: 1, MaxConcurrent: 2, SpawnConcurrency: 1}
	svc, err := NewService(bus, poolCfg, logger)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = svc.Stop(ctx)
	})

	// Caller without the cap.
	caller := bus.NewClient("test.caller.no.cap", nil)

	_, err = ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
		SQL:    "SELECT 1",
		Format: "TabSeparated",
	})
	require.Error(t, err)
	assert.True(t,
		strings.Contains(err.Error(), "permission") ||
			strings.Contains(err.Error(), "denied"),
		"expected permission/denied in error, got: %s", err.Error())
}

func TestExecOnPool_ConcurrentRequests(t *testing.T) {
	_, caller := newTestBroker(t)

	const N = 5
	var wg sync.WaitGroup
	errCh := make(chan error, N)
	for range N {
		wg.Go(func() {
			rep, e := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
				SQL:    "SELECT 1",
				Format: "TabSeparated",
			})
			if e != nil {
				errCh <- e
				return
			}
			defer func() { _ = rep.Close() }()
			if repErr := rep.Err(); repErr != nil {
				errCh <- repErr
				return
			}
			body, readErr := io.ReadAll(rep)
			if readErr != nil {
				errCh <- readErr
				return
			}
			if !strings.Contains(string(body), "1") {
				errCh <- assertionErr("unexpected stdout")
				return
			}
		})
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Errorf("concurrent exec failed: %v", e)
	}
}

func TestService_SeparatePoolsAreIsolated(t *testing.T) {
	svc, caller := newTestBroker(t)

	rep1, err := ExecOnPool(context.Background(), caller, "pool_a", ExecRequest{SQL: "SELECT 1", Format: "TabSeparated"})
	require.NoError(t, err)
	require.NoError(t, rep1.Err())
	_, _ = io.ReadAll(rep1)
	_ = rep1.Close()

	rep2, err := ExecOnPool(context.Background(), caller, "pool_b", ExecRequest{SQL: "SELECT 2", Format: "TabSeparated"})
	require.NoError(t, err)
	require.NoError(t, rep2.Err())
	_, _ = io.ReadAll(rep2)
	_ = rep2.Close()

	stats := svc.Stats()
	assert.Contains(t, stats.PerPool, "pool_a")
	assert.Contains(t, stats.PerPool, "pool_b")
	assert.GreaterOrEqual(t, stats.Pools, 2)
}

type assertionErr string

func (e assertionErr) Error() string { return string(e) }

// A caller deadline that passes while the worker is running kills the
// worker (ADR-0028 §SD8) instead of leaving the inline bus dispatch
// blocked until the pool watchdog reaps it.
func TestExecOnPool_DeadlineKillsRunningQuery(t *testing.T) {
	svc, caller := newTestBroker(t)
	waitForPoolWarm(t, svc, caller)

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()
	started := time.Now()
	rep, err := ExecOnPool(ctx, caller, "scratchpad", ExecRequest{
		SQL:    "SELECT sleepEachRow(1) FROM numbers(20) SETTINGS max_block_size = 1",
		Format: "TabSeparated",
	})
	elapsed := time.Since(started)
	require.NoError(t, err)
	require.Error(t, rep.Err())
	assert.Contains(t, ebtest.Text(t, rep.Err()), "deadline")
	assert.Less(t, elapsed, 8*time.Second, "the deadline must end the query, not the watchdog")
}

func waitForPoolWarm(t *testing.T, svc *Service, caller *inprocbus.Client) {
	t.Helper()
	rep, err := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{SQL: "SELECT 1", Format: "TabSeparated"})
	require.NoError(t, err)
	require.NoError(t, rep.Err())
	waitForPool(t, svc, "scratchpad", 3*time.Second)
}

// A result past MaxResultBytes fails with a structured error instead of
// growing the host's buffer without bound (ADR-0028 §SD4); one at the
// cap still passes.
func TestExecOnPool_ResultCap(t *testing.T) {
	svc, caller := newTestBroker(t)
	svc.SetMaxResultBytes(1000)

	rep, err := ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
		SQL:    "SELECT repeat('x', 999)",
		Format: "TabSeparated",
	})
	require.NoError(t, err)
	require.NoError(t, rep.Err())
	body, err := io.ReadAll(rep)
	require.NoError(t, err)
	assert.Len(t, body, 1000)

	rep, err = ExecOnPool(context.Background(), caller, "scratchpad", ExecRequest{
		SQL:    "SELECT number FROM numbers(100000)",
		Format: "TabSeparated",
	})
	require.NoError(t, err)
	require.Error(t, rep.Err())
	assert.Contains(t, ebtest.Text(t, rep.Err()), "result exceeds 1000 bytes")
}

// lockedBuffer is a log target the test reads while the service may write.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (inst *lockedBuffer) Write(p []byte) (n int, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.buf.Write(p)
}

func (inst *lockedBuffer) String() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.buf.String()
}

// TestStopWaitsForAnAbandonedRequest: a requester that gives up leaves its
// handler running; Stop returns once that handler has written its audit line,
// and a request after Stop is refused.
func TestStopWaitsForAnAbandonedRequest(t *testing.T) {
	svc, _ := newTestBroker(t)
	var out lockedBuffer
	svc.log = zerolog.New(&out)

	// The handler is entered by hand, so the test decides when it ends.
	require.True(t, svc.enter())
	release := make(chan struct{})
	go func() {
		defer svc.handlers.Done()
		<-release
		svc.emitAudit(auditFields{subject: "abandoned"})
	}()

	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- svc.Stop(short) }()
	require.ErrorIs(t, <-stopped, context.DeadlineExceeded, "a handler that does not end costs Stop its deadline and no more")
	assert.NotContains(t, out.String(), "abandoned")

	close(release)
	svc.handlers.Wait()
	assert.Contains(t, out.String(), "abandoned")
	assert.False(t, svc.enter(), "a stopped service takes no request")
}

// TestStopReturnsAfterTheLastAuditLine: the same over a query: the caller's
// wait ends while the worker runs, and no line is written after Stop.
func TestStopReturnsAfterTheLastAuditLine(t *testing.T) {
	svc, caller := newTestBroker(t)
	var out lockedBuffer
	svc.log = zerolog.New(&out)
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	payload, err := encodeRequest(wireRequest{
		SQL: "SELECT sleepEachRow(1) FROM numbers(30) SETTINGS max_block_size = 1", Format: "TabSeparated",
	})
	require.NoError(t, err)
	_, err = caller.Request(ctx, SubjectExecPrefix+"abandoned", payload)
	require.Error(t, err)

	sctx, scancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer scancel()
	require.NoError(t, svc.Stop(sctx))
	assert.Contains(t, out.String(), `"message":"chlocalbroker: exec failed"`, "the stopped worker ends the query, and the line is there when Stop returns")
}
