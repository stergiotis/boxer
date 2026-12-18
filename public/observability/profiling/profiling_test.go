package profiling

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	cli "github.com/urfave/cli/v3"
)

// TestCpuProfileStopPath runs the flags through a cli.Command wired like the
// real hosts (Before calls Apply, After calls HandleExit) and then requires
// the output to be a complete gzip stream and the file handle to be closed.
func TestCpuProfileStopPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cpu.pb.gz")
	app := &cli.Command{
		Flags: NewProfilingFlags(),
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			return ctx, Apply(ctx, cmd)
		},
		Action: func(context.Context, *cli.Command) error { return nil },
		After: func(ctx context.Context, cmd *cli.Command) error {
			return HandleExit(ctx, cmd)
		},
	}
	err := app.Run(context.Background(), []string{"prog", "--" + flagNameCpuOutputFile, path})
	if err != nil {
		t.Fatalf("app run: %v", err)
	}

	cpuProfileMu.Lock()
	leaked := cpuProfileFile
	cpuProfileMu.Unlock()
	if leaked != nil {
		t.Fatal("cpuProfileFile was not cleared after HandleExit")
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open profile: %v", err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("profile is not a gzip stream (stop path did not run?): %v", err)
	}
	n, err := io.Copy(io.Discard, zr)
	if err != nil {
		t.Fatalf("profile gzip stream is truncated: %v", err)
	}
	if err = zr.Close(); err != nil {
		t.Fatalf("profile gzip stream fails checksum: %v", err)
	}
	if n == 0 {
		t.Fatal("profile payload is empty")
	}
}
