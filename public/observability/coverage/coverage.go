package coverage

import (
	"io"
	"os"
	"os/signal"
	"runtime/coverage"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ProbeRuntimeSupport reports whether the running binary can snapshot
// coverage counters at runtime. WriteCounters — the capability the signal
// trap and the live sampler rely on — requires a binary built with
// -cover -covermode=atomic (set and count modes refuse runtime snapshots).
// Probing with WriteCounters itself is side-effect-free; ClearCounters, the
// obvious alternative, resets the counters accumulated so far.
//
// In test binaries the probe always errors: meta-data finalization is
// deferred to an exit hook there, so the success path is reachable only in
// a real binary.
func ProbeRuntimeSupport() (err error) {
	return coverage.WriteCounters(io.Discard)
}

// Collector manages a signal-triggered runtime coverage dump trap.
type Collector struct{}

func NewCollector() *Collector {
	return &Collector{}
}

// SetupSignalTrap registers sig to dump coverage counters and/or metadata into
// the specified directories. The returned stop function unregisters the signal
// handler and terminates the listener goroutine; it is safe to call more than
// once.
func (inst *Collector) SetupSignalTrap(countersDir string, metaDir string, sig os.Signal) (stop func(), err error) {
	if countersDir != "" {
		err = os.MkdirAll(countersDir, 0o755)
		if err != nil {
			err = eb.Build().Str("countersDir", countersDir).Errorf("unable to create output directory for cover counter information: %w", err)
			return nil, err
		}
	}
	if metaDir != "" {
		err = os.MkdirAll(metaDir, 0o755)
		if err != nil {
			err = eb.Build().Str("metaDir", metaDir).Errorf("unable to create output directory for cover meta information: %w", err)
			return nil, err
		}
	}
	if metaDir == "" && countersDir == "" {
		return func() {}, nil
	}

	ch := make(chan os.Signal, 1)
	done := make(chan struct{})
	var stopOnce sync.Once
	signal.Notify(ch, sig)
	stop = func() {
		stopOnce.Do(func() {
			signal.Stop(ch)
			close(done)
		})
	}
	go func() {
		for {
			select {
			case <-done:
				return
			case s := <-ch:
				if countersDir != "" {
					t0 := time.Now()
					e := coverage.WriteCountersDir(countersDir)
					if e == nil {
						log.Info().Str("countersDir", countersDir).Stringer("signal", s).Dur("took", time.Since(t0)).Msg("successfully wrote cover counter information to directory")
					} else {
						log.Error().Err(e).Str("countersDir", countersDir).Stringer("signal", s).Msg("unable to write cover counter information to directory")
					}
				}
				if metaDir != "" {
					t0 := time.Now()
					e := coverage.WriteMetaDir(metaDir)
					if e == nil {
						log.Info().Str("metaDir", metaDir).Stringer("signal", s).Dur("took", time.Since(t0)).Msg("successfully wrote cover meta information to directory")
					} else {
						log.Error().Err(e).Str("metaDir", metaDir).Stringer("signal", s).Msg("unable to write cover meta information to directory")
					}
				}
			}
		}
	}()
	return stop, nil
}
