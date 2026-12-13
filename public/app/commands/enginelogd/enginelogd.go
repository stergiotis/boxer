// Package enginelogd is the standalone engine log reader (ADR-0421,
// proposed): it follows the request log and the expert log of an inference
// server on the machine it runs on and stores each line as a row of the
// trail on boxer.facts. It keeps no state: at start it asks the store how
// far each file is stored and continues after that. One reader per pair of
// files; a second reader of the same files stores every line twice.
package enginelogd

import (
	"context"
	"os/signal"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/config/env/envcli"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/data/storeexec"
	"github.com/stergiotis/boxer/public/keelson/runtime/enginetrail"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/runinfo"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence"
)

// NewCliCommand returns the `enginelogd` subcommand. Each flag is the CLI
// face of a registry entry; the facts server is the one CLICKHOUSE_ENDPOINT
// names, as for the runtime's other writers.
func NewCliCommand() *cli.Command {
	return &cli.Command{
		Name:  "enginelogd",
		Usage: "follow a local inference server's request log and expert log and store each line as a row of the trail on boxer.facts (ADR-0421 engine log reader)",
		Flags: []cli.Flag{
			envcli.Flag(enginetrail.RequestLog, envcli.WithFlagName("requests")),
			envcli.Flag(enginetrail.ExpertLog, envcli.WithFlagName("experts")),
			envcli.Flag(enginetrail.Poll, envcli.WithFlagName("poll")),
		},
		Action: run,
	}
}

func run(cliCtx context.Context, _ *cli.Command) (err error) {
	ctx, stop := signal.NotifyContext(cliCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	runInst, err := runinfo.Init()
	if err != nil {
		return eh.Errorf("enginelogd: runinfo: %w", err)
	}
	logger := runinfo.TagLogger(log.Logger, runInst)
	exec, err := storeexec.ConnectFromEnv(ctx)
	if err != nil {
		return eh.Errorf("enginelogd: the facts server: %w", err)
	}
	// The rows carry ids minted from the facts table's stream (ADR-0405),
	// keyed by the line's file and offset; a generator that cannot be
	// built leaves them derived from the same key.
	var rowIds identifier.IdGeneratorI
	if gen, gerr := chstore.NewRowIdGenerator(exec, chstore.Config{Database: factsschema.DatabaseName}); gerr == nil {
		rowIds = gen
	} else {
		logger.Warn().Err(gerr).Msg("enginelogd: no row id generator; row ids are derived from their keys")
	}
	rec := trail.NewRecorder(exec, runInst.RunId, logger, trail.WithOriginBy(evidence.OriginBySelf), trail.WithRowIds(rowIds))
	defer rec.Close()

	reader, err := enginetrail.New(enginetrail.ConfigFromEnv(), rec, logger)
	if err != nil {
		return eh.Errorf("enginelogd: %w", err)
	}
	logger.Info().Str("requests", enginetrail.RequestLog.Get()).Str("experts", enginetrail.ExpertLog.Get()).Msg("enginelogd: following")
	err = reader.Run(ctx)
	st := reader.Stats()
	logger.Info().Uint64("rows", st.Rows).Uint64("malformed", st.Malformed).Uint64("unstored", st.Unstored).
		Int64("request_log_resets", st.Requests.Resets).Int64("expert_log_resets", st.Experts.Resets).
		Dur("ran", time.Since(runInst.StartedAt)).Msg("enginelogd: stopped")
	return
}
