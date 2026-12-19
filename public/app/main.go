package main

import (
	"context"
	"os"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/app/commands/adr"
	"github.com/stergiotis/boxer/public/app/commands/capmap"
	"github.com/stergiotis/boxer/public/app/commands/capslock"
	"github.com/stergiotis/boxer/public/app/commands/compression"
	"github.com/stergiotis/boxer/public/app/commands/datacatalog"
	"github.com/stergiotis/boxer/public/app/commands/designsystem"
	"github.com/stergiotis/boxer/public/app/commands/egui2gen"
	"github.com/stergiotis/boxer/public/app/commands/enginelogd"
	"github.com/stergiotis/boxer/public/app/commands/errordemo"
	fairleadcli "github.com/stergiotis/boxer/public/app/commands/fairlead"
	"github.com/stergiotis/boxer/public/app/commands/findAnchor"
	finddivisionscmd "github.com/stergiotis/boxer/public/app/commands/finddivisions"
	"github.com/stergiotis/boxer/public/app/commands/grib"
	"github.com/stergiotis/boxer/public/app/commands/http"
	"github.com/stergiotis/boxer/public/app/commands/iconsgen"
	"github.com/stergiotis/boxer/public/app/commands/jackstay"
	"github.com/stergiotis/boxer/public/app/commands/keelsoncodec"
	"github.com/stergiotis/boxer/public/app/commands/keelsonddl"
	"github.com/stergiotis/boxer/public/app/commands/key"
	"github.com/stergiotis/boxer/public/app/commands/ladingfs"
	llmcmd "github.com/stergiotis/boxer/public/app/commands/llm"
	"github.com/stergiotis/boxer/public/app/commands/markdown"
	"github.com/stergiotis/boxer/public/app/commands/protogen"
	"github.com/stergiotis/boxer/public/app/commands/queryrunsd"
	"github.com/stergiotis/boxer/public/app/commands/runtimecodegen"
	"github.com/stergiotis/boxer/public/app/commands/sample"
	schemacli "github.com/stergiotis/boxer/public/app/commands/schema"
	"github.com/stergiotis/boxer/public/app/commands/stevedoredemo"
	"github.com/stergiotis/boxer/public/app/commands/swisstopo"
	"github.com/stergiotis/boxer/public/app/commands/sysmetricsd"
	"github.com/stergiotis/boxer/public/app/commands/watch"
	watchbillcli "github.com/stergiotis/boxer/public/app/commands/watchbill"
	"github.com/stergiotis/boxer/public/code"
	"github.com/stergiotis/boxer/public/config/env/envcli"
	"github.com/stergiotis/boxer/public/config/env/envdoc"
	badgercli "github.com/stergiotis/boxer/public/db/badger/cli"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/genbuildertest"
	"github.com/stergiotis/boxer/public/dev"
	"github.com/stergiotis/boxer/public/docgen"
	"github.com/stergiotis/boxer/public/gov"
	cli2 "github.com/stergiotis/boxer/public/hmi/cli"
	"github.com/stergiotis/boxer/public/observability"
	"github.com/stergiotis/boxer/public/observability/coverage"
	"github.com/stergiotis/boxer/public/observability/logging"
	"github.com/stergiotis/boxer/public/observability/ph"
	"github.com/stergiotis/boxer/public/observability/profiling"
	"github.com/stergiotis/boxer/public/observability/profiling/pprofhttp"
	"github.com/stergiotis/boxer/public/observability/tracing"
	"github.com/stergiotis/boxer/public/observability/vcs"
	"github.com/stergiotis/boxer/public/semistructured/cbor"
	lw "github.com/stergiotis/boxer/public/semistructured/leeway/cli"
	"github.com/urfave/cli/v3"

	// Side-effect imports: load env-var Specs from packages that are not
	// otherwise referenced by this binary, so `boxer env list` and the
	// envdoc generator see the full registered set (ADR-0009 §4).
	_ "github.com/stergiotis/boxer/public/keelson/runtime/introspect/introspecthost"
	_ "github.com/stergiotis/boxer/public/keelson/runtime/introspect/introspecthttp"
	_ "github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
	// The godep tables are registered from the carousel (so x/tools stays out
	// of appliance builds), which this binary does not link — without this
	// their BOXER_GODEP_* specs would be invisible to `boxer env list`. The
	// CLI already links x/tools for wasmsurvey, so it costs no dependency.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/introspect/providersgodep"
	// The launcher registers its ranking knob at init (ADR-0214 §SD8) and is
	// linked only by the graphical host, which this binary is not — without
	// this its BOXER_LAUNCHER_* spec would be invisible to `boxer env list`
	// and absent from doc/env-vars.md.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/launcher"
	// BOXER_LOGVIEWER_* (ADR-0345's update of 2026-10-30); read by the log
	// viewer, which only the graphical host links.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/logviewer"
	// BOXER_TRAILVIEWER_* (ADR-0350, proposed); read by the trail viewer,
	// which only the graphical host links.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/trailviewer"
	// KEELSON_APPS_OVERRIDE_SQL (ADR-0376); read by hostboot, which this
	// binary does not link.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/appoverride"
	// KEELSON_LAUNCHABLE_APPS_WHERE (ADR-0272); read by hostboot, which this
	// binary does not link.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/launchlimit"
	// KEELSON_SERVICES_WHERE (ADR-0352); read by the service host, which only
	// the graphical host links.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/servicehost"
	// BOXER_SESSIONDATA_* (ADR-0406, proposed); read by the session data
	// service, which only hostboot links.
	_ "github.com/stergiotis/boxer/public/keelson/runtime/sessiondata"
	_ "github.com/stergiotis/boxer/public/llm/openaichat"
	_ "github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse"
	// BOXER_KAFKA_*; declared by the kafka CLI, which no binary mounts. The
	// CLI already links franz-go, so it costs no dependency.
	_ "github.com/stergiotis/boxer/public/streaming/persisted/kafka/cli"
	// IMZERO2_BROWSER_TARGET_DIR (ADR-0278); read by a tab binary's
	// `bundle`, which this binary is not.
	_ "github.com/stergiotis/boxer/public/thestack/imzero2/browserhost/tabhost"
	// IMZERO2_DEPLOY_* (ADR-0085); declared by showcase/deploy.
	_ "github.com/stergiotis/boxer/showcase/deploy"
)

