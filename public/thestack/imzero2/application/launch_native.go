//go:build !(js || wasip1)

package application

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/fontresolve"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
)

// imzero2Client is the render-client binary launched over the FFI transport.
// Its path is caller-supplied (Config.ClientBinary), so it is a Local program;
// the profiler wrappers below (flamegraph/valgrind/heaptrack) are Host tools
// that re-exec that same client path.
var imzero2Client = extbin.Declare(extbin.Program{
	Name:        "imzero2-client",
	Kind:        extbin.Local,
	InstallHint: "build the imzero2 client and point Config.ClientBinary at it",
})

// childShutdownGrace is how long CloseAll waits for the client process to
// exit after closing its stdin pipe before sending SIGKILL.
const childShutdownGrace = 2 * time.Second

// idlFingerprintFlag hands the client the fingerprint of the IDL this side's
// bindings were generated from.
const idlFingerprintFlag = "-idlFingerprint"

// profilerShutdownGrace is the same wait for a client run under a profiler
// (BOXER_IMZERO_DEBUG_MODE). The wrapper writes its report after the client
// has exited, and folding a long recording takes minutes.
const profilerShutdownGrace = 10 * time.Minute

type nativeProcess struct {
	cmd *exec.Cmd
	// grace is how long close waits for cmd to exit before killing it.
	grace     time.Duration
	cmdIn     io.WriteCloser
	cmdOut    io.ReadCloser
	cmdExited chan struct{}
}

// close flushes what is buffered for the client, closes its pipes and waits
// for it to exit. A client that does not read cannot hold up the flush for
// good: closing the pipe ends a write that is still blocked.
func (p *nativeProcess) close(flush func()) {
	if p.cmd == nil {
		flush()
	} else {
		flushed := make(chan struct{})
		go func() {
			defer close(flushed)
			flush()
		}()
		select {
		case <-flushed:
		case <-p.cmdExited:
		case <-time.After(childShutdownGrace):
		}
	}
	if p.cmdIn != nil {
		_ = p.cmdIn.Close()
	}
	if p.cmdOut != nil {
		_ = p.cmdOut.Close()
	}
	if p.cmd != nil && p.cmdExited != nil {
		select {
		case <-p.cmdExited:
		case <-time.After(p.grace):
			if p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			select {
			case <-p.cmdExited:
			case <-time.After(childShutdownGrace):
			}
		}
	}
}

