package proc_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/internal/procfs"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/proc"
)

func writeProcFixture(t *testing.T, root string, globalTotal uint64, pid uint32, utime, starttime uint64) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(root, "uptime"), []byte("1000.00 500.00\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "stat"),
		[]byte(fmt.Sprintf("cpu  %d 0 0 0 0 0 0 0 0 0\n", globalTotal)), 0o644))
	pdir := filepath.Join(root, fmt.Sprintf("%d", pid))
	require.NoError(t, os.MkdirAll(pdir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pdir, "comm"), []byte("worker\n"), 0o644))
	// pid (comm) state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt utime stime cutime cstime priority nice num_threads itrealvalue starttime vsize rss
	statLine := fmt.Sprintf("%d (worker) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 %d 10000 10\n", pid, utime, starttime)
	require.NoError(t, os.WriteFile(filepath.Join(pdir, "stat"), []byte(statLine), 0o644))
}

func TestSample_PIDReuseDoesNotComputeBogusCPU(t *testing.T) {
	root := t.TempDir()
	writeProcFixture(t, root, 1000, 42, 10, 500)

	c, err := proc.New(proc.Options{Proc: procfs.New(root), NumCPUs: 4})
	require.NoError(t, err)

	_, err = c.Sample(context.Background())
	require.NoError(t, err)

	// Same PID 42 recycled with a newer starttime and higher utime: must report 0% CPU, not a cross-process delta.
	writeProcFixture(t, root, 1100, 42, 90, 900)
	infos, err := c.Sample(context.Background())
	require.NoError(t, err)
	require.Len(t, infos, 1)
	require.Equal(t, float32(0), infos[0].CPUPercent)
}
