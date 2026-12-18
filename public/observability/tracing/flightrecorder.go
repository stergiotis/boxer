package tracing

import (
	"context"
	"os"
	"os/signal"
	"runtime/trace"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/config/env/envcli"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/urfave/cli/v3"
)

const (
	flightRecorderFlushOnSignalFlag = "flightRecorderFlushOnSignal"
	flightRecorderExitOnSignalFlag  = "flightRecorderExitOnSignal"
)

var (
	flightRecorderMu         sync.Mutex
	flightRecorder           *trace.FlightRecorder
	flightRecorderSignalStop func()

	flightRecorderOutputMtx sync.Mutex
)

// Environment variable declarations for the tracing subsystem.
var (
	// FlightRecorder is the BOXER_FLIGHT_RECORDER env-var spec.
	FlightRecorder = env.NewBool(env.Spec{
		Name:        "BOXER_FLIGHT_RECORDER",
		Description: "enable the Go runtime flight recorder",
		Category:    env.CategoryObservability,
		CliFlagName: "flightRecorder",
	})

	// FlightRecorderOutputFile is the BOXER_FLIGHT_RECORDER_OUTPUT_FILE env-var spec.
	FlightRecorderOutputFile = env.NewPath(env.Spec{
		Name:        "BOXER_FLIGHT_RECORDER_OUTPUT_FILE",
		Default:     "flightRecorder.trace",
		Description: "destination path for the flight recorder trace dump (use '-' for stdout)",
		Category:    env.CategoryObservability,
		CliFlagName: "flightRecorderOutputFile",
	})
)

// NewTracingFlags returns a fresh slice of CLI flags configuring the flight recorder.
func NewTracingFlags() []cli.Flag {
	return []cli.Flag{
		envcli.Flag(FlightRecorder),
		&cli.StringSliceFlag{
			Name:     flightRecorderFlushOnSignalFlag,
			Category: string(env.CategoryObservability),
			Usage:    "write the flight recorder's trace when one of these signals arrives (SIGUSR1, SIGUSR2, SIGCHLD, SIGTERM, SIGINT, SIGPIPE); the signal is then left to the command's own handling",
		},
		&cli.BoolFlag{
			Name:     flightRecorderExitOnSignalFlag,
			Category: string(env.CategoryObservability),
			Usage:    "exit with code 1 after writing the trace on SIGINT, SIGTERM or SIGPIPE; for a command with no handler of its own for them, which would otherwise not stop on the first",
		},
		envcli.Flag(FlightRecorderOutputFile),
	}
}

// TracingFlags is the default shared flag slice for CLI hosts.
var TracingFlags = NewTracingFlags()

func resolveFlightRecorderEnabled(cmd *cli.Command) bool {
	name := FlightRecorder.Spec().CliFlagName
	if cmd != nil && cmd.IsSet(name) {
		return cmd.Bool(name)
	}
	return FlightRecorder.Get()
}

func resolveFlightRecorderOutputFile(cmd *cli.Command) string {
	name := FlightRecorderOutputFile.Spec().CliFlagName
	if cmd != nil && cmd.IsSet(name) {
		return cmd.String(name)
	}
	return FlightRecorderOutputFile.Get()
}

