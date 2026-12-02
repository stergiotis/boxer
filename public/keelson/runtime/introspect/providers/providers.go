// Package providers implements the GUI-free introspection table
// providers — env, apps, build, sbom (ADR-0094 §SD8), sql_passes
// (ADR-0108 §SD5), extbin (ADR-0118), adr/subtask/coderef/adrcontent
// (ADR-0122 §SD4), helpsections/adrsections (ADR-0164 §SD5),
// capability/capsection/caprelation (ADR-0168 §SD8), panel_shapes
// (ADR-0170 §SD5) — and registers them into an introspect.Registry.
// The two GUI-coupled providers (demos, windows) live with the runtime
// wiring, where the egui2 host and its window-host instance exist, so
// this package stays importable from headless contexts.
package providers

import (
	"context"
	"sort"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/observability/runinfo"
)

// RegisterStatic registers the GUI-free providers (env, apps, build,
// sbom, sql_passes, extbin, listeners, adr/subtask/coderef/adrcontent,
// capability/capsection/caprelation, components, panel_shapes, link_codecs)
// into r (ADR-0094 §SD8, ADR-0108 §SD5, ADR-0118, ADR-0082, ADR-0122 §SD4,
// ADR-0126 §SD5, ADR-0168 §SD8, ADR-0170 §SD5, ADR-0409).
//
// The ADR and capability tables register unconditionally, like the rest:
// off-repo they are empty rather than absent, so the set of table names does
// not depend on where the process was started (see adr.go and capmap.go).
// Registering adrcontent costs
// nothing until it is named in a query — it reads the corpus on Snapshot, not
// here. The plane-fed topology tables (procs, sockets) are the exception —
// they need a consumer, so they register via RegisterTopology.
func RegisterStatic(r *introspect.Registry) (err error) {
	installAnchorResolver()
	for _, p := range []introspect.Provider{
		envProvider{}, appsProvider{}, buildProvider{}, sbomProvider{}, sqlPassesProvider{}, extbinProvider{}, listenersProvider{},
		adrProvider{}, subtaskProvider{}, coderefProvider{}, adrcontentProvider{}, componentsProvider{},
		competenceProvider{}, competencesectionProvider{}, competencerelationProvider{},
		competenceclaimProvider{}, competenceevidenceProvider{},
		helpsectionsProvider{}, adrsectionsProvider{}, panelShapesProvider{},
		membershipsProvider{}, lwComponentsProvider{}, operationsProvider{}, linkCodecsProvider{},
	} {
		if err = r.Register(p); err != nil {
			return
		}
	}
	// The ADR-0173 self-inspection tables take a source so tests can supply a
	// fixture; nil means "the binary I am running in", which is what a host
	// wants.
	return RegisterCodevol(r, nil)
}

// RegisterDefaults registers the GUI-free providers into the
// process-wide introspect.Default registry.
func RegisterDefaults() error { return RegisterStatic(introspect.Default) }

// --- env (ADR-0009 registry) -------------------------------------------------

// envProvider exposes the env-var registry as keelson.env. Specs are
// stable but live values are read per query, so the table is Live.
// Sensitive values are redacted via env.FormatValue before leaving the
// process.
type envProvider struct{}

