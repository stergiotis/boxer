package h3

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
)

func TestRuntime_NewAndClose(t *testing.T) {
	rt := newTestRuntime(t, 2)
	require.NotNil(t, rt)
	// Close is called via t.Cleanup; calling it explicitly here exercises
	// idempotency.
	require.NoError(t, rt.Close())
	require.NoError(t, rt.Close())
}

func TestRuntime_AcquireRelease(t *testing.T) {
	rt := newTestRuntime(t, 2)
	ctx := context.Background()

	h1, err := rt.Acquire(ctx)
	require.NoError(t, err)
	require.NotNil(t, h1)
	h2, err := rt.Acquire(ctx)
	require.NoError(t, err)
	require.NotNil(t, h2)

	h1.Release()
	h1.Release() // double release is a no-op

	h3, err := rt.Acquire(ctx)
	require.NoError(t, err)
	require.NotNil(t, h3)
	h2.Release()
	h3.Release()
}

func TestRuntime_AcquireAfterCloseFails(t *testing.T) {
	rt := newTestRuntime(t, 1)
	require.NoError(t, rt.Close())
	_, err := rt.Acquire(context.Background())
	require.ErrorIs(t, err, ErrClosed)
}

func TestRuntime_AcquireRespectsContext(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()

	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	defer h.Release()

	// Pool is now empty. A cancelled context must unblock the acquire.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err = rt.Acquire(cctx)
	require.Error(t, err)
}

func TestHandle_UseAfterReleaseFails(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	h.Release()

	// Any bulk call on a released handle must surface ErrHandleReleased
	// rather than corrupting guest memory or trapping. ensureScratch is
	// the single gate.
	_, _, err = h.LatLngsToCells(ctx, ResolutionR9,
		[]float64{37.7749}, []float64{-122.4194}, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)
}

func TestRuntime_ConcurrentAcquire(t *testing.T) {
	const poolSize = 4
	const workers = 16
	const opsPerWorker = 50

	rt := newTestRuntime(t, poolSize)
	ctx := context.Background()

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for range opsPerWorker {
				h, err := rt.Acquire(ctx)
				if err != nil {
					t.Errorf("Acquire: %v", err)
					return
				}
				h.Release()
			}
		}()
	}
	wg.Wait()
}

func TestHandle_EmptyInputOnReleasedHandleFails(t *testing.T) {
	rt := newTestRuntime(t, 1)
	ctx := context.Background()
	h, err := rt.Acquire(ctx)
	require.NoError(t, err)
	h.Release()

	_, _, err = h.LatLngsToCells(ctx, ResolutionR5, nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, _, err = h.CellsToLatLngs(ctx, nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, err = h.LatLngsIterToCells(ctx, ResolutionR5, 0, func(yield func(int, LatLng) bool) {}, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, err = h.CellsToParents(ctx, ResolutionR3, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, _, err = h.CellsToChildren(ctx, ResolutionR5, nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, _, err = h.GridDisks(ctx, 1, nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, _, err = h.CellsToStrings(ctx, nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, err = h.StringsToCells(ctx, nil, []int32{0}, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, err = h.AreValidCells(ctx, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, err = h.GetResolutions(ctx, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, err = h.PolygonToCells(ctx, ResolutionR5, ContainmentContainsCentroid, nil, nil, []int32{0}, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, err = h.CompactCells(ctx, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, err = h.UncompactCells(ctx, ResolutionR5, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, _, _, err = h.CellsToBoundaries(ctx, nil, nil, nil, nil, nil)
	require.ErrorIs(t, err, ErrHandleReleased)

	_, _, _, _, err = h.Dissolve(ctx, nil)
	require.ErrorIs(t, err, ErrHandleReleased)
}

func TestRuntime_ConcurrentReleaseAndClose(t *testing.T) {
	ctx := context.Background()
	cache := wazero.NewCompilationCache()
	t.Cleanup(func() { _ = cache.Close(ctx) })

	for range 32 {
		rt, err := NewRuntime(ctx, RuntimeConfig{
			PoolSize:  4,
			WazeroCfg: wazero.NewRuntimeConfig().WithCompilationCache(cache),
		})
		require.NoError(t, err)

		handles := make([]*Handle, 4)
		for i := range handles {
			handles[i], err = rt.Acquire(ctx)
			require.NoError(t, err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, h := range handles {
			wg.Add(1)
			go func(h *Handle) {
				defer wg.Done()
				<-start
				h.Release()
			}(h)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = rt.Close()
		}()

		close(start)
		wg.Wait()
	}
}
