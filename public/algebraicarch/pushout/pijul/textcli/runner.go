// Package textcli provides the CLI text-file backend for [pijul.BackendI]
// that serialises [pijul.KVLine] cells to pijul's flat-KV working-copy
// format and shells out to the `pijul` binary via [RunnerI].
//
// Separating this package from `pijul` keeps the core domain types and
// native pushout backend free of `os/exec` and external binary dependencies.
package textcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// RunnerI is the lower-level CLI-verb seam used by the text
// backend. External consumers normally go through [pijul.BackendI]/[pijul.RepoI],
// which deal in domain objects rather than pijul subcommand arguments;
// the interface is exported so that test fakes (and out-of-package
// alternative runners) can satisfy it.
//
// Each method returns an `audit` string — a single formatted line
// describing what was executed and how it terminated — which the
// caller appends to the corresponding actor's CLI log without further
// formatting. Real errors come back via err. The Pull method
// additionally returns hadConflict==true when Pijul exited non-zero
// because it injected conflict markers; this is *not* a fatal error
// and err is nil in that case.
type RunnerI interface {
	Init(ctx context.Context, repoDir string) (audit string, err error)
	Clone(ctx context.Context, srcRepo string, parentDir string, name string) (audit string, err error)
	Add(ctx context.Context, repoDir string, file string) (audit string, err error)
	Record(ctx context.Context, repoDir string, author string, message string) (audit string, err error)
	Push(ctx context.Context, repoDir string, remoteRepo string) (audit string, err error)
	Pull(ctx context.Context, repoDir string, remoteRepo string) (audit string, hadConflict bool, err error)
	ApplyPatch(ctx context.Context, repoDir string, patchPath string) (audit string, err error)
	Log(ctx context.Context, repoDir string) (entries []LogEntry, audit string, err error)
	LatestHash(ctx context.Context, repoDir string) (hash string, audit string, err error)
	Credit(ctx context.Context, repoDir string, file string) (raw string, audit string, err error)
	LatestChangeFile(ctx context.Context, repoDir string) (patchPath string, err error)
}

const (
	defaultRunTimeout = 15 * time.Second
	defaultLogTimeout = 5 * time.Second
)

type cliRunner struct {
	runTimeout time.Duration
	logTimeout time.Duration
}

var _ RunnerI = (*cliRunner)(nil)

// NewCliRunner returns a runner that drives the system `pijul` binary
// via extbin with conservative timeouts. The zero-valued [cliRunner]
// is also usable. Callers seed [NewPijulTextBackend] with it.
func NewCliRunner() (inst *cliRunner) {
	inst = &cliRunner{
		runTimeout: defaultRunTimeout,
		logTimeout: defaultLogTimeout,
	}
	return
}

func (inst *cliRunner) timeoutForRun() (d time.Duration) {
	if inst.runTimeout == 0 {
		d = defaultRunTimeout
		return
	}
	d = inst.runTimeout
	return
}

func (inst *cliRunner) timeoutForLog() (d time.Duration) {
	if inst.logTimeout == 0 {
		d = defaultLogTimeout
		return
	}
	d = inst.logTimeout
	return
}