// Apply activates the Go runtime flight recorder and optional signal flush
// handler according to cmd flags and environment specs. Call this from the
// command's Before hook after logging.Apply.
func Apply(ctx context.Context, cmd *cli.Command) (err error) {
	if !resolveFlightRecorderEnabled(cmd) {
		return nil
	}

	var signalNames []string
	var exitOnSignal bool
	if cmd != nil {
		signalNames = cmd.StringSlice(flightRecorderFlushOnSignalFlag)
		exitOnSignal = cmd.Bool(flightRecorderExitOnSignalFlag)
	}

	var signals []os.Signal
	if len(signalNames) > 0 {
		signals = make([]os.Signal, 0, len(signalNames))
		signalLuName := []string{"SIGUSR1", "SIGUSR2", "SIGCHLD", "SIGTERM", "SIGINT", "SIGPIPE"}
		signalLuSig := []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGCHLD, syscall.SIGTERM, syscall.SIGINT, syscall.SIGPIPE}
		for _, s := range signalNames {
			i := slices.Index(signalLuName, s)
			if i < 0 {
				return eb.Build().Strs("possible", signalLuName).Str("given", s).Errorf("given signal name is invalid")
			}
			signals = append(signals, signalLuSig[i])
		}
	}

	cfg := trace.FlightRecorderConfig{
		MinAge:   time.Second * 10,
		MaxBytes: 128 * 1024 * 1024,
	}
	fr := trace.NewFlightRecorder(cfg)
	if err = fr.Start(); err != nil {
		return eh.Errorf("unable to start flight recorder: %w", err)
	}

	var prevStop func()
	var prevFR *trace.FlightRecorder
	var newStop func()

	if len(signals) > 0 {
		sigChan := make(chan os.Signal, 1)
		done := make(chan struct{})
		var stopOnce sync.Once
		signal.Notify(sigChan, signals...)
		newStop = func() {
			stopOnce.Do(func() {
				signal.Stop(sigChan)
				close(done)
			})
		}
		outputFile := resolveFlightRecorderOutputFile(cmd)
		// lifetime: bounded by HandleExit (which calls newStop and closes done).
		go func() {
			for {
				select {
				case <-done:
					return
				case sig := <-sigChan:
					_ = writeFlightRecorderTrace(outputFile, false)
					// A command that handles SIGINT or SIGTERM itself — a
					// host draining its windows — must not be cut short
					// here; exiting is opt-in.
					switch sig {
					case syscall.SIGINT, syscall.SIGTERM, syscall.SIGPIPE:
						if exitOnSignal {
							log.Info().Str("signal", sig.String()).Msg("caught signal, exiting with exit code 1")
							os.Exit(1)
						}
					}
				}
			}
		}()
	}

	flightRecorderMu.Lock()
	prevStop = flightRecorderSignalStop
	prevFR = flightRecorder
	flightRecorder = fr
	flightRecorderSignalStop = newStop
	flightRecorderMu.Unlock()

	if prevStop != nil {
		prevStop()
	}
	if prevFR != nil {
		prevFR.Stop()
	}

	log.Info().Msg("started golang flight recorder")
	return nil
}

func writeFlightRecorderTrace(d string, wait bool) (err error) {
	if wait {
		flightRecorderOutputMtx.Lock()
	} else if !flightRecorderOutputMtx.TryLock() {
		// already writing, do nothing
		return nil
	}
	defer flightRecorderOutputMtx.Unlock()

	flightRecorderMu.Lock()
	fr := flightRecorder
	flightRecorderMu.Unlock()

	if fr == nil || !fr.Enabled() {
		return nil
	}
	toStdout := d == "" || d == "-"
	if toStdout {
		_, err = fr.WriteTo(os.Stdout)
	} else {
		var f *os.File
		f, err = os.Create(d)
		if err != nil {
			err = eb.Build().Str("path", d).Errorf("unable to open file for writing flight recorder output trace data: %w", err)
		} else {
			_, err = fr.WriteTo(f)
			// Closed here rather than deferred: the log below reports the
			// outcome, and a deferred close would run after it -- reporting a
			// trace that failed to flush as one that was written.
			cerr := f.Close()
			if err == nil && cerr != nil {
				err = eb.Build().Str("path", d).Errorf("unable to close flight recorder output trace file: %w", cerr)
			}
		}
	}
	if err == nil {
		if toStdout {
			log.Info().Msg("wrote flight recorder output trace data to stdout")
		} else {
			log.Info().Str("file", d).Msg("wrote flight recorder output trace data to file")
		}
	} else {
		log.Warn().Err(err).Msg("unable to write flight recorder output trace data, skipping")
	}
	return err
}

// HandleExit flushes any active flight recorder trace, stops the flight
// recorder, and unregisters any signal flush handler.
func HandleExit(ctx context.Context, cmd *cli.Command) (err error) {
	flightRecorderMu.Lock()
	stop := flightRecorderSignalStop
	flightRecorderSignalStop = nil
	fr := flightRecorder
	flightRecorderMu.Unlock()

	if stop != nil {
		stop()
	}
	if fr == nil {
		return nil
	}
	err = writeFlightRecorderTrace(resolveFlightRecorderOutputFile(cmd), true)

	flightRecorderMu.Lock()
	if flightRecorder == fr {
		flightRecorder = nil
	}
	flightRecorderMu.Unlock()
	fr.Stop()
	return err
}

// TracingHandleExit flushes and stops the flight recorder. Prefer HandleExit
// when callers want the flush error returned.
func TracingHandleExit(ctx context.Context, cmd *cli.Command) {
	_ = HandleExit(ctx, cmd)
}
