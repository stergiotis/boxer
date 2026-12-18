package coverage

import (
	"context"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/urfave/cli/v3"
)

const flagNameCoverageTrapDir = "coverageTrapDir"

var (
	trapMu   sync.Mutex
	trapStop func()
)

// NewCoverageFlags returns a fresh slice of CLI flags configuring the runtime
// coverage signal trap.
func NewCoverageFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:     flagNameCoverageTrapDir,
			Category: "coverage",
			Usage:    "write cover information to this directory whenever the program receives SIGUSR1 (requires -cover -covermode=atomic)",
		},
	}
}

// CoverageFlags is the default shared flag slice for CLI hosts.
var CoverageFlags = NewCoverageFlags()

// Apply activates the SIGUSR1 coverage trap when --coverageTrapDir is set on
// cmd. Call this from the command's Before hook after logging.Apply.
func Apply(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd == nil || !cmd.IsSet(flagNameCoverageTrapDir) {
		return nil
	}
	s := cmd.String(flagNameCoverageTrapDir)
	if s == "" {
		return nil
	}
	if err = ProbeRuntimeSupport(); err != nil {
		return eh.Errorf("program has no runtime coverage snapshot support (build with -cover -covermode=atomic): %w", err)
	}
	sig := syscall.SIGUSR1
	collector := NewCollector()
	stop, err := collector.SetupSignalTrap(filepath.Join(s, "counters"), filepath.Join(s, "meta"), sig)
	if err != nil {
		return eh.Errorf("unable to setup signal trap: %w", err)
	}
	trapMu.Lock()
	prev := trapStop
	trapStop = stop
	trapMu.Unlock()
	if prev != nil {
		prev()
	}
	log.Info().Str("directory", s).Stringer("signal", sig).Msg("successfully setup signal trap for writing cover information")
	return nil
}

// HandleExit unregisters any active coverage signal trap.
func HandleExit(ctx context.Context, cmd *cli.Command) (err error) {
	trapMu.Lock()
	stop := trapStop
	trapStop = nil
	trapMu.Unlock()
	if stop != nil {
		stop()
	}
	return nil
}