func (envProvider) Name() string                         { return "env" }
func (envProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (envProvider) Schema() *arrow.Schema                { return envTable(nil).Schema() }

func (envProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	specs := env.All()
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return envTable(specs).Build(proj, len(specs)), nil
}

func envTable(specs []env.Spec) *introspect.Table {
	value := func(i int) (string, bool) {
		s := specs[i]
		if v, ok := env.LookupVar(s.Name); ok {
			if raw, set := v.Lookup(); set {
				return raw, true
			}
		}
		return s.Default, false
	}
	return introspect.NewTable().
		String("name", func(i int) string { return specs[i].Name }).
		String("type", func(i int) string { return string(specs[i].Type) }).
		String("category", func(i int) string { return string(specs[i].Category) }).
		String("value", func(i int) string { v, _ := value(i); return env.FormatValue(specs[i], v) }).
		Bool("is_set", func(i int) bool { _, set := value(i); return set }).
		String("default", func(i int) string { return env.FormatValue(specs[i], specs[i].Default) }).
		Bool("sensitive", func(i int) bool { return specs[i].Sensitive }).
		String("description", func(i int) string { return specs[i].Description }).
		String("cli_flag", func(i int) string { return specs[i].CliFlagName }).
		String("origin_module", func(i int) string { return specs[i].Origin.Module }).
		String("origin_package", func(i int) string { return specs[i].Origin.Package }).
		StringList("allowed", func(i int) []string { return specs[i].Allowed })
}

// --- apps (runtime app registry) ---------------------------------------------

// appsProvider exposes the registered app manifests as keelson.apps. A nil
// reg is app.DefaultRegistry.
type appsProvider struct {
	reg *app.Registry
}

// NewAppsProvider is keelson.apps over reg, for a caller that queries a
// registry other than the default one (the launch limit, ADR-0272).
func NewAppsProvider(reg *app.Registry) introspect.Provider { return appsProvider{reg: reg} }

func (appsProvider) Name() string { return "apps" }

// Freshness is Live: the table is static but for `launchable`, which a launch
// limit set after the first snapshot changes.
func (appsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (appsProvider) Schema() *arrow.Schema                { return appsTable(nil, nil).Schema() }

func (inst appsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	reg := inst.reg
	if reg == nil {
		reg = app.DefaultRegistry
	}
	rs := reg.Registrations() // sorted by Id
	return appsTable(reg, rs).Build(proj, len(rs)), nil
}

// topicStrings renders a manifest's topics for the Arrow list column. The
// table speaks strings so a SQL predicate can name a topic without knowing
// the Go type (ADR-0158 §SD8).
func topicStrings(ts []app.TopicT) (out []string) {
	out = make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.String())
	}
	return
}

// appsTable renders registrations rather than bare manifests: how an app
// was registered decides whether two windows of it are independent, and
// the manifest cannot say.
func appsTable(reg *app.Registry, rs []app.Registration) *introspect.Table {
	m := func(i int) app.Manifest { return rs[i].Manifest }
	caps := func(i int) (out []string) {
		out = make([]string, 0, len(m(i).Caps))
		for _, c := range m(i).Caps {
			out = append(out, c.Pattern+" ["+c.Direction.String()+"]")
		}
		return
	}
	registration := func(i int) string {
		if rs[i].Singleton {
			return "singleton"
		}
		return "factory"
	}
	return introspect.NewTable().
		String("id", func(i int) string { return string(m(i).Id) }).
		String("version", func(i int) string { return m(i).Version }).
		String("display", func(i int) string { return m(i).Display }).
		String("title", func(i int) string { return m(i).WindowTitle() }).
		// The launcher's row subtitle (ADR-0214 §SD4): what the app does.
		// Required for windowed apps, so an empty value here is a headless
		// app rather than an unfilled field.
		String("summary", func(i int) string { return m(i).Summary }).
		String("icon", func(i int) string { return m(i).Icon }).
		StringList("topics", func(i int) []string { return topicStrings(m(i).Topics) }).
		StringList("keywords", func(i int) []string { return m(i).Keywords }).
		// Provenance, deliberately a column rather than a section (ADR-0158
		// §SD5): "show me every applet" is a filter, not a place apps live.
		String("kind", func(i int) string { return m(i).Kind.String() }).
		// What the app promises (ADR-0375). The name is for equality
		// (`maturity = 'incubating'`); the rank orders the grades, which
		// their names do not, so "this grade or better" is
		// `maturity_rank >= 2`. An ungraded app is 'unstated', rank 0.
		String("maturity", func(i int) string { return m(i).Maturity.String() }).
		Int32("maturity_rank", func(i int) int32 { return m(i).Maturity.Rank() }).
		String("surface", func(i int) string { return m(i).Surface.String() }).
		Int32("preferred_width", func(i int) int32 { return int32(m(i).SurfaceHints.PreferredWidth) }).
		Int32("preferred_height", func(i int) int32 { return int32(m(i).SurfaceHints.PreferredHeight) }).
		Bool("has_help", func(i int) bool { return m(i).Help != nil }).
		StringList("caps", caps).
		StringList("persisted_keys", func(i int) []string { return m(i).PersistedKeys }).
		// The two argument/state declarations (ADR-0135 §SD3, ADR-0148
		// §SD7). launch_kind answers what a caller must send to open this
		// app with arguments — empty means it accepts none, and an
		// argument-carrying open is refused at the host boundary.
		// workingset says whether the host pulls a record out of a closing
		// window and hands it back at the next plain open; it implies a
		// non-empty launch_kind, since the record is an instance of that
		// kind (manifest validation enforces the pair).
		String("launch_kind", func(i int) string { return m(i).LaunchKind }).
		Bool("workingset", func(i int) bool { return m(i).Workingset }).
		// The headless apps a window of this app needs running, which the
		// window host claims while the window is open (ADR-0414
		// §SD3). keelson('services').claims shows the claims taken.
		StringList("needs_services", func(i int) []string {
			needs := m(i).NeedsServices
			out := make([]string, len(needs))
			for j, n := range needs {
				out[j] = string(n)
			}
			return out
		}).
		// How the app was registered: "factory" mints a fresh instance per
		// Open, "singleton" hands the same one to every window. It bounds
		// both of the columns above — a config, and therefore a restored
		// workingset, is delivered at the Mount that runs once per
		// instance, so a singleton app with a window open can consume
		// neither. `workingset AND registration = 'singleton'` is a
		// misdeclaration the host can otherwise only report at first close.
		String("registration", registration).
		// The host's own chrome opens it (the launcher, help). A label, not
		// an exemption: the launch limit (ADR-0272) treats it like any app.
		Bool("shell", func(i int) bool { return m(i).Shell }).
		// Whether a window may be opened under the launch limit
		// (KEELSON_LAUNCHABLE_APPS_WHERE, ADR-0272); true when none is set.
		Bool("launchable", func(i int) bool { return reg.Launchable(m(i).Id) }).
		// Whether the app may ask the person for an agent task grant: named
		// by BOXER_AGENT_COORDINATORS or selected by its predicate at boot
		// (ADR-0364). false until the host has resolved them.
		Bool("coordinator", func(i int) bool { return reg.Coordinator(m(i).Id) }).
		// Where the app came from (ADR-0339): the package whose code
		// registered it and the module that package was built from, read
		// off the binary's build information rather than declared. A
		// module_version of "(devel)" is a module built from a local
		// directory, such as a workspace member; keelson.build carries the
		// revision that is the nearest stand-in.
		String("package", func(i int) string { return rs[i].Origin.Package }).
		String("module", func(i int) string { return rs[i].Origin.Module }).
		String("module_version", func(i int) string { return rs[i].Origin.ModuleVersion }).
		String("module_sum", func(i int) string { return rs[i].Origin.ModuleSum }).
		String("module_replace", func(i int) string { return rs[i].Origin.Replace }).
		Bool("module_main", func(i int) bool { return rs[i].Origin.Main }).
		// The columns whose values a deployment's override replaced at boot
		// (KEELSON_APPS_OVERRIDE_SQL or the host's wiring, ADR-0376); empty
		// when the row is as the app declared it.
		StringList("overridden", func(i int) []string { return rs[i].Overridden })
}

