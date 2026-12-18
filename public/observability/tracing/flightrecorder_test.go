package tracing

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func resetFlightRecorderEnv(t *testing.T) {
	t.Helper()
	FlightRecorder.ClearCache()
	FlightRecorderOutputFile.ClearCache()
	t.Cleanup(func() {
		FlightRecorder.ClearCache()
		FlightRecorderOutputFile.ClearCache()
	})
}

func TestFlightRecorder_ApplyAndHandleExitLifecycle(t *testing.T) {
	resetFlightRecorderEnv(t)
	outPath := filepath.Join(t.TempDir(), "fr.trace")
	cmd := &cli.Command{
		Name:  "test",
		Flags: NewTracingFlags(),
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			return ctx, Apply(ctx, cmd)
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			// Generate a small amount of trace activity.
			done := make(chan struct{})
			go func() { close(done) }()
			<-done
			return nil
		},
		After: func(ctx context.Context, cmd *cli.Command) error {
			return HandleExit(ctx, cmd)
		},
	}

	err := cmd.Run(context.Background(), []string{
		"test",
		"--flightRecorder",
		"--flightRecorderOutputFile", outPath,
	})
	require.NoError(t, err)

	// Verify state is cleaned up after HandleExit so subsequent runs can start cleanly.
	flightRecorderMu.Lock()
	require.Nil(t, flightRecorder)
	require.Nil(t, flightRecorderSignalStop)
	flightRecorderMu.Unlock()

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	require.NotEmpty(t, data)

	// Verify the written file parses as a Go execution trace.
	events := 0
	for _, iterErr := range IterateEvents(bytes.NewReader(data)) {
		require.NoError(t, iterErr)
		events++
	}
	require.Greater(t, events, 0)
}

func TestFlightRecorder_SignalIgnoredWhenRecorderDisabled(t *testing.T) {
	resetFlightRecorderEnv(t)
	cmd := &cli.Command{
		Name:  "test",
		Flags: NewTracingFlags(),
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			return ctx, Apply(ctx, cmd)
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return nil
		},
		After: func(ctx context.Context, cmd *cli.Command) error {
			return HandleExit(ctx, cmd)
		},
	}
	// Invalid signal name is ignored when flightRecorder is not enabled, and no signal handler is installed.
	err := cmd.Run(context.Background(), []string{
		"test",
		"--flightRecorderFlushOnSignal", "SIGUSR1",
	})
	require.NoError(t, err)

	flightRecorderMu.Lock()
	require.Nil(t, flightRecorder)
	require.Nil(t, flightRecorderSignalStop)
	flightRecorderMu.Unlock()
}

func TestFlightRecorder_SignalFlushAndCleanup(t *testing.T) {
	resetFlightRecorderEnv(t)
	outPath := filepath.Join(t.TempDir(), "sig.trace")
	cmd := &cli.Command{
		Name:  "test",
		Flags: NewTracingFlags(),
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			return ctx, Apply(ctx, cmd)
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGUSR2))
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
					return nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("timed out waiting for signal-triggered flight recorder trace")
			return nil
		},
		After: func(ctx context.Context, cmd *cli.Command) error {
			return HandleExit(ctx, cmd)
		},
	}
	// Pass signal flag BEFORE --flightRecorder to verify order independence.
	err := cmd.Run(context.Background(), []string{
		"test",
		"--flightRecorderFlushOnSignal", "SIGUSR2",
		"--flightRecorderOutputFile", outPath,
		"--flightRecorder",
	})
	require.NoError(t, err)

	flightRecorderMu.Lock()
	require.Nil(t, flightRecorder)
	require.Nil(t, flightRecorderSignalStop)
	flightRecorderMu.Unlock()
}

func TestFlightRecorder_InvalidSignalErrors(t *testing.T) {
	resetFlightRecorderEnv(t)
	cmd := &cli.Command{
		Name:  "test",
		Flags: NewTracingFlags(),
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			return ctx, Apply(ctx, cmd)
		},
		Action: func(ctx context.Context, cmd *cli.Command) error { return nil },
		After: func(ctx context.Context, cmd *cli.Command) error {
			return HandleExit(ctx, cmd)
		},
	}
	err := cmd.Run(context.Background(), []string{
		"test",
		"--flightRecorder",
		"--flightRecorderFlushOnSignal", "SIGNOTREAL",
	})
	require.Error(t, err)
}
