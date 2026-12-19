// Package hostmain is the imzero2 host binary's body as a library: the
// command tree of the desktop and headless host — the `imzero2` group with
// `demo`, `drive` and `scene`, the observability and watchbill commands —
// with the logging, profiling, tracing, debugger and coverage flags, and the
// exit hooks that flush them. It is the native counterpart of
// [github.com/stergiotis/boxer/public/thestack/imzero2/browserhost/tabhost]
// (ADR-0278), and reads the same way. A host binary is a `package main` that
// imports the apps it adds and hands its root cli.Command to [New]:
//
//	var host = hostmain.New(hostmain.Options{},
//		&cli.Command{Name: "acme", Version: vcs.BuildVersionInfo(), Before: logging.Apply})
//
//	func main() { host.Main() }
//
// Apps register at package initialisation into app.DefaultRegistry, so a
// blank import of an app's package is what makes `imzero2 demo --launch` and
// `imzero2 scene` see it. The carousel, which carries the `demo` command, links
// boxer's own apps; a binary built on this package adds its own beside them.
//
// The root cli.Command stays the binary's own, so its name and version are
// the binary's and the entry-point standard holds where it is checked, in the
// main package. [New] adds the flags, the subcommands and the exit hook.
package hostmain

import (
	"context"
	"os"
	"slices"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	watchbillcli "github.com/stergiotis/boxer/public/app/commands/watchbill"
	"github.com/stergiotis/boxer/public/dev"
	"github.com/stergiotis/boxer/public/keelson/runtime/logbridge"
	"github.com/stergiotis/boxer/public/keelson/runtime/loghost"
	"github.com/stergiotis/boxer/public/observability"
	"github.com/stergiotis/boxer/public/observability/coverage"
	"github.com/stergiotis/boxer/public/observability/logging"
	"github.com/stergiotis/boxer/public/observability/profiling"
	"github.com/stergiotis/boxer/public/observability/profiling/pprofhttp"
	"github.com/stergiotis/boxer/public/observability/tracing"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient/drivecmd"
	demo "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/carousel"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview/htmlcmd"
	"github.com/stergiotis/boxer/public/thestack/imzero2/fontresolve/fontscmd"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene/scenecmd"
)

// Options configure a host binary. The zero value is the stock host; each
// choice a binary gains is added here as a field, as tabhost.Options does
// for the tab.
type Options struct {
	// ExtraImzero2Commands appends additional subcommands under the `imzero2`
	// command group (for example, repo-specific deploy or codegen commands).
	ExtraImzero2Commands []*cli.Command
}

// Program is one host binary: its root cli.Command and the log bridge the
// `imzero2` group installs, which the exit hook closes.
type Program struct {
	opts           Options
	app            *cli.Command
	closeLogBridge func(ctx context.Context) error
}

// logBridgeCloseBudget bounds the log bridge's final drain at exit, which
// runs after the command returned and so after any ctx of its own ended.
const logBridgeCloseBudget = 5 * time.Second

// New builds the program around cliApp, which carries the binary's name,
// version and logging hook; New appends the host's flags and commands and
// sets the exit hook, after an After the binary set. Call it once.
func New(opts Options, cliApp *cli.Command) (inst *Program) {
	inst = &Program{opts: opts, app: cliApp, closeLogBridge: logbridge.NopCloser()}
	cliApp.Flags = slices.Concat(cliApp.Flags,
		logging.LoggingFlags,
		profiling.ProfilingFlags,
		pprofhttp.Flags,
		tracing.TracingFlags,
		dev.DebuggerFlags,
		dev.IoOverrideFlags,
		coverage.CoverageFlags)
	imzCmds := []*cli.Command{
		demo.NewCommand(),
		drivecmd.NewCommand(),
		scenecmd.NewCommand(),
		fontscmd.NewCommand(),
		htmlcmd.NewCommand(),
	}
	imzCmds = append(imzCmds, opts.ExtraImzero2Commands...)
	cliApp.Commands = append(cliApp.Commands,
		&cli.Command{
			Name: "imzero2",
			// Install the bridge in the subcommand's Before so it runs AFTER
			// the root's Before has installed the configured log.Logger via
			// logging.Apply. The bridge wraps the final writer; running here
			// keeps the wrap order (writer → bridge) regardless of --logFormat.
			Before: func(ctx context.Context, cmd *cli.Command) (_ context.Context, err error) {
				inst.closeLogBridge = loghost.Install(ctx)
				return
			},
			Commands: imzCmds,
		},
		observability.NewCliCommand(),
		// The job child of ADR-0344 §SD4 is this binary running
		// `watchbill run --job <id>`; the verb lives here for that.
		watchbillcli.NewCliCommand(),
	)
	before := cliApp.Before
	cliApp.Before = func(ctx context.Context, cmd *cli.Command) (outCtx context.Context, err error) {
		outCtx = ctx
		if before != nil {
			var next context.Context
			next, err = before(ctx, cmd)
			if err != nil {
				return outCtx, err
			}
			if next != nil {
				outCtx = next
			}
		}
		if err = observability.ApplyRuntime(outCtx, cmd); err != nil {
			return outCtx, err
		}
		return outCtx, pprofhttp.Apply(outCtx, cmd)
	}
	after := cliApp.After
	cliApp.After = func(ctx context.Context, cmd *cli.Command) (err error) {
		if after != nil {
			err = after(ctx, cmd)
		}
		if e := pprofhttp.HandleExit(ctx, cmd); e != nil {
			log.Warn().Err(e).Msg("hostmain: pprofhttp exit")
		}
		if e := observability.HandleExitRuntime(ctx, cmd); e != nil {
			log.Warn().Err(e).Msg("hostmain: observability exit")
		}
		return
	}
	return
}

// Main runs the program on the process arguments and exits non-zero when it
// failed.
func (inst *Program) Main() {
	if err := inst.Run(context.Background(), os.Args); err != nil { //boxer:lint disable=CS020 reason="documented root: the body of a main function; Run takes the ctx for a caller that has one"
		os.Exit(1)
	}
}

// Run runs the program on args, the program name first as in os.Args, logs
// any error it returns before closing the log bridge and log file, and
// flushes both on return.
func (inst *Program) Run(ctx context.Context, args []string) (err error) {
	defer func() {
		closeBridge := inst.closeLogBridge
		inst.closeLogBridge = logbridge.NopCloser()
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logBridgeCloseBudget)
		if bErr := closeBridge(closeCtx); bErr != nil {
			log.Warn().Err(bErr).Msg("hostmain: log bridge close")
		}
		cancel()
		_ = logging.Close()
	}()
	err = inst.app.Run(ctx, args)
	if err != nil {
		log.Error().Stack().Err(err).Msg("an error occurred")
	}
	return
}