// --- build (runinfo + vcs) ---------------------------------------------------

// buildProvider exposes the process run identity + build metadata as
// keelson.build (one row). When runinfo.Init has not run the table is
// empty rather than erroring.
type buildProvider struct{}

func (buildProvider) Name() string                         { return "build" }
func (buildProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessStatic }
func (buildProvider) Schema() *arrow.Schema                { return buildTable(nil).Schema() }

func (buildProvider) Snapshot(ctx context.Context, proj introspect.Projection) (arrow.RecordBatch, error) {
	var rows []*runinfo.Inst
	if inst, err := runinfo.Get(); err == nil {
		rows = []*runinfo.Inst{inst}
	}
	return buildTable(rows).Build(proj, len(rows)), nil
}

func buildTable(rows []*runinfo.Inst) *introspect.Table {
	return introspect.NewTable().
		String("run_id", func(i int) string { return rows[i].RunId }).
		String("hostname", func(i int) string { return rows[i].Hostname }).
		Int32("pid", func(i int) int32 { return int32(rows[i].Pid) }).
		String("started_at", func(i int) string { return rows[i].StartedAt.Format(time.RFC3339) }).
		String("go_version", func(i int) string { return rows[i].GoVersion }).
		String("vcs_revision", func(i int) string { return rows[i].VcsRevision }).
		Bool("vcs_modified", func(i int) bool { return rows[i].VcsModified }).
		String("vcs_build_info", func(i int) string { return rows[i].VcsBuildInfo }).
		String("module_path", func(i int) string { return rows[i].ModulePath })
}