// runCmd invokes a single shell command with a timeout, captures its
// output, and returns a one-line audit summary. The audit string is
// shaped for direct append to the per-actor CliLog buffer.
func (inst *cliRunner) runCmd(ctx context.Context, dir string, name string, args ...string) (stdout string, audit string, exitErr *exec.ExitError, err error) {
	timeout := inst.timeoutForRun()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmdStr := fmt.Sprintf("$ %s %s", name, strings.Join(args, " "))

	cmd, cerr := extbin.Pijul.Command(cctx, extbin.Opts{Dir: dir}, args...)
	if cerr != nil {
		audit = fmt.Sprintf("%s\n[ERROR] %v", cmdStr, cerr)
		err = eb.Build().Str("command", cmdStr).Errorf("command failed: %w", cerr)
		return
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	rerr := cmd.Run()
	stdout = outBuf.String()

	switch {
	case rerr == nil:
		out := strings.TrimSpace(stdout)
		if out != "" {
			audit = cmdStr + "\n" + out
		} else {
			audit = cmdStr + "\n[OK]"
		}
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		audit = fmt.Sprintf("%s\n[TIMEOUT %s]", cmdStr, timeout)
		err = eb.Build().Stringer("timeout", timeout).Str("command", cmdStr).Errorf("command timed out")
	default:
		audit = fmt.Sprintf("%s\n[ERROR] %v\n%s", cmdStr, rerr, errBuf.String())
		var ee *exec.ExitError
		if errors.As(rerr, &ee) {
			exitErr = ee
		}
		err = eb.Build().Str("command", cmdStr).Str("stderr", errBuf.String()).Errorf("command failed: %w", rerr)
	}
	return
}

func (inst *cliRunner) Init(ctx context.Context, repoDir string) (audit string, err error) {
	_, audit, _, err = inst.runCmd(ctx, repoDir, "pijul", "init")
	return
}

// Clone runs in parentDir so that pijul resolves the relative dest
// name; this matches the original demo behaviour.
func (inst *cliRunner) Clone(ctx context.Context, srcRepo string, parentDir string, name string) (audit string, err error) {
	_, audit, _, err = inst.runCmd(ctx, parentDir, "pijul", "clone", srcRepo, name)
	return
}

func (inst *cliRunner) Add(ctx context.Context, repoDir string, file string) (audit string, err error) {
	_, audit, _, err = inst.runCmd(ctx, repoDir, "pijul", "add", file)
	return
}

func (inst *cliRunner) Record(ctx context.Context, repoDir string, author string, message string) (audit string, err error) {
	_, audit, _, err = inst.runCmd(ctx, repoDir, "pijul", "record", "--author", author, "-am", message)
	return
}

func (inst *cliRunner) Push(ctx context.Context, repoDir string, remoteRepo string) (audit string, err error) {
	_, audit, _, err = inst.runCmd(ctx, repoDir, "pijul", "push", "--all", remoteRepo)
	return
}

// Pull treats exit code 1 as a non-fatal "applied with conflicts"
// signal. The caller distinguishes via hadConflict; err is nil in that
// case so the demo doesn't surface the conflict as a fatal error.
func (inst *cliRunner) Pull(ctx context.Context, repoDir string, remoteRepo string) (audit string, hadConflict bool, err error) {
	var exitErr *exec.ExitError
	_, audit, exitErr, err = inst.runCmd(ctx, repoDir, "pijul", "pull", "--all", remoteRepo)
	if err != nil && exitErr != nil && exitErr.ExitCode() == 1 {
		hadConflict = true
		err = nil
	}
	return
}

func (inst *cliRunner) ApplyPatch(ctx context.Context, repoDir string, patchPath string) (audit string, err error) {
	_, audit, _, err = inst.runCmd(ctx, repoDir, "pijul", "apply", patchPath)
	return
}

// Log uses a tighter timeout than the mutating commands because it is
// invoked from the reload path on every task tick.
func (inst *cliRunner) Log(ctx context.Context, repoDir string) (entries []LogEntry, audit string, err error) {
	timeout := inst.timeoutForLog()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmdStr := "$ pijul log --output-format json"
	cmd, cerr := extbin.Pijul.Command(cctx, extbin.Opts{Dir: repoDir}, "log", "--output-format", "json")
	if cerr != nil {
		audit = fmt.Sprintf("%s\n[ERROR] %v", cmdStr, cerr)
		err = eh.Errorf("pijul log error: %w", cerr)
		return
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	rerr := cmd.Run()
	switch {
	case rerr == nil:
		audit = cmdStr + "\n[OK]"
		entries, err = ParseLogJSON(outBuf.Bytes())
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		audit = fmt.Sprintf("%s\n[TIMEOUT %s]", cmdStr, timeout)
		err = eb.Build().Stringer("timeout", timeout).Errorf("pijul log timed out")
	default:
		audit = fmt.Sprintf("%s\n[ERROR] %v\n%s", cmdStr, rerr, errBuf.String())
		err = eb.Build().Str("stderr", errBuf.String()).Errorf("pijul log failed: %w", rerr)
	}
	return
}

func (inst *cliRunner) LatestHash(ctx context.Context, repoDir string) (hash string, audit string, err error) {
	var raw string
	raw, audit, _, err = inst.runCmd(ctx, repoDir, "pijul", "log", "--hash-only")
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			hash = line
			return
		}
	}
	hash = "unknown"
	return
}

func (inst *cliRunner) Credit(ctx context.Context, repoDir string, file string) (raw string, audit string, err error) {
	timeout := inst.timeoutForLog()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmdStr := "$ pijul credit " + file
	cmd, cerr := extbin.Pijul.Command(cctx, extbin.Opts{Dir: repoDir}, "credit", file)
	if cerr != nil {
		audit = fmt.Sprintf("%s\n[ERROR] %v", cmdStr, cerr)
		err = eh.Errorf("pijul credit error: %w", cerr)
		return
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	rerr := cmd.Run()
	switch {
	case rerr == nil:
		audit = cmdStr + "\n[OK]"
		raw = outBuf.String()
	case errors.Is(cctx.Err(), context.DeadlineExceeded):
		audit = fmt.Sprintf("%s\n[TIMEOUT %s]", cmdStr, timeout)
		err = eb.Build().Stringer("timeout", timeout).Errorf("pijul credit timed out")
	default:
		audit = fmt.Sprintf("%s\n[ERROR] %v\n%s", cmdStr, rerr, errBuf.String())
		err = eb.Build().Str("stderr", errBuf.String()).Errorf("pijul credit failed: %w", rerr)
	}
	return
}

// LatestChangeFile returns the most recently modified file under
// <repoDir>/.pijul/changes/ — used by the demo's "Email Patch" feature
// to extract a binary patch for peer-to-peer distribution.
func (inst *cliRunner) LatestChangeFile(ctx context.Context, repoDir string) (patchPath string, err error) {
	changeDir := filepath.Join(repoDir, ".pijul", "changes")
	var maxTime time.Time
	werr := filepath.WalkDir(changeDir, func(p string, d os.DirEntry, e error) (rerr error) {
		if e != nil || d.IsDir() {
			return
		}
		info, ierr := d.Info()
		if ierr != nil {
			return
		}
		if info.ModTime().After(maxTime) {
			maxTime = info.ModTime()
			patchPath = p
		}
		return
	})
	if werr != nil {
		err = eb.Build().Str("changeDir", changeDir).Errorf("walk changes dir: %w", werr)
		return
	}
	if patchPath == "" {
		err = eb.Build().Str("changeDir", changeDir).Errorf("no binary patch file found")
	}
	return
}
