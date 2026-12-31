package demo

import (
	gocontext "context"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/widgets"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/config"

	"github.com/stergiotis/boxer/apps/capinspector"
	// The families whose books this host mints (ADR-0415): each registers
	// itself with the book registry; sqlapplet and the workstatelet catalog
	// are linked below.
	_ "github.com/stergiotis/boxer/apps/chatlet"
	_ "github.com/stergiotis/boxer/apps/notebooklet"
	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/apps/sqlapplet"
	// The in-tree book of workstatelet documents registers itself.
	_ "github.com/stergiotis/boxer/apps/workstatelets"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/appletstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/audit"
	"github.com/stergiotis/boxer/public/keelson/runtime/hostboot"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providersgodep"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/application"
)

// signalShutdownGrace bounds how long a signal-driven shutdown waits for the
// render loop to reach a frame boundary before forcing the process down.
const signalShutdownGrace = 10 * time.Second

func NewCommand() *cli.Command {
	cfg := &application.Config{
		MainFontTTF:            "",
		ImZeroSkiaClientConfig: &application.ImZeroClientConfig{},
	}
	return &cli.Command{
		Name: "demo",
		Description: "Launch the imzero2 demo carousel.\n\n" +
			"Discovery:\n" +
			"   imzero2 demo --list                  # PrettyCompact table of every registered app\n" +
			"   imzero2 demo --list --list-format Markdown\n" +
			"   imzero2 demo --list --list-output apps.arrow   # also dump Arrow IPC stream\n" +
			"\n" +
			"Non-interactive launch — bare identifier shorthand:\n" +
			"   imzero2 demo --launch play           # shorthand for: subject_alias = 'play'\n" +
			"   imzero2 demo --launch regex_explorer\n" +
			"\n" +
			"For richer predicates, --launch is a SQL WHERE clause over the\n" +
			"registered-applications table from --list; the runtime wraps it as\n" +
			"`SELECT id FROM table WHERE <expr>` and evaluates via clickhouse-local:\n" +
			"   imzero2 demo --launch \"subject_alias IN ('play','widgets')\"\n" +
			"   imzero2 demo --launch \"legacy_code = 5\"\n" +
			"   imzero2 demo --launch \"has(topics, 'observability') AND kind = 'app'\"\n" +
			"\n" +
			"See doc/howto/launch-apps-non-interactively.md for the full recipe.",
		Flags: slices.Concat(cfg.ToCliFlags(config.IdentityNameTransf, config.IdentityNameTransf),
			[]cli.Flag{
				&cli.StringFlag{
					Name:  "launch",
					Usage: "bare identifier `play` (shorthand for `subject_alias = 'play'`) or a SQL WHERE clause over the registered-applications table; the runtime wraps it as `SELECT id FROM table WHERE <expr>` and evaluates via clickhouse-local (run --list to see the column set)",
					Value: "",
				},
				&cli.StringSliceFlag{
					Name:  "launch-config",
					Usage: "seed one window with a launch config: `<alias>=<path>` where the file holds the config encoded for the app's LaunchKind (repeatable; see --list for aliases)",
				},
				&cli.BoolFlag{
					Name:  "list",
					Usage: "print the registered applications as a table and exit (no client launch)",
				},
				&cli.StringFlag{
					Name:  "list-output",
					Usage: "with --list: also write the raw Arrow IPC stream to this file (for downstream clickhouse-local queries)",
					Value: "",
				},
				&cli.StringFlag{
					Name:  "list-format",
					Usage: "with --list: clickhouse-local --output-format name (PrettyCompact, Pretty, Vertical, Markdown, JSONEachRow, TSV, ...)",
					Value: "PrettyCompact",
				},
			},
		),
		Action: func(ctx gocontext.Context, cmd *cli.Command) error {
			// Before the list is read: a document of a registered book is
			// an application of this host (ADR-0415 §SD3).
			mintBooks()
			if cmd.Bool("list") {
				return renderManifestList(
					runtimeapp.AllManifests(),
					cmd.String("list-output"),
					cmd.String("list-format"),
					os.Stdout,
				)
			}
			nMessages := cfg.FromContext(ctx, config.IdentityNameTransf, cmd)
			if nMessages > 0 {
				return eb.Build().Int("nMessages", nMessages).Errorf("unable to create config")
			}
			return Run(ctx, cfg, RunOptions{
				Launch:        cmd.String("launch"),
				LaunchConfigs: cmd.StringSlice("launch-config"),
			})
		},
	}
}

