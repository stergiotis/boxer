package chlocalpool

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/keelson/runtime/procpool"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Worker wraps one clickhouse-local subprocess. The pool spawns
// workers ahead of time; on Acquire, the caller writes SQL via
// WriteSQL, drains Stdout, then calls Wait and Close. Workers are
// single-use per ADR-0028 §SD3 — once submitted they exit and are
// not returned to the pool.
type Worker struct {
	release   procpool.ReleaseFunc
	killGrace time.Duration
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    *capBuffer
	tmpdir    string
	bornAt    time.Time

	submitOnce sync.Once
	submitErr  error

	waitOnce sync.Once
	waitErr  error
	waitDone chan struct{}

	closeOnce sync.Once
	closeErr  error
}

// newWorker spawns a clickhouse-local subprocess per cfg. release is
// called once, at the end of Close.
func newWorker(ctx context.Context, cfg Config, release procpool.ReleaseFunc) (w *Worker, err error) {
	tmpdir, err := os.MkdirTemp(cfg.BaseTmpDir, "chlocal-*")
	if err != nil {
		err = eh.Errorf("chlocalpool: mktemp: %w", err)
		return
	}
	deferTmpdir := true
	defer func() {
		if err != nil && deferTmpdir {
			_ = os.RemoveAll(tmpdir)
		}
	}()

	args := []string{
		"--path", tmpdir,
		"--max_memory_usage", strconv.FormatUint(cfg.MaxMemoryPerWorker, 10),
		"--logger.console", "0",
	}

	// context.Background(), not the spawn ctx: the worker is pooled and
	// outlives this call, and its lifetime is managed manually (spawn-timeout
	// select below, SIGTERM→SIGKILL in Close). Binding the process to the spawn
	// ctx would let a cancelled Acquire kill a live pooled worker.
	cmd, err := extbin.ClickHouseLocal.Command(context.Background(), extbin.Opts{Path: cfg.BinaryPath}, args...)
	if err != nil {
		err = eh.Errorf("chlocalpool: resolve clickhouse local: %w", err)
		return
	}
	stderr := &capBuffer{cap: int(cfg.StderrCapBytes)}
	cmd.Stderr = stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		err = eh.Errorf("chlocalpool: stdin pipe: %w", err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		err = eh.Errorf("chlocalpool: stdout pipe: %w", err)
		return
	}

	reapAsync := func(startDone <-chan error) {
		if startErr := <-startDone; startErr == nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		_ = stdin.Close()
		_ = stdout.Close()
		_ = os.RemoveAll(tmpdir)
	}

	// Start() is fast in practice; guard against pathological hangs
	// (slow disk, exhausted PID table) with cfg.SpawnTimeout.
	startDone := make(chan error, 1)
	go func() { startDone <- cmd.Start() }()
	timer := time.NewTimer(cfg.SpawnTimeout)
	defer timer.Stop()
	select {
	case startErr := <-startDone:
		if startErr != nil {
			_ = stdin.Close()
			_ = stdout.Close()
			err = eh.Errorf("chlocalpool: start: %w", startErr)
			return
		}
	case <-timer.C:
		deferTmpdir = false
		go reapAsync(startDone)
		err = eb.Build().Stringer("timeout", cfg.SpawnTimeout).Errorf("chlocalpool: spawn timed out")
		return
	case <-ctx.Done():
		deferTmpdir = false
		go reapAsync(startDone)
		err = eh.Errorf("chlocalpool: spawn cancelled: %w", ctx.Err())
		return
	}

	w = &Worker{
		release:   release,
		killGrace: cfg.KillGrace,
		cmd:       cmd,
		stdin:     stdin,
		stdout:    stdout,
		stderr:    stderr,
		tmpdir:    tmpdir,
		bornAt:    time.Now(),
		waitDone:  make(chan struct{}),
	}
	return
}

// WriteSQL writes "<sql> FORMAT <format>;\n" to the worker's stdin
// and closes stdin so the worker can execute. The format argument
// may be empty if the SQL already contains a FORMAT clause.
// Idempotent: subsequent calls return the first error.
func (inst *Worker) WriteSQL(ctx context.Context, sql string, format string) (err error) {
	// The pool's exit point (ADR-0367 §SD1): the passes run under ctx.
	err = inst.WriteStatement(ctx, "", sql, format)
	return
}