// newApp builds the boxer command tree. It is separate from mainC so a test
// can walk the tree without running it.
func newApp() (app *cli.Command) {
	app = &cli.Command{
		Name:                  "boxer",
		Copyright:             vcs.CopyrightInfo(),
		Usage:                 "code generation, governance, data tools and services for the boxer repository",
		UsageText:             "",
		ArgsUsage:             "",
		Version:               vcs.BuildVersionInfo(),
		Description:           "",
		DefaultCommand:        "",
		EnableShellCompletion: false,
		Flags: cli2.FlagsNilRemoved(
			logging.LoggingFlags,
			profiling.ProfilingFlags,
			pprofhttp.Flags,
			tracing.TracingFlags,
			docgen.DocFlags,
			dev.DebuggerFlags,
			dev.IoOverrideFlags,
			coverage.CoverageFlags),
		Commands: cli2.CommandsNilRemoved(
			errordemo.NewCliCommand(),
			cbor.NewCommand(),
			lw.NewCliCommand(),
			observability.NewCliCommand(),
			docgen.NewDocCli(),
			// The scene and CI helpers the shell scripts under scripts/ call
			// instead of carrying their own interpreter.
			dev.NewCliCommand(),
			envcli.NewCommand(envdoc.NewGenDocsCommand(), envdoc.NewGenEnvFileCommand()),
			gov.NewCliCommand(),
			finddivisionscmd.NewCliCommand(),
			code.NewCliCommand(genbuildertest.NewCliCommand()),
			badgercli.NewCliCommandBadger(),
			// Ported from the upstream repository's app/commands (P9). cbor/leeway/observability/
			// dev/env(=envgen)/gov are intentionally omitted as boxer wires them
			// from their home packages above; adversarialreview/clarityrate are
			// dropped (depended on the absent cmd/adversarial-review tree).
			adr.NewCliCommand(),
			capmap.NewCliCommand(),
			capslock.NewCliCommand(),
			stevedoredemo.NewCliCommand(),
			compression.NewCliCommand(),
			datacatalog.NewCliCommand(),
			designsystem.NewCliCommand(),
			fairleadcli.NewCliCommand(),
			findAnchor.NewCliCommand(),
			http.NewCliCommand(),
			key.NewCliCommand(),
			llmcmd.NewCliCommand(),
			enginelogd.NewCliCommand(),
			queryrunsd.NewCliCommand(),
			watchbillcli.NewCliCommand(),
			runtimecodegen.NewCliCommand(),
			keelsonddl.NewCliCommand(),
			jackstay.NewCliCommand(),
			ladingfs.NewCliCommand(),
			markdown.NewCliCommand(),
			sample.NewCliCommand(),
			swisstopo.NewCliCommand(),
			grib.NewCliCommand(),
			sysmetricsd.NewCliCommand(),
			schemacli.NewCliCommand(),
			watch.NewCliCommand(),
			// Codegen tools folded from cmd/* mains (entry-point standard).
			egui2gen.NewCliCommand(),
			iconsgen.NewCliCommand(),
			keelsoncodec.NewCliCommand(),
			protogen.NewCliCommand(),
		),
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			ctx, err := logging.Apply(ctx, cmd)
			if err != nil {
				return ctx, err
			}
			if err = observability.ApplyRuntime(ctx, cmd); err != nil {
				return ctx, err
			}
			return ctx, pprofhttp.Apply(ctx, cmd)
		},
		After: func(ctx context.Context, cmd *cli.Command) error {
			_ = pprofhttp.HandleExit(ctx, cmd)
			_ = observability.HandleExit(ctx, cmd)
			return nil
		},
	}
	return
}

func mainC() (exitCode int) {
	defer func() { _ = logging.Close() }() // after the error below was logged
	defer ph.PanicHandler(2, nil, nil)
	err := newApp().Run(context.Background(), os.Args)
	if err != nil {
		exitCode = 1
		log.Error().Stack().Err(err).Msg("an error occurred")
	}
	return
}
func main() {
	exitCode := mainC()
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}