// mintBooks mints the documents of every registered book, of every family
// this binary links (ADR-0415 §SD3), and says what it came to. Minting
// happens once per process; a later call logs nothing.
func mintBooks() {
	mintLog.Do(func() {
		report := appbook.MintDefault(log.Logger)
		for _, mintErr := range report.Errs {
			log.Warn().Err(mintErr).Msg("appbook: mint")
		}
		for _, kind := range runtimeapp.AllKinds {
			if n := report.Minted[kind]; n > 0 {
				log.Info().Stringer("kind", kind).Int("documents", n).Msg("appbook: manifests minted")
			}
		}
	})
}

var mintLog sync.Once

// RunOptions are the carousel's own inputs beside the application config:
// the --launch expression and the --launch-config specs.
type RunOptions struct {
	// Launch is a bare alias or a SQL WHERE clause over the registered
	// applications (see NewCommand's description); empty seeds no window.
	Launch string
	// LaunchConfigs are `<alias>=<path>` seeds; see parseLaunchConfigs.
	LaunchConfigs []string
}

// Run is the carousel harness behind `imzero2 demo`, callable from another
// command: an adopter that mounts this package's apps in its own binary
// seeds whatever its app reads (env variables, a config file) and runs the
// same host — every service on, the carousel's registrations — without
// re-hosting the *cli.Command. cfg is the parsed application config.
func Run(ctx gocontext.Context, cfg *application.Config, opts RunOptions) (err error) {
	// Minted before launch resolution, so a document's alias resolves like
	// any registered app's. The command's action has minted already; a
	// caller that reaches Run another way has not.
	mintBooks()
	launchApps, resolveErr := resolveLaunchSql(opts.Launch)
	if resolveErr != nil {
		err = eb.Build().Str("launch", opts.Launch).Errorf("--launch: %w", resolveErr)
		return
	}
	seeds, seedErr := parseLaunchConfigs(opts.LaunchConfigs)
	if seedErr != nil {
		err = eh.Errorf("--launch-config: %w", seedErr)
		return
	}
	// The runtime bootstrap is hostboot's (ADR-0211); the carousel is its
	// every-service caller and adds what is carousel-specific: the
	// capability inspector's audit counters and backend labels, the play
	// host's passes and vocabularies, the applet store.
	rt, bootErr := hostboot.Boot(ctx, hostboot.Options{
		Log:              log.Logger,
		Services:         hostboot.AllServices(),
		LaunchApps:       launchApps,
		SeedWindows:      seeds,
		ExtraAuditSinks:  []audit.AuditSinkI{capinspector.Tally},
		VideoOutput:      true,
		HelpHost:         true,
		BeforeFirstFrame: widgets.BeforeFirstFrameInitHandler,
		AfterHost:        registerHostExtras,
		ShutdownGrace:    signalShutdownGrace,
	})
	if bootErr != nil {
		err = eh.Errorf("carousel: boot: %w", bootErr)
		return
	}
	labelBackends(rt)
	err = rt.Run(cfg)
	return
}

// registerHostExtras is the carousel's hostboot.Options.AfterHost hook: the
// applet store on the bus, the play host's passes, components and SQL
// vocabulary, and the Go-dependency introspection tables.
func registerHostExtras(rt *hostboot.Runtime) (err error) {
	appletStore, storeErr := appletstore.Start(rt.Context(), runtimeapp.DefaultRegistry, rt.Bus, sqlapplet.NewStoreMinter(), appbook.Default, log.Logger)
	if storeErr != nil {
		log.Warn().Err(storeErr).Msg("appletstore: applet store unavailable")
	} else {
		rt.OnClose(func(gocontext.Context) { appletStore.Stop() })
		// The catalog reads a stored applet back from here, for play's Open….
		if regErr := appbook.Default.RegisterStored(runtimeapp.KindApplet, appletStore); regErr != nil {
			log.Warn().Err(regErr).Msg("appbook: applet store not registered; play does not list stored applets")
		}
	}
	play.RegisterHostSql(log.Logger)
	if godepErr := providersgodep.Register(rt.Introspect, providersgodep.Config{Log: log.Logger}); godepErr != nil {
		log.Warn().Err(godepErr).Msg("introspect: godep table registration failed")
	}
	return
}