// ValidFormat reports whether format is a single ClickHouse output format
// identifier ([A-Za-z_][A-Za-z0-9_]*, at most 64 bytes). Anything else —
// spaces, semicolons, quotes, comments — is refused before it can be
// concatenated onto a statement after fairlead.Lead.
func ValidFormat(format string) (ok bool) {
	if len(format) == 0 || len(format) > 64 {
		return false
	}
	for i := 0; i < len(format); i++ {
		b := format[i]
		isAlpha := (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
		isDigit := b >= '0' && b <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

// WriteStatement is [Worker.WriteSQL] for a statement that follows a prelude
// the caller composed — the SET and temporary-table statements a broker puts
// ahead of a request — and runs the fairlead's passes under ctx.
//
// The two are led separately (ADR-0403): the prelude as the process's own
// text, under ctx with any task mark cleared, and sql under ctx as it comes,
// so a pass that judges a task's statement judges the statement the task
// wrote rather than a script it cannot read. The worker receives prelude
// followed by sql, as WriteSQL would have sent their concatenation.
func (inst *Worker) WriteStatement(ctx context.Context, prelude string, sql string, format string) (err error) {
	inst.submitOnce.Do(func() {
		if format != "" && !ValidFormat(format) {
			inst.submitErr = eb.Build().Str("format", format).Errorf("chlocalpool: invalid output format")
			return
		}
		if prelude != "" {
			var leadErr error
			prelude, leadErr = fairlead.Lead(fairlead.WithTask(ctx, ""), fairlead.ExitLocal, "chlocalpool.prelude", prelude)
			if leadErr != nil {
				inst.submitErr = leadErr
				return
			}
		}
		sql, leadErr := fairlead.Lead(ctx, fairlead.ExitLocal, "chlocalpool.worker", sql)
		if leadErr != nil {
			inst.submitErr = leadErr
			return
		}
		var payload string
		if format == "" {
			payload = prelude + sql + ";\n"
		} else {
			payload = prelude + sql + " FORMAT " + format + ";\n"
		}
		_, writeErr := io.WriteString(inst.stdin, payload)
		if writeErr != nil {
			inst.submitErr = eh.Errorf("chlocalpool: write stdin: %w", writeErr)
			return
		}
		if closeErr := inst.stdin.Close(); closeErr != nil {
			inst.submitErr = eh.Errorf("chlocalpool: close stdin: %w", closeErr)
			return
		}
	})
	err = inst.submitErr
	return
}

// Stdout returns the worker's stdout pipe. Drain to EOF before
// calling Wait; calling Wait early discards remaining bytes.
func (inst *Worker) Stdout() (r io.Reader) {
	r = inst.stdout
	return
}

// Wait blocks until the worker process exits, returning nil on
// clean exit or an error wrapping the exit code and stderr tail.
// Idempotent. Callers must have drained Stdout to EOF first; the
// exec package documents that Wait closes the stdout pipe.
func (inst *Worker) Wait() (err error) {
	inst.waitOnce.Do(func() {
		waitErr := inst.cmd.Wait()
		if waitErr != nil {
			tail := inst.stderr.Bytes()
			if len(tail) > 0 {
				inst.waitErr = eb.Build().Str("stderr", string(tail)).Errorf("chlocalpool: worker exit: %w", waitErr)
			} else {
				inst.waitErr = eh.Errorf("chlocalpool: worker exit: %w", waitErr)
			}
		}
		close(inst.waitDone)
	})
	err = inst.waitErr
	return
}

// StderrTail returns up to Config.StderrCapBytes of captured stderr.
// Stable only after Wait returns or the process has otherwise exited.
func (inst *Worker) StderrTail() (b []byte) {
	b = inst.stderr.Bytes()
	return
}

// Age returns time since the worker process spawned. Used by the
// pool watchdog.
func (inst *Worker) Age() (d time.Duration) {
	d = time.Since(inst.bornAt)
	return
}

// Done returns a channel closed once the worker's subprocess has
// been waited on (either via Wait or as part of Close after a reap).
// Tests poll this to observe watchdog reaps; production callers
// should not need it directly.
func (inst *Worker) Done() (ch <-chan struct{}) {
	ch = inst.waitDone
	return
}

// Close releases the worker's resources. If the process is still
// running, it is SIGTERMed and then SIGKILLed after KillGrace.
// Always removes the tmpdir and notifies the pool. Idempotent.
func (inst *Worker) Close() (err error) {
	if inst == nil {
		return
	}
	inst.closeOnce.Do(func() {
		// If Wait hasn't been called and the process is alive, terminate.
		select {
		case <-inst.waitDone:
			// Already reaped by a prior Wait call.
		default:
			if inst.cmd.Process != nil {
				_ = inst.cmd.Process.Signal(syscall.SIGTERM)
				inst.reapWithGrace()
			} else {
				close(inst.waitDone) // never started; mark reaped
			}
		}
		// Close stdin/stdout pipes (idempotent — exec may have closed them).
		if inst.stdin != nil {
			_ = inst.stdin.Close()
		}
		if inst.stdout != nil {
			_ = inst.stdout.Close()
		}
		// Cleanup tmpdir.
		if inst.tmpdir != "" {
			if rmErr := os.RemoveAll(inst.tmpdir); rmErr != nil {
				inst.closeErr = eb.Build().Str("tmpdir", inst.tmpdir).Errorf("chlocalpool: rm tmpdir: %w", rmErr)
			}
		}
		// Release last so the slot counts as free only after cleanup.
		if inst.release != nil {
			inst.release()
		}
	})
	err = inst.closeErr
	return
}

// reapWithGrace assumes the caller has already signalled the
// process and waits for it to exit, escalating to SIGKILL after
// KillGrace. Always leaves waitDone closed.
func (inst *Worker) reapWithGrace() {
	reapDone := make(chan struct{})
	go func() {
		_ = inst.Wait() // marks waitDone closed
		close(reapDone)
	}()
	select {
	case <-reapDone:
	case <-time.After(inst.killGrace):
		if inst.cmd.Process != nil {
			_ = inst.cmd.Process.Kill()
		}
		<-reapDone
	}
}

// capBuffer is a thread-safe head-capped byte sink for stderr. Once
// the cap is reached, further writes are silently discarded. The
// head (not the tail) is preserved because ClickHouse error messages
// arrive as a single multi-line payload on first write.
type capBuffer struct {
	mu  sync.Mutex
	buf []byte
	cap int
}

func (inst *capBuffer) Write(p []byte) (n int, err error) {
	n = len(p)
	inst.mu.Lock()
	defer inst.mu.Unlock()
	room := inst.cap - len(inst.buf)
	if room <= 0 {
		return
	}
	if len(p) > room {
		inst.buf = append(inst.buf, p[:room]...)
		return
	}
	inst.buf = append(inst.buf, p...)
	return
}

func (inst *capBuffer) Bytes() (b []byte) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	b = make([]byte, len(inst.buf))
	copy(b, inst.buf)
	return
}
