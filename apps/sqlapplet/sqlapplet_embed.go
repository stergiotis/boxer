package sqlapplet

import (
	"context"
	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// EmbedConfig carries the host-supplied collaborators NewEmbedded needs.
// It is the ADR-0132 §SD8 graduation surface: an embedder app hosts an
// applet document while every §SD1 invariant (committed, gated, classified
// buffer) survives (ADR-0134 §SD7).
type EmbedConfig struct {
	// StampAppId is the identity the log_comment stamp attributes runs to.
	// A standalone applet passes its minted manifest id; an embedder passes
	// a composed stamp — its own app id carrying the applet slug — so
	// per-applet attribution survives embedding (ADR-0134 §SD7).
	StampAppId string
	// RunId is the runtime run identity for the stamp.
	RunId string
	// InstanceKey is the window the stamp attributes runs to (ADR-0191
	// §SD4). Zero for an embedder that mints no window keys, which stamps
	// run and app as before.
	InstanceKey uint64
	// Bus is the capability bus for SetCapabilities. An applet's declared
	// capabilities ride the embedder's manifest (§SD8), so this is the
	// embedder's bus.
	Bus app.BusI
	// Log is the instance logger.
	Log zerolog.Logger
	// EndpointURL overrides the resolved endpoint. Empty resolves from
	// def.Endpoint (introspection → LocalQueryEndpoint; default → env).
	EndpointURL string
	// Bindings maps each declared dataset alias to the ephemeral handle the
	// embedder published, applied pre-mount so the buffer's keelson('<alias>')
	// rewrites to the handle client-side (ADR-0134 §SD4).
	Bindings map[string]string
	// Rules is the gloss rule repository the instance is built over
	// (ADR-0186): the embedder's standing rules and catalog. Nil takes
	// play.DefaultRepository, so an applet host that registers no rule sets
	// of its own shares the deployment's.
	Rules *gloss.Repository
}

// NewEmbedded constructs an attenuated PlayApp for def, ready to render:
// it resolves the endpoint, stamps identity, applies the AutoRun/Live
// gates and the minimal toolbar, attenuates tabs, binds any ad-hoc
// datasets, and grants capabilities. It is the shared core that both the
// standalone applet (appletApp.Mount) and an embedder call, so every
// applet-definition invariant holds under embedding (ADR-0132 §SD8,
// ADR-0134 §SD7). Instance-id salting is per-PlayApp automatically
// (NewPlayApp), so embedded instances do not collide.
func NewEmbedded(ctx context.Context, def *AppletDef, cfg EmbedConfig) (inner *play.PlayApp, err error) {
	// A def minted from a committed book is classified here, on its first
	// open, rather than at startup (see AppletDef.Class). Everything below
	// reads the class, so this comes first.
	if err = def.ensureClassified(); err != nil {
		return nil, err
	}
	clientCfg, err := resolveClientConfig(def, cfg.EndpointURL)
	if err != nil {
		return nil, err
	}
	client := play.NewClient(clientCfg, nil)
	client.SetStampIdentity(cfg.RunId, cfg.StampAppId, cfg.InstanceKey)

	inner = play.NewLivePlayApp(client, def.SQL, appletMaxHistory, cfg.Rules)
	// An applet's buffer is fixed at mount with no editor typing to debounce:
	// prime parameter slots and signal types immediately so get_state,
	// set_param and set_signal see the document's inputs from the first frame.
	inner.PrimeBuffer()
	// AutoRun only for the read class (ADR-0132 §SD3/§SD5): a mutating or
	// egress-reaching applet always waits for an explicit Run. Ad-hoc data
	// flows into the engine and widens no egress, so a dataset applet stays
	// read-class (ADR-0134 §SD4).
	inner.AutoRun = def.Class == analysis.QuerySecurityRead
	// The class is also a CEILING on what a SQL-valued knob may turn
	// this query into (ADR-0187 §SD5). Without it an `{c:Expr}` knob
	// would let a reader of a frozen read-class applet splice in a `url(…)` and
	// reach outside the endpoint the document promised — the applet's whole
	// premise being that a committed, classified query is the entire surface.
	inner.SetSecurityCeiling(def.Class)
	if def.HasUnboundSlots {
		inner.SetLiveMain(true)
	}
	if def.BandsSQL != "" {
		inner.SetTimelineBandsSql(def.BandsSQL)
	}
	inner.SetToolbarMinimal(true)
	// The document this instance was minted from, for the "Definition"
	// drawer (ADR-0132 §SD3): the applet shows what it is defined by, which
	// is strictly more than the buffer the old Copy SQL button exported. A
	// hand-built def carries no Source, and the drawer stays absent.
	inner.SetDefinitionMarkdown(def.Source)
	// The `md preamble` fence, standing over the result panes: what the
	// author wants read before the numbers are.
	inner.SetPreambleMarkdown([]byte(def.Preamble))
	if err = attenuateTabs(inner, def, cfg.Log); err != nil {
		return nil, err
	}
	for alias, handle := range cfg.Bindings {
		if bErr := inner.BindDataset(alias, handle); bErr != nil {
			return nil, eb.Build().Str("slug", def.Slug).Str("alias", alias).Errorf("sqlapplet: bind dataset: %w", bErr)
		}
	}
	// nil storage: an applet's buffer is its committed definition — nothing
	// to persist or restore (play's persist paths no-op on nil).
	inner.SetCapabilities(ctx, cfg.Bus, nil, cfg.Log)
	return inner, nil
}

// resolveClientConfig picks the endpoint: an explicit override, else the
// introspection loopback /query, else the env-configured ClickHouse.
func resolveClientConfig(def *AppletDef, endpointURL string) (cfg play.ClientConfig, err error) {
	if endpointURL != "" {
		cfg.URL = endpointURL
		return
	}
	switch def.Endpoint {
	case EndpointIntrospection:
		cfg.URL = introspect.LocalQueryEndpoint()
		if cfg.URL == "" {
			err = eb.Build().Str("slug", def.Slug).Errorf("sqlapplet: introspection endpoint unavailable (KEELSON_INTROSPECT_ENABLE, chlocal)")
			return
		}
	default:
		cfg = play.ClientConfig{
			URL:      clickhouseenv.URL.Get(),
			User:     clickhouseenv.User.Get(),
			Password: clickhouseenv.Password.Get(),
		}
	}
	return
}
