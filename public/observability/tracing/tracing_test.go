package tracing

import (
	"bytes"
	"runtime/trace"
	"testing"

	"github.com/stergiotis/boxer/public/containers"
	"github.com/stretchr/testify/require"
)

func captureSmallTrace(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, trace.Start(&buf))
	done := make(chan struct{})
	go func() {
		close(done)
	}()
	<-done
	trace.Stop()
	return buf.Bytes()
}

func TestIterateEvents_ValidTrace(t *testing.T) {
	raw := captureSmallTrace(t)
	count := 0
	for _, err := range IterateEvents(bytes.NewReader(raw)) {
		require.NoError(t, err)
		count++
	}
	require.Greater(t, count, 0)
}

func TestIterateEvents_InvalidHeaderYieldsError(t *testing.T) {
	var gotErr error
	events := 0
	for _, err := range IterateEvents(bytes.NewReader([]byte("not a valid go execution trace"))) {
		if err != nil {
			gotErr = err
			break
		}
		events++
	}
	require.Error(t, gotErr)
	require.Equal(t, 0, events)
}

func TestIterateEvents_TruncatedStreamDoesNotLoopForever(t *testing.T) {
	raw := captureSmallTrace(t)
	// Truncate mid-stream after the 16-byte trace header so ReadEvent fails with a non-EOF or unexpected EOF error.
	if len(raw) <= 24 {
		t.Skip("captured trace unexpectedly small")
	}
	trunc := raw[:len(raw)/2]
	seen := 0
	for _, err := range IterateEvents(bytes.NewReader(trunc)) {
		if err != nil {
			// Stopped cleanly on error instead of looping forever.
			return
		}
		seen++
		require.Less(t, seen, 1_000_000, "iterator must terminate on truncated trace")
	}
}

func TestIterateCodeLocations_DeduplicatesAndPropagatesErrors(t *testing.T) {
	raw := captureSmallTrace(t)
	dedup := containers.NewHashSet[string](64)
	seen := make(map[CodeLocation]int)
	for loc, err := range IterateCodeLocations(bytes.NewReader(raw), dedup) {
		require.NoError(t, err)
		seen[loc]++
	}
	require.NotEmpty(t, seen)
	for loc, n := range seen {
		require.Equal(t, 1, n, "duplicate location %+v", loc)
	}

	var gotErr error
	for _, err := range IterateCodeLocations(bytes.NewReader([]byte("bogus")), nil) {
		if err != nil {
			gotErr = err
			break
		}
	}
	require.Error(t, gotErr)
}
