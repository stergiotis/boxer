package sqlapplet

import (
	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// appletMaxHistory bounds each lane's result-history ring. Applets hide the
// History tab, so the ring only serves last-good-while-loading; keep it
// small next to the launcher's 100.
const appletMaxHistory = 25

// chromeTabIDs are the exploration-chrome tabs an applet removes pre-mount
// (ADR-0132 §SD3). The result panels and the status bar stay; the dock
// handles an emptied editor zone (ADR-0097 slice 6a). Docs is chrome too:
// its follow-caret half reads the editor the applet just removed. So is
// Flow: it inspects how the buffer executes, not what it returned. And so is
// Vocabulary (ADR-0174): it
// lists what a buffer could call, which an applet — a published query with no
// editor — has no buffer for. Glosses (ADR-0186) is chrome for the same
// reason: it explains how a buffer's rules resolved, an authoring view; the
// glosses themselves still render in an applet's Table and Detail. Model
// (ADR-0254 §SD6) is chrome by the Snippets criterion: its prompts read the
// buffer and its Insert and Replace write into the editor. Data sets
// (ADR-0406) is chrome by the same criterion: its Keep reads the editor's
// statement, and an applet is not wired to the session data service.
// A snippet library a host contributed (ADR-0097's RegisterSnippetLibrary)
// is chrome by the same criterion as Snippets and goes with it, but it cannot
// be listed here: its slug is the contributor's, chosen in another repository
// and unknown at this line. attenuateTabs removes it by its Contributed mark.
var chromeTabIDs = []string{"editor", "history", "datasets", "preview", "snippets", "map", "graph", "diagnostics", "passes", "docs", "flow", "vocabulary", "glosses", "completion", "model", "views"}

// orderedResultTabIDs is resultTabIDs in play's registration order, for
// deterministic removal when an explicit `tabs:` list prunes the set.
//
// Every tab play registers must appear here or in chromeTabIDs — a tab in
// neither survives attenuation unconditionally, so an explicit `tabs:` list
// cannot prune it and it rides along on every applet. TestTabPolicyCoversEveryRegisteredTab
// pins that, because the failure is silent: a new panel in play just quietly
// appears in every applet window.
var orderedResultTabIDs = []string{"table", "projection", "timeline", "vectorfield", "world", "kanban", "bowtie", "riskmatrix", "tolerance", "chat", "cards", "network", "graphview", "sankey", "dist", "icicle", "series", "treemap", "chart", "files", "schema", "detail"}

// autoOffResultTabIDs are result panels `tabs: auto` does NOT show. They are
// still listable — an applet that names one in `tabs:` gets it — so this is a
// default, not an attenuation.
//
// SD4's auto rule is "the panels whose channel negotiation accepts the executed
// shapes", and the accept/reject contract answers that at render time. It
// answers it per-frame, though, not per-applet: a panel that no applet's shape
// will ever satisfy still occupies a tab and still draws its reject. Sankey is
// that case today — it binds two convention-named CTEs (`flows`, `nodes`)
// carrying a conserved quantity, which no applet in the corpus has — so under
// auto it would be a permanently rejecting tab on every applet window.
// Distribution joins it for the same reason: its columns (`series`, `n`, `ps`,
// `qs`, `hist_*`) come out of the `distsql` macro vocabulary, so a query either
// asked for a distribution or carries none of them.
//
// Chart joins them, though the reason inverted under ADR-0172 §SD2 and is now
// the stronger one. It used to be that its lanes reading needed a column
// literally NAMED `x`, which no corpus query produces by accident. That reading
// now numbers the rows when there is no `x`, so it claims ANY result carrying a
// number — which is most of them, and would put a chart tab on applet windows
// that never asked for one. An applet that wants a chart names the tab in
// `tabs:`.
//
// Files is not here either (ADR-0200). Its contract is one column named
// `path`, which is a narrow enough claim to be a statement of intent rather
// than an accident — and an applet whose rows carry paths is exactly the case
// the panel was added for, so it earns the same per-frame accept/reject.
//
// Icicle is deliberately NOT here. Its node contract is `id` + `parent` +
// `value` — an ordinary hierarchy shape a recursive CTE can land on without
// meaning to, like kanban's `lane` + `title` — so it earns the same per-frame
// accept/reject the other shape panels take. Its folded contract is what a
// pprof capture already is; `bookpprof/profile-flame.md` names it explicitly.
// Series is not here either, and for the stronger version of that reason: its
// claim is TYPED (a temporal column plus any number, ADR-0163 §SD1), which many
// applet results satisfy without being written for it.
// Vector field is Sankey's case again (ADR-0250 §SD5): it binds the
// convention-named `vector_field` CTE, which no applet in the corpus carries,
// so under auto it would reject on every applet window.
// Graphview is here for a reason none of the others share: its contract is
// not its own. It reads the Network tab's two CTEs unchanged (ADR-0227 §SD1),
// so every shape that would turn it on under auto already turns Network on,
// and leaving it auto-on would put a second graph tab on those windows by
// default. Which of the two readings an applet wants — ranked or live — is a
// property of the question, so the applet names it. `bookleeway/lw-affinity.md`
// is the one that does.
// Bow-tie, Risk matrix and Impact tolerance are Sankey's case once more: their
// contracts are risk-register columns (`top_event`, `p_lo`, `tolerance_hours`)
// that no applet in the corpus carries, so under auto each would reject on
// every window. An applet over a register names them in `tabs:`.
//
// This is a default, not a verdict on the panel: an owner who decides both
// readings should appear together removes the entry, and only `tabs: auto`
// applets change.
var autoOffResultTabIDs = []string{"sankey", "dist", "chart", "graphview", "vectorfield", "bowtie", "riskmatrix", "tolerance"}

// appletApp is the minted AppI: a fresh attenuated PlayApp per open window
// (factory dispatch), built in Mount so env-configured connection details
// bind late — the PlayLauncher precedent.
type appletApp struct {
	def *AppletDef
	m   app.Manifest

	inner *play.PlayApp
	// sqlDef caches the immutable parameter and signal analysis of def.SQL,
	// built once in Mount for get_definition and filtered set_signal.
	sqlDef *appletSqlDef
	// binder keeps the declared dataset aliases bound to live datasets for
	// the life of the window and carries the notice the window shows while
	// one is missing (sqlapplet_datasets.go). nil for the dataset-less
	// applet, which is most of them.
	binder *adhocdata.Follower
	// problems is the window's problem board, handed to inner.
	problems *problems.Board
}

var _ app.AppI = (*appletApp)(nil)

func (inst *appletApp) Manifest() (m app.Manifest) {
	m = inst.m
	return
}

func (inst *appletApp) Mount(ctx app.MountContextI) (err error) {
	// The minted per-applet id rides the log_comment stamp, so captured
	// query runs attribute to the applet, not to a shared host (ADR-0132
	// §SD9 over ADR-0115). Declared `datasets:` aliases are kept bound to
	// live datasets for the life of the window by the follower (ADR-0240
	// §SD6): it subscribes to the service's events, then resolves each
	// alias at open to the newest live dataset; a miss stays pending, a
	// later withdrawal unbinds (ADR-0188 §SD3), and the window says what it
	// is waiting for in either case. An embedder still overrides all of
	// that by binding explicit handles instead (§SD7).
	binder, bindings := newDatasetFollower(app.ContextOf(ctx), ctx.Bus(), ctx.Log(), inst.def.Datasets)
	inner, err := NewEmbedded(app.ContextOf(ctx), inst.def, EmbedConfig{
		StampAppId:  string(inst.m.Id),
		RunId:       ctx.RunId(),
		InstanceKey: ctx.InstanceKey(),
		Bus:         ctx.Bus(),
		Log:         ctx.Log(),
		Bindings:    bindings,
		Rules:       bookRepository,
	})
	if err != nil {
		if binder != nil {
			binder.Close()
		}
		return
	}
	// The window's board (ADR-0413) is the embedded play's: its status row
	// draws it, and keelson('app_problems') lists it under this applet.
	inst.problems = problems.Attach(ctx)
	inner.SetProblems(inst.problems)
	// Where the document came from, beside the Definition toggle and at the
	// head of the drawer (ADR-0415 §SD6).
	inner.SetDefinitionProvenance(appbook.Provenance(inst.m.Id))
	inst.inner = inner
	inst.sqlDef = buildAppletSqlDef(inst.def.SQL)
	inst.binder = binder
	return
}

func (inst *appletApp) Frame(ctx app.FrameContextI) (err error) {
	if inst.inner == nil {
		err = eb.Build().Str("slug", inst.def.Slug).Errorf("sqlapplet: Frame called before Mount")
		return
	}
	if inst.binder != nil {
		bound, pendingChanged := inst.binder.Sync(inst.inner)
		if pendingChanged {
			// SetDatasetNotice reparses, and this runs every frame — so
			// only on a change.
			inst.inner.SetDatasetNotice(renderDatasetNotice(inst.binder.Pending(), inst.def.DatasetsHint))
		}
		if bound {
			// AutoRun already fired against the unbound buffer at open, so
			// the newly bound alias needs its own run to become visible.
			inst.inner.RequestRun()
		}
	}
	// Frame, not the bare render pass: the engine reads the window-focus gate
	// and the column-width store off this context, and an applet window is
	// entitled to both. Its own manifest id keys the widths, so one applet's
	// columns never reach another's. FrameServed, since the window serves
	// the inner play's operations (sqlapplet_app_ops.go): it judges the
	// agent mark before the frame and settles it after.
	err = inst.inner.FrameServed(ctx)
	return
}

func (inst *appletApp) Unmount(ctx app.MountContextI) (err error) {
	if inst.inner != nil {
		inst.inner.Close()
	}
	inst.inner = nil
	inst.sqlDef = nil
	if inst.binder != nil {
		inst.binder.Close()
		inst.binder = nil
	}
	return
}

// attenuateTabs applies the ADR-0132 §SD3/§SD4 tab surface between
// construction and mount: chrome removed wholesale, by slug for play's own
// and by the [play.TabSpec.Contributed] mark for the snippet libraries a host
// registered, whose slugs belong to the contributor; under `tabs: auto` the
// default-off panels removed; with an explicit `tabs:` list, unlisted result
// panels removed and node bindings applied. A failed removal (a renamed
// built-in) degrades to a warning — an applet with a stray tab beats one that
// fails to mount — while a failed binding is an error: the author asked for a
// view the instance cannot provide.
func attenuateTabs(inner *play.PlayApp, def *AppletDef, logger zerolog.Logger) (err error) {
	for _, id := range chromeTabIDs {
		if rerr := inner.Tabs().Remove(id); rerr != nil {
			logger.Warn().Err(rerr).Str("tab", id).Msg("sqlapplet: chrome tab removal failed")
		}
	}
	for _, spec := range inner.Tabs().Specs() {
		if !spec.Contributed {
			continue
		}
		if rerr := inner.Tabs().Remove(spec.ID); rerr != nil {
			logger.Warn().Err(rerr).Str("tab", spec.ID).Msg("sqlapplet: contributed tab removal failed")
		}
	}
	if len(def.Tabs) == 0 {
		// `tabs: auto` — the default-off panels are the only ones removed;
		// everything else negotiates per frame (SD4).
		for _, id := range autoOffResultTabIDs {
			if rerr := inner.Tabs().Remove(id); rerr != nil {
				logger.Warn().Err(rerr).Str("tab", id).Msg("sqlapplet: default-off tab removal failed")
			}
		}
	}
	if len(def.Tabs) > 0 {
		keep := make(map[string]struct{}, len(def.Tabs))
		for _, sel := range def.Tabs {
			keep[sel.ID] = struct{}{}
		}
		for _, id := range orderedResultTabIDs {
			if _, keepIt := keep[id]; keepIt {
				continue
			}
			if rerr := inner.Tabs().Remove(id); rerr != nil {
				logger.Warn().Err(rerr).Str("tab", id).Msg("sqlapplet: result tab removal failed")
			}
		}
		for _, sel := range def.Tabs {
			// Placement before binding, and both before the landing tab: a
			// zone a document names is part of what it declares, so a failure
			// to apply it is an error like a failed binding rather than a
			// warning like a stray tab. The author asked for a layout the
			// instance cannot give.
			if sel.Zone != "" {
				zone, known := tabZones[sel.Zone]
				if !known {
					err = eb.Build().Str("slug", def.Slug).Str("id", sel.ID).Str("zone", sel.Zone).Errorf("sqlapplet: tab names unknown zone")
					return
				}
				if zErr := inner.Tabs().SetZone(sel.ID, zone); zErr != nil {
					err = eb.Build().Str("slug", def.Slug).Errorf("sqlapplet: %w", zErr)
					return
				}
			}
			if sel.Node == "" {
				continue
			}
			if err = inner.BindTab(sel.ID, sel.Node); err != nil {
				err = eb.Build().Str("slug", def.Slug).Errorf("sqlapplet: %w", err)
				return
			}
		}
		// The first tab a document lists is the one the document is ABOUT, so
		// that is the one that opens (ADR-0132 Update 2026-08-05). Without
		// this a fresh dock leaf activates its own first tab, which is play's
		// REGISTRATION order and starts at `table` — so a document whose whole
		// point is a treemap or a flamegraph opened on a grid of the very
		// columns that feed the picture.
		//
		// Only for an explicit list. Under `tabs: auto` there is no declared
		// order to honour, and picking one would be inventing an opinion the
		// document did not express.
		//
		// A failure is logged, not returned: every id here is a result-panel
		// slug the parser already validated and attenuation just kept, so this
		// cannot fail for a corpus document — and if it somehow does, opening
		// on the wrong tab is not worth refusing to mount over.
		if aerr := inner.ActivateTab(def.Tabs[0].ID); aerr != nil {
			logger.Warn().Err(aerr).Str("tab", def.Tabs[0].ID).
				Str("applet", def.Slug).Msg("sqlapplet: landing tab activation failed")
		}
	}
	return
}