func (inst *Application) launchTransport() (err error) {
	cfg := inst.Config
	if cfg.ClientBinary == "" {
		var in io.Reader
		var out io.Writer
		if cfg.ImZeroCmdInFile != "" {
			var f *os.File
			f, err = os.OpenFile(cfg.ImZeroCmdInFile, os.O_RDONLY, os.ModePerm)
			if err != nil {
				err = eb.Build().Str("path", cfg.ImZeroCmdInFile).Errorf("unable to open imZeroCmdInFile for reading: %w", err)
				return
			}
			inst.closers = append(inst.closers, f)
			in = f
			log.Info().Str("imZeroCmdInFile", cfg.ImZeroCmdInFile).Msg("using file for imzero ipc")
		} else {
			in = os.Stdin
		}
		if cfg.ImZeroCmdOutFile != "" {
			var f *os.File
			f, err = os.OpenFile(cfg.ImZeroCmdOutFile, os.O_WRONLY, os.ModePerm)
			if err != nil {
				for _, c := range inst.closers {
					_ = c.Close()
				}
				inst.closers = nil
				err = eb.Build().Str("path", cfg.ImZeroCmdOutFile).Errorf("unable to open imZeroCmdOutFile for writing: %w", err)
				return
			}
			inst.closers = append(inst.closers, f)
			out = f
			log.Info().Str("imZeroCmdOutFile", cfg.ImZeroCmdOutFile).Msg("using file for imzero ipc")
		} else {
			out = os.Stdout
		}
		inst.stdout = bufio.NewWriter(out)
		inst.stdin = bufio.NewReader(in)
		return
	}

	if cfg.DiscoverFonts {
		cfg.fillFonts(fontresolve.Resolver{Fontconfig: fontresolve.Fontconfig{}})
	}
	files := hostfonts.Files{Main: cfg.MainFontTTF, Bold: cfg.BoldFontTTF, Mono: cfg.MonoFontTTF,
		Phosphor: cfg.PhosphorFontTTF, Fallback: cfg.FallbackFontTTF}
	args := clientArgs(cfg)
	log.Info().Strs("args", args).Str("binary", cfg.ClientBinary).Msg("launching imzero client")
	var cmd *exec.Cmd
	debugMode := imzero2env.DebugMode.Get()
	switch debugMode {
	case "":
		cmd, err = imzero2Client.Command(context.Background(), extbin.Opts{Path: cfg.ClientBinary}, args...) //boxer:lint disable=CS020 reason="documented root: the client lives as long as the application and ends on the pipe's EOF handshake, not with a spawn ctx"
	case "flamegraph":
		args = slices.Concat([]string{
			"-o", "flamegraph.svg",
			"--",
			cfg.ClientBinary}, args)
		log.Info().Strs("args", args).Msg("starting imzero2 client executable with flamegraph (cargo install flamegraph)")
		cmd, err = extbin.Flamegraph.Command(context.Background(), extbin.Opts{}, args...) //boxer:lint disable=CS020 reason="documented root: the client lives as long as the application and ends on the pipe's EOF handshake, not with a spawn ctx"
	case "memcheck":
		args = slices.Concat([]string{
			"--leak-check=full",
			"--",
			cfg.ClientBinary}, args)
		log.Info().Strs("args", args).Msg("starting imzero2 client executable with valgrind memcheck")
		cmd, err = extbin.Valgrind.Command(context.Background(), extbin.Opts{}, args...) //boxer:lint disable=CS020 reason="documented root: the client lives as long as the application and ends on the pipe's EOF handshake, not with a spawn ctx"
	case "massif":
		args = slices.Concat([]string{
			"--tool=massif",
			"--threshold=0.1",
			"--",
			cfg.ClientBinary}, args)
		log.Info().Strs("args", args).Msg("starting imzero2 client executable with valgrind massif")
		cmd, err = extbin.Valgrind.Command(context.Background(), extbin.Opts{}, args...) //boxer:lint disable=CS020 reason="documented root: the client lives as long as the application and ends on the pipe's EOF handshake, not with a spawn ctx"
	case "heaptrack":
		args = slices.Concat([]string{cfg.ClientBinary}, args)
		log.Info().Strs("args", args).Msg("starting imzero2 client executable with heaptrack")
		cmd, err = extbin.Heaptrack.Command(context.Background(), extbin.Opts{}, args...) //boxer:lint disable=CS020 reason="documented root: the client lives as long as the application and ends on the pipe's EOF handshake, not with a spawn ctx"
	default:
		err = eb.Build().Str("debugMode", debugMode).Strs("possible", []string{"flamegraph", "memcheck", "massif", "heaptrack"}).Errorf("unhandled debug mode BOXER_IMZERO_DEBUG_MODE")
		return
	}
	if err != nil {
		return eb.Build().Str("debugMode", debugMode).Str("binary", cfg.ClientBinary).Errorf("resolve imzero client binary: %w", err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return eb.Build().Str("path", cfg.ClientBinary).Errorf("error while creating stdin pipe: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		return eb.Build().Str("path", cfg.ClientBinary).Errorf("error while creating stdout pipe: %w", err)
	}
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = os.Stderr
	w, werr := newWaker(cmd)
	if werr != nil {
		log.Warn().Err(werr).Msg("no wake channel to the client; it keeps its cadence")
	}
	var lane *audioLane
	if imzero2env.HeadlessListen.Get() != "" {
		var lerr error
		if lane, lerr = newAudioLane(cmd); lerr != nil {
			log.Warn().Err(lerr).Msg("no audio lane to the client; the session has no audio device")
		}
	}
	err = cmd.Start()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		_ = outR.Close()
		_ = outW.Close()
		if w != nil {
			_ = w.Close()
		}
		if lane != nil {
			_ = lane.Close()
		}
		return eb.Build().Str("path", cfg.ClientBinary).Errorf("error while running main loop in external binary: %w", err)
	}
	_ = inR.Close()
	_ = outW.Close()
	if !strings.EqualFold(imzero2env.IdsFonts.Get(), "on") {
		hostfonts.Set(files)
	}
	installTextMetrics(cfg, files)

	inst.proc = nativeProcess{
		cmd:       cmd,
		cmdIn:     inW,
		cmdOut:    outR,
		cmdExited: make(chan struct{}),
		grace:     childShutdownGrace,
	}
	if debugMode != "" {
		inst.proc.grace = profilerShutdownGrace
	}
	inst.stdout = bufio.NewWriter(inW)
	inst.stdin = bufio.NewReader(outR)
	if w != nil {
		w.start()
		inst.closers = append(inst.closers, w)
	}
	if lane != nil {
		lane.start()
		inst.closers = append(inst.closers, lane)
	}
	go func() {
		e := cmd.Wait()
		inst.shutdown.Store(true)
		close(inst.proc.cmdExited)
		if lane != nil {
			_ = lane.Close()
		}
		if w != nil {
			_ = w.Close()
		}
		if e != nil {
			log.Error().Err(e).Str("path", cfg.ClientBinary).Msg("imzero binary exited abnormally")
		} else {
			log.Info().Str("path", cfg.ClientBinary).Msg("imzero binary exited cleanly")
		}
	}()
	return
}

// clientArgs is the client's command line after the binary: the imzero2
// command, the IDL fingerprint and the configured fonts, window and tweaks.
func clientArgs(cfg *Config) (args []string) {
	args = make([]string, 0, 32)
	args = append(args, "imzero2", idlFingerprintFlag, fmt.Sprintf("%016x", bindings.IdlFingerprint))
	if cfg.MainFontTTF != "" {
		args = append(args, "-mainFontTTF", cfg.MainFontTTF)
	}
	if cfg.MonoFontTTF != "" {
		args = append(args, "-monoFontTTF", cfg.MonoFontTTF)
	}
	if cfg.PhosphorFontTTF != "" {
		args = append(args, "-phosphorFontTTF", cfg.PhosphorFontTTF)
	}
	if cfg.FallbackFontTTF != "" {
		args = append(args, "-fallbackFontTTF", cfg.FallbackFontTTF)
	}
	if cfg.BoldFontTTF != "" {
		args = append(args, "-boldFontTTF", cfg.BoldFontTTF)
	}
	if cfg.MainFontSizeInPixels > 0 {
		args = append(args, "-mainFontSizeInPixels", fmt.Sprintf("%g", cfg.MainFontSizeInPixels))
	}
	addTweak := func(prefix string, tw FontTweakConfig) {
		if tw.Scale != 0 && tw.Scale != 1.0 {
			args = append(args, "-"+prefix+"Scale", fmt.Sprintf("%g", tw.Scale))
		}
		if tw.YOffsetFactor != 0 {
			args = append(args, "-"+prefix+"YOffsetFactor", fmt.Sprintf("%g", tw.YOffsetFactor))
		}
		if tw.YOffset != 0 {
			args = append(args, "-"+prefix+"YOffset", fmt.Sprintf("%g", tw.YOffset))
		}
	}
	addTweak("mainFont", cfg.MainFontTweak)
	addTweak("monoFont", cfg.MonoFontTweak)
	addTweak("phosphorFont", cfg.PhosphorFontTweak)
	addTweak("fallbackFont", cfg.FallbackFontTweak)
	if cfg.ImZeroSkiaClientConfig != nil {
		args = cfg.ImZeroSkiaClientConfig.PassthroughArgs(args)
	}
	return
}
