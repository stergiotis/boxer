package application

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
	"github.com/stergiotis/boxer/public/thestack/imzero2/metrics"
)

type Application struct {
	endianess                   binary.ByteOrder
	channel                     *runtime.InlineIoChannel[*runtime.Unmarshaller]
	fffi                        *runtime.Fffi2[*runtime.Unmarshaller]
	FffiEstablishedHandler      func(fffi *runtime.Fffi2[*runtime.Unmarshaller]) error
	BeforeFirstFrameInitHandler func() error
	RenderLoopHandler           func() error
	Config                      *Config
	shutdown                    atomic.Bool
	stdout                      *bufio.Writer
	stdin                       *bufio.Reader
	closers                     []io.Closer
	unmarshaller                *runtime.Unmarshaller

	proc      nativeProcess
	closeOnce sync.Once

	errMu      sync.Mutex
	channelErr error
}

func NewApplication(cfg *Config, unmarshaller *runtime.Unmarshaller) *Application {
	return &Application{
		Config:       cfg,
		unmarshaller: unmarshaller,
	}
}

func (inst *Application) Launch() (err error) {
	inst.endianess = binary.NativeEndian
	if err = inst.launchTransport(); err != nil {
		return
	}
	inst.channel = runtime.NewInlineIoChannel[*runtime.Unmarshaller](inst.unmarshaller,
		inst.stdin,
		inst.stdout,
		inst.endianess,
		inst.handleNonNilError,
		nil)
	inst.fffi = runtime.NewFffi2[*runtime.Unmarshaller](inst.channel)
	return
}

var ErrNeedsToBeLaunchedBeforeRun = errors.New("application needs to be launched before run")

// Channel is the FFFI2 transport Launch established, or nil before Launch.
func (inst *Application) Channel() *runtime.InlineIoChannel[*runtime.Unmarshaller] {
	return inst.channel
}

func defaultRenderLoopHandler() error {
	return nil
}

// Begin does everything Run does before its first frame: the established
// and first-frame handlers, the render-goroutine binding, the default loop
// handler. Run is Begin, Step until the loop should stop, and the closers;
// a host that owns the frame cadence — a browser worker calling a frame
// export per tick (ADR-0077 O2) — calls the three itself.
func (inst *Application) Begin() (err error) {
	if inst.channel == nil {
		return ErrNeedsToBeLaunchedBeforeRun
	}
	if inst.FffiEstablishedHandler != nil {
		err = inst.FffiEstablishedHandler(inst.fffi)
		if err != nil {
			err = eh.Errorf("FfiEstablishedHandler returned an error: %w", err)
			return
		}
	}
	if imzero2env.RenderGoroutineCheck.Get() {
		inst.fffi.BindToCurrentGoroutine()
		log.Info().Msg("imzero2: FFFI channel bound to the render goroutine; a call from any other goroutine panics")
	}
	if inst.BeforeFirstFrameInitHandler != nil {
		err = inst.BeforeFirstFrameInitHandler()
		if err != nil {
			err = eh.Errorf("BeforeFirstFrameInitHandler returned an error: %w", err)
			return
		}
	}
	if inst.RenderLoopHandler == nil {
		inst.RenderLoopHandler = defaultRenderLoopHandler
	}
	return
}

// Step runs one frame: the render loop handler and the byte accounting.
// more is false once the loop should stop (Shutdown, channel EOF/error, or an
// error returned by RenderLoopHandler); err carries any non-shutdown error.
func (inst *Application) Step() (more bool, err error) {
	if err = inst.recordedError(); err != nil {
		return false, err
	}
	if !inst.shouldProceed() {
		return false, nil
	}
	marshaller := inst.channel.Marshaller()
	marshaller.ResetWrittenBytes()
	if inst.unmarshaller != nil {
		inst.unmarshaller.ResetReadBytes()
	}
	yieldToOtherGoroutines()
	if e := inst.RenderLoopHandler(); e != nil {
		if chErr := inst.recordedError(); chErr != nil {
			return false, chErr
		}
		if inst.shutdown.Load() {
			return false, nil
		}
		inst.shutdown.Store(true)
		return false, e
	}
	yieldToOtherGoroutines()
	read := 0
	if inst.unmarshaller != nil {
		read = inst.unmarshaller.GetReadBytes()
	}
	metrics.Current.RecordBytes(marshaller.GetWrittenBytes(), read)
	if err = inst.recordedError(); err != nil {
		return false, err
	}
	if !inst.shouldProceed() {
		return false, nil
	}
	return true, nil
}

func (inst *Application) recordedError() error {
	if typed.HasErrors() {
		return typed.GetError()
	}
	inst.errMu.Lock()
	err := inst.channelErr
	inst.errMu.Unlock()
	return err
}

// CloseAll flushes the output stream, closes the client pipes, waits briefly
// for a launched child process to exit (killing it on timeout), and closes all
// registered resources. Idempotent.
func (inst *Application) CloseAll() {
	inst.closeOnce.Do(func() {
		inst.shutdown.Store(true)
		inst.proc.close(func() {
			if inst.stdout != nil {
				_ = inst.stdout.Flush()
			}
		})
		for _, c := range inst.closers {
			_ = c.Close()
		}
	})
}

func (inst *Application) Run() (err error) {
	if err = inst.Begin(); err != nil {
		return
	}
	defer inst.CloseAll()
	for {
		more, e := inst.Step()
		if !more {
			err = e
			return
		}
	}
}

// Shutdown asks the render loop to stop at the next frame boundary, so that
// Run returns normally and its caller's deferred cleanup runs. It is safe to
// call from any goroutine — including a signal handler — and is idempotent.
//
// It does not preempt an in-flight frame: a loop blocked reading from a wedged
// client will not observe this. A caller that must bound the wait (a signal
// handler, a supervisor) needs its own escalation path.
func (inst *Application) Shutdown() {
	inst.shutdown.Store(true)
}

func (inst *Application) shouldProceed() bool {
	return !inst.shutdown.Load()
}

func (inst *Application) handleNonNilError(err error) {
	if inst.shutdown.Load() {
		return
	}
	// All three of these are expected during shutdown — io.EOF on the next
	// read after Rust closed its writer, syscall.EPIPE on the next write
	// after Rust closed its reader, and os.ErrClosed once exec.Cmd's
	// finalizer has actually called Close() on the StdinPipe/StdoutPipe
	// ends after cmd.Wait() returned. The cmd.Wait() goroutine logs the
	// actual exit status; here we just stop the render loop.
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.EPIPE) || errors.Is(err, os.ErrClosed) {
		inst.shutdown.Store(true)
		return
	}
	log.Error().Err(err).Msg("error while communicating through inline channel")
	inst.errMu.Lock()
	if inst.channelErr == nil {
		inst.channelErr = err
	}
	inst.errMu.Unlock()
	inst.shutdown.Store(true)
}