// labelBackends tells the capability inspector which backend the runtime
// resolved for each cap, so its schematic highlights the effective impl.
func labelBackends(rt *hostboot.Runtime) {
	capinspector.SetActiveBackend(capinspector.CapRun, "runinfo")
	if rt.IsChStore {
		capinspector.SetActiveBackend(capinspector.CapFacts, "chstore")
	} else {
		capinspector.SetActiveBackend(capinspector.CapFacts, "inmem")
	}
	capinspector.SetActiveBackend(capinspector.CapBus, "inprocbus")
	if rt.Fs != nil {
		capinspector.SetActiveBackend(capinspector.CapFs, "fsbroker")
	}
	if rt.Persist != nil {
		capinspector.SetActiveBackend(capinspector.CapPersist, rt.PersistBackend)
	}
	if rt.Tasks != nil {
		capinspector.SetActiveBackend(capinspector.CapTask, "supervisor")
	} else {
		capinspector.SetActiveBackend(capinspector.CapTask, "task")
	}
	// The services below each have one backend; a cap whose service did not
	// start stays unlabelled, which the inspector draws as degraded.
	if rt.Watchbill != nil {
		capinspector.SetActiveBackend(capinspector.CapWatchbill, "worker")
	}
	if rt.AppState != nil {
		capinspector.SetActiveBackend(capinspector.CapAppState, "service")
	}
	if rt.KeelsonQuery {
		capinspector.SetActiveBackend(capinspector.CapKeelsonQuery, "keelsonquery")
	}
	if rt.Adhoc != nil {
		capinspector.SetActiveBackend(capinspector.CapAdhoc, "adhocdata")
	}
	if rt.LLM != nil {
		capinspector.SetActiveBackend(capinspector.CapLLM, "llm")
	}
	if rt.HTTP != nil {
		capinspector.SetActiveBackend(capinspector.CapHTTP, "httpegress")
	}
	if rt.Streams != nil {
		capinspector.SetActiveBackend(capinspector.CapStream, "streamegress")
	}
	if rt.Agent != nil {
		capinspector.SetActiveBackend(capinspector.CapAgent, "agent")
	}
}

// parseLaunchConfigs turns each `<alias>=<path>` of --launch-config into a
// seeded window: the alias resolves through the registry, the kind is the
// manifest's LaunchKind, and the file holds the encoded config the kind's
// probe validates at open.
func parseLaunchConfigs(specs []string) (seeds []hostboot.SeedWindow, err error) {
	for _, spec := range specs {
		alias, path, ok := strings.Cut(spec, "=")
		alias = strings.TrimSpace(alias)
		if !ok || alias == "" || strings.TrimSpace(path) == "" {
			err = eb.Build().Str("spec", spec).Errorf("expected <alias>=<path>")
			return
		}
		var m runtimeapp.Manifest
		found := false
		for _, cand := range runtimeapp.AllManifests() {
			if cand.SubjectAlias() == alias {
				m, found = cand, true
				break
			}
		}
		if !found {
			err = eb.Build().Str("alias", alias).Errorf("no registered app has this alias (see --list)")
			return
		}
		if m.LaunchKind == "" {
			err = eb.Build().Str("alias", alias).Errorf("app accepts no launch config")
			return
		}
		raw, readErr := os.ReadFile(strings.TrimSpace(path))
		if readErr != nil {
			err = eb.Build().Str("alias", alias).Str("path", path).Errorf("read launch config: %w", readErr)
			return
		}
		seeds = append(seeds, hostboot.SeedWindow{AppId: m.Id, Kind: m.LaunchKind, Config: raw})
	}
	return
}
