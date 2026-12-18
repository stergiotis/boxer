package observability

import (
	"context"
	"errors"
	"slices"

	"github.com/stergiotis/boxer/public/observability/coverage"
	"github.com/stergiotis/boxer/public/observability/logging"
	"github.com/stergiotis/boxer/public/observability/profiling"
	"github.com/stergiotis/boxer/public/observability/tracing"
	"github.com/urfave/cli/v3"
)

func NewCliCommand() *cli.Command {
	return &cli.Command{
		Name:  "observability",
		Usage: "observability tools",
		Commands: slices.Concat(
			tracing.NewCliCommands(),
		),
	}
}

// ApplyRuntime activates profiling, tracing, and coverage from parsed CLI flags
// and environment specs. Call this after logging.Apply so startup messages use
// the configured logger. Hosts that also mount pprofhttp.Flags call
// pprofhttp.Apply separately.
func ApplyRuntime(ctx context.Context, cmd *cli.Command) (err error) {
	if err = profiling.Apply(ctx, cmd); err != nil {
		return err
	}
	if err = tracing.Apply(ctx, cmd); err != nil {
		_ = profiling.HandleExit(ctx, cmd)
		return err
	}
	if err = coverage.Apply(ctx, cmd); err != nil {
		_ = tracing.HandleExit(ctx, cmd)
		_ = profiling.HandleExit(ctx, cmd)
		return err
	}
	return nil
}

// Apply configures logging followed by ApplyRuntime.
func Apply(ctx context.Context, cmd *cli.Command) (outCtx context.Context, err error) {
	outCtx, err = logging.Apply(ctx, cmd)
	if err != nil {
		return outCtx, err
	}
	if outCtx != nil {
		ctx = outCtx
	}
	if err = ApplyRuntime(ctx, cmd); err != nil {
		_ = logging.HandleExit(ctx, cmd)
		return outCtx, err
	}
	return outCtx, nil
}

// HandleExitRuntime flushes and stops profiling, tracing, and coverage without
// closing the log file, allowing callers with a log bridge to drain logs before
// calling logging.HandleExit.
func HandleExitRuntime(ctx context.Context, cmd *cli.Command) (err error) {
	return errors.Join(
		profiling.HandleExit(ctx, cmd),
		tracing.HandleExit(ctx, cmd),
		coverage.HandleExit(ctx, cmd),
	)
}

// HandleExit tears down profiling, tracing, coverage, and logging in order.
func HandleExit(ctx context.Context, cmd *cli.Command) (err error) {
	return errors.Join(
		HandleExitRuntime(ctx, cmd),
		logging.HandleExit(ctx, cmd),
	)
}
