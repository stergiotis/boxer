// Package profiling wires runtime/pprof's file-based capture into a CLI:
// --pprofCpuOutputFile starts a CPU profile in Apply, and HandleExit (or
// ProfilingHandleExit) stops it and closes the output file — which is where
// runtime/pprof serialises the profile, so a host that forgets the exit hook
// writes an unreadable file.
//
// The HTTP half — a /debug/pprof listener — lives in the pprofhttp
// subpackage, which a host imports explicitly. Net/http/pprof pulls net/http
// and the TLS tree into every binary that links it and registers handlers on
// http.DefaultServeMux from its init; keeping that out of this package lets
// hosts opt into file-based CPU profiling without paying for net/http.
package profiling

import (
	"context"
	"os"
	"runtime/pprof"
	"sync"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	cli "github.com/urfave/cli/v3"
)

const flagNameCpuOutputFile = "pprofCpuOutputFile"

var (
	cpuProfileMu   sync.Mutex
	cpuProfileFile *os.File
	cpuProfilePath string
)

// NewProfilingFlags returns a fresh slice of CLI flags configuring file-based
// runtime/pprof capture.
func NewProfilingFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:     flagNameCpuOutputFile,
			Category: "profiling",
			Usage:    "write a Go CPU profile to this file",
		},
	}
}

// ProfilingFlags is the default shared flag slice for CLI hosts.
var ProfilingFlags = NewProfilingFlags()

// Apply starts CPU profiling when --pprofCpuOutputFile is set on cmd.
// Call this from the command's Before hook after logging.Apply.
func Apply(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd == nil || !cmd.IsSet(flagNameCpuOutputFile) {
		return nil
	}
	s := cmd.String(flagNameCpuOutputFile)
	if s == "" {
		return nil
	}
	f, err := os.Create(s)
	if err != nil {
		return eb.Build().Str("file", s).Errorf("unable to create cpu profiling file: %w", err)
	}
	if err = pprof.StartCPUProfile(f); err != nil {
		_ = f.Close()
		return eb.Build().Str("file", s).Errorf("unable to start cpu profiling: %w", err)
	}

	cpuProfileMu.Lock()
	prev := cpuProfileFile
	cpuProfileFile = f
	cpuProfilePath = s
	cpuProfileMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}

	log.Info().Str("file", s).Msg("started cpu profiling")
	return nil
}

// HandleExit stops any active CPU profile and closes its backing file.
func HandleExit(ctx context.Context, cmd *cli.Command) (err error) {
	cpuProfileMu.Lock()
	f := cpuProfileFile
	path := cpuProfilePath
	cpuProfileFile = nil
	cpuProfilePath = ""
	cpuProfileMu.Unlock()

	if f == nil {
		return nil
	}
	pprof.StopCPUProfile()
	if cerr := f.Close(); cerr != nil {
		err = eb.Build().Str("file", path).Errorf("unable to close cpu profiling file: %w", cerr)
		log.Warn().Err(err).Msg("failed to close cpu profiling file")
		return err
	}
	return nil
}

// ProfilingHandleExit stops CPU profiling and closes the output file. Prefer
// HandleExit when callers want the close error returned.
func ProfilingHandleExit(ctx context.Context, cmd *cli.Command) {
	_ = HandleExit(ctx, cmd)
}
