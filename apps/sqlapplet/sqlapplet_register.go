package sqlapplet

import (
	"embed"
	"io/fs"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

// bookFS embeds the host's own starter book (apps/sqlapplet/book/*.md) —
// the dogfood corpus over the keelson introspection tables.
//
//go:embed book
var bookFS embed.FS

// booktopoFS embeds the topology suite (apps/sqlapplet/booktopo/*.md) —
// the ADR-0126 appliance-topology tables as a curated applet corpus, one
// applet per canonical query shape from doc/howto/topology-queries.md.
//
//go:embed booktopo
var booktopoFS embed.FS

// bookgodepFS embeds the Go dependency suite (apps/sqlapplet/bookgodep/*.md)
// — the keelson('go_*') tables as the four lenses ADR-0064's godepview app
// draws: the closure, the group quotient, and the third-party surface.
//
//go:embed bookgodep
var bookgodepFS embed.FS

// bookpprofFS embeds the profile suite (apps/sqlapplet/bookpprof/*.md) —
// exploration lenses over the pprof_* ad-hoc datasets the imzrt Profiles
// tab publishes (doc/adr-background-work/pprof-profiles-as-data.md M3).
//
//go:embed bookpprof
var bookpprofFS embed.FS

// bookcapmapFS embeds the competence suite (apps/sqlapplet/bookcapmap/*.md) —
// the ADR-0168 business-capability corpus as the four lenses its §SD9 replaces
// the prototype's webapps with: the corpus at a glance, one competence at a
// time, the hierarchy as a treemap, and the link lint.
//
//go:embed bookcapmap
var bookcapmapFS embed.FS

// bookcoverageFS embeds the continuous-coverage suite
// (apps/sqlapplet/bookcoverage/*.md) — canned lenses over the live
// keelson.coverage_* tables of the ADR-0169 sampler: the totals, the
// package treemap, and the uncovered-functions work list.
//
//go:embed bookcoverage
var bookcoverageFS embed.FS

// bookjsonbenchFS embeds the jsonbench-on-facts trial's result lenses
// (apps/sqlapplet/bookjsonbench/*.md) — canned reads over the facts table
// that `jsonbench results` writes, so the trial reports through the layer it
// measures (doc/trials/jsonbench-on-facts/, protocol §6 Reporting).
//
//go:embed bookjsonbench
var bookjsonbenchFS embed.FS

// bookcodevolFS embeds the code-volume suite
// (apps/sqlapplet/bookcodevol/*.md) — canned lenses over the ADR-0173
// self-inspection tables keelson.go_modules and keelson.go_symbols: how much
// of this binary is its own code and how much is somebody else's, the module
// inventory ranked by contributed machine code, the same split as a treemap,
// and the shipped-vs-executed contrast against the coverage tables.
//
//go:embed bookcodevol
var bookcodevolFS embed.FS

// bookcatalogFS embeds the data-catalog suite
// (apps/sqlapplet/bookcatalog/*.md) — canned lenses over the four ADR-0170
// `boxer.tables_*` tables a `boxer datacatalog refresh` writes: what this
// ClickHouse instance holds, which leeway tables share a schema, and which
// opaque ones no panel knows how to draw yet.
//
//go:embed bookcatalog
var bookcatalogFS embed.FS

// bookleewayFS embeds the leeway-schema suite
// (apps/sqlapplet/bookleeway/*.md) — canned lenses over the ADR-0226
// `leeway.*` views, which decode a physical column name into its section,
// column, role, lane kind, aspects and groups over system.tables and
// system.columns: what carries leeway names here, what each section stores,
// where the bytes went, what the aspect vocabularies sit on, and which tables
// share a schema. Always current, and it classifies nothing — the verdict
// stays bookcatalog's.
//
//go:embed bookleeway
var bookleewayFS embed.FS

// bookadrFS embeds the decision-corpus suite (apps/sqlapplet/bookadr/*.md) —
// canned lenses over the ADR-0122 §SD4 `keelson('adr')` family, which reads
// this repository's decision records rather than the running process.
//
//go:embed bookadr
var bookadrFS embed.FS

// booklading is the lading store's book (ADR-0200 §SD8, M0): the snapshot
// ledger, a directory, find, content search, history, diff, du, problems and
// the block audit — the ADR-0198 §7 operations as pasteable chapters, every
// knob prelude-bound and `'*'` (every visible mount) the default mount.
//
//go:embed booklading
var bookladingFS embed.FS

// bookwatchbill is the durable-work book (ADR-0223 §SD7): the queue in
// flight, the failures with their chains, outcomes by kind, abandonments
// by run, and one job's timeline — over the two `keelson('watchbill*')`
// tables, so it needs no external ClickHouse.
//
//go:embed bookwatchbill
var bookwatchbillFS embed.FS

// bookappstate is the app-state book (ADR-0185 §SD6, M1): what each app
// keeps across restarts — persisted values, workingsets, column-width
// overrides — over `keelson('app_state')` and `keelson('workingsets')`, so
// browsing works before the manager app and its delete seam exist.
//
//go:embed bookappstate
var bookappstateFS embed.FS

// bookchsys is the ClickHouse-introspection book: the server's own system
// tables through play's panels — its sampling profiler as a flamegraph, one
// query's processor pipeline and the table dependency graph as graphs,
// column storage as a treemap, part events on a timeline and query reads as
// a sankey. It reads the default endpoint, not the in-process one.
//
//go:embed bookchsys
var bookchsysFS embed.FS

func init() {
	registration.Fail("appbook.RegisterFamily", appbook.RegisterFamily(Family()))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "sqlapplet", help.MustSub(bookFS, "book"), []app.TopicT{app.TopicRuntime}))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "topology", help.MustSub(booktopoFS, "booktopo"), []app.TopicT{app.TopicTopology}))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "godep", help.MustSub(bookgodepFS, "bookgodep"), []app.TopicT{app.TopicCode}))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "pprof", help.MustSub(bookpprofFS, "bookpprof"), []app.TopicT{app.TopicObservability}))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "watchbill", help.MustSub(bookwatchbillFS, "bookwatchbill"), []app.TopicT{app.TopicRuntime}))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "appstate", help.MustSub(bookappstateFS, "bookappstate"), []app.TopicT{app.TopicRuntime}))
	// TopicObservability: what the ClickHouse server did — its profiler, its
	// pipelines, its merges, its reads. The two documents about what it holds
	// (dependencies, storage) carry TopicData in their own frontmatter.
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "chsys", help.MustSub(bookchsysFS, "bookchsys"), []app.TopicT{app.TopicObservability}))
	// TopicCode: the corpus describes what the toolbelt can do, which is the
	// shape of the repository at a coarser grain than packages. It is not
	// TopicAbout — that topic is provenance and licence, not a queryable body
	// of documents someone reads to find something out.
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "capmap", help.MustSub(bookcapmapFS, "bookcapmap"), []app.TopicT{app.TopicCode}))
	// TopicObservability, like pprof: what a running process did, measured
	// from inside it — not TopicCode, which is what the repository is.
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "coverage", help.MustSub(bookcoverageFS, "bookcoverage"), []app.TopicT{app.TopicObservability}))
	// TopicObservability, like pprof and coverage: measurements of what ran,
	// not a description of what the repository is.
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "jsonbench", help.MustSub(bookjsonbenchFS, "bookjsonbench"), []app.TopicT{app.TopicObservability}))
	// TopicCode rather than TopicObservability: these tables describe what
	// the binary is made of — a property of the code that shipped — even
	// though they are read from the running process. The one applet that
	// crosses into "what ran" reads the coverage tables to say so explicitly.
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "codevol", help.MustSub(bookcodevolFS, "bookcodevol"), []app.TopicT{app.TopicCode}))
	// TopicData: the subject is the ClickHouse instance's own contents — what
	// tables exist and what shape they are — not the repository (TopicCode) and
	// not what a process did (TopicObservability).
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "catalog", help.MustSub(bookcatalogFS, "bookcatalog"), []app.TopicT{app.TopicData}))
	// TopicAbout, the topic docs-search already claims for the same corpus:
	// the subject is the project's own record of its decisions, not the code
	// (TopicCode) and not the process (TopicRuntime).
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "adr", help.MustSub(bookadrFS, "bookadr"), []app.TopicT{app.TopicAbout}))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "lading", help.MustSub(bookladingFS, "booklading"), []app.TopicT{app.TopicData}))
	// TopicData, beside catalog: the subject is this ClickHouse instance's own
	// schema. The two are read together — catalog says whether a table really
	// is leeway, this says what its names spell out — and neither answers the
	// other's question (ADR-0226 §SD2).
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindApplet, "leeway", help.MustSub(bookleewayFS, "bookleeway"), []app.TopicT{app.TopicData}))
}

// storeDefaultTopics classifies runtime-authored applets (ADR-0132 "O4"),
// which arrive through the store rather than a book and so have no default
// to inherit. They are SQL someone wrote in the playground; nothing more
// specific is knowable without asking the author, and §SD1's vocabulary has
// no "misc" member by design.
var storeDefaultTopics = []app.TopicT{app.TopicSql}

// Family is the minter of SQL applets (ADR-0415 §SD2): every markdown
// document of a book registered under app.KindApplet that carries a
// role-less `sql` fence, in the ADR-0132 §SD1 shape. A document without one
// is a prose page of the book and mints nothing.
//
// The book's topics are the default ADR-0158 §SD7 classification: a book is
// a curated set on one subject, and a document's own `topics:` frontmatter
// wins outright, being the more specific statement.
//
// Minting reads frontmatter and fences only. It does not parse any applet's
// SQL: a buffer is classified when its applet first opens, so a committed
// applet whose SQL does not parse mints, and fails on open with the parse
// error. The corpus test, which goes through [ParseBook], classifies every
// committed applet and is what keeps such a document off main.
func Family() (f appbook.Family) {
	return appbook.Family{Kind: app.KindApplet, Minter: minter{}}
}

// minter is the family's minter: how a document becomes an applet, and the
// buffer play opens for one (appbook.BaseTextI).
type minter struct{}

var _ appbook.MinterI = minter{}
var _ appbook.BaseTextI = minter{}

func (minter) Mint(doc appbook.Document) (m appbook.Minted, err error) { return mint(doc) }

// BaseText is the applet's buffer as its document writes it: the text of
// the role-less sql fence, unparsed. A stored document carries no path, so
// it is read under the store's book and its slug.
func (minter) BaseText(doc appbook.Document) (text string, err error) {
	book, name := doc.Book, strings.TrimSuffix(doc.Path, appbook.DocSuffix)
	if book == "" {
		book = storeBookID
	}
	if name == "" {
		name = doc.Slug
	}
	def, err := parseDocShape(book, name, doc.Text)
	if err != nil {
		return
	}
	if def == nil {
		err = appbook.ErrNotADocument
		return
	}
	return def.SQL, nil
}

func mint(doc appbook.Document) (m appbook.Minted, err error) {
	// The path a help book over the same file system names the page by.
	def, err := parseDocShape(doc.Book, strings.TrimSuffix(doc.Path, appbook.DocSuffix), doc.Text)
	if err != nil {
		return
	}
	if def == nil {
		err = appbook.ErrNotADocument
		return
	}
	def.pending = &pendingClass{}
	if len(def.Topics) == 0 {
		def.Topics = doc.Topics
	}
	manifest := manifestFor(def, doc.Root)
	m.Manifest = manifest
	m.Ctor = func() (a app.AppI, ctorErr error) {
		a = &appletApp{def: def, m: manifest}
		return
	}
	return
}

// WindowSize opens an applet at a chosen size, for scripted screenshots.
//
// It mirrors play's `BOXER_PLAY_WINDOW_SIZE` and exists for the same reason:
// the host's archetype fallback is a 900×640 application window, and an applet
// whose document places panes in three zones (ADR-0132 Update 2026-08-14)
// opens with all three of them cramped — which a capture would then record as
// the shape of the applet rather than the shape of the default window. Inert
// when unset, so an ordinary launch is unaffected.
var WindowSize = env.NewString(env.Spec{
	Name:        "BOXER_SQLAPPLET_WINDOW_SIZE",
	Description: "open an applet window at \"WxH\" logical points (scripted screenshots); empty or unparseable keeps the host's archetype default",
	Category:    env.CategoryE("boxer-sqlapplet"),
})

// DatasetEvents is a fault-injection knob for the dataset binder's event path
// (ADR-0188 §SD3). "on" subscribes to runtime.adhoc.event.> and acts on the events
// (the default); "drop" subscribes but discards every event, which is what a
// slow consumer on NATS core experiences and leaves the reconcile tick alone
// to keep the binding in step; "off" does not subscribe at all, the
// pre-events poll. It exists so the headless lane can show the reconcile
// working against a running host; it is not an operating knob.
var DatasetEvents = env.NewCategorialString(env.Spec{
	Name:        "BOXER_SQLAPPLET_DATASET_EVENTS",
	Default:     "on",
	Description: "dataset binder event path (ADR-0188 §SD3): on = subscribe and act; drop = subscribe but discard, reconcile alone binds (fault injection); off = do not subscribe, poll",
	Category:    env.CategoryE("boxer-sqlapplet"),
}, []string{"on", "drop", "off"})

// DatasetReconcile overrides the binder's reconcile interval — how often a
// window with events subscribed re-asks for pending aliases and verifies its
// bound handles (ADR-0188 §SD3). The default is the value the binder would
// use anyway; shorten it for the headless lane or under a lossy transport.
var DatasetReconcile = env.NewDuration(env.Spec{
	Name:        "BOXER_SQLAPPLET_DATASET_RECONCILE",
	Default:     "30s",
	Description: "dataset binder reconcile interval with events subscribed (ADR-0188 §SD3); a Go duration such as 30s or 5s",
	Category:    env.CategoryE("boxer-sqlapplet"),
})

// appletSurfaceHints reads [WindowSize] into a manifest's window hints.
//
// The registry caches an environment value on first read, which is right for a
// manifest built once at registration and is why the parsing lives in
// [parseSurfaceHints] — a pure function is the half worth testing.
func appletSurfaceHints() (h app.SurfaceHints) {
	return parseSurfaceHints(WindowSize.Get())
}

// parseSurfaceHints reads a "WxH" spelling. Unset, unparseable or out of range
// returns the zero value, which the host reads as "pick the archetype default"
// — a window of zero size is never what an unreadable knob should produce.
func parseSurfaceHints(raw string) (h app.SurfaceHints) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), "x")
	if len(parts) != 2 {
		return
	}
	w, wErr := strconv.Atoi(strings.TrimSpace(parts[0]))
	ht, hErr := strconv.Atoi(strings.TrimSpace(parts[1]))
	if wErr != nil || hErr != nil || w <= 0 || ht <= 0 || w > 65535 || ht > 65535 {
		return
	}
	h.PreferredWidth = uint16(w)
	h.PreferredHeight = uint16(ht)
	return
}

// manifestFor builds the minted manifest. Help is the whole contributing
// book's FS joined with the shared agent topic (sqlapplet_help.go), so the
// applet's prose page is reachable through the Help center; narrowing Help
// to the single document is a recorded nicety for later. The cap list is the attenuation in manifest form (ADR-0132 §SD8):
// the two escape hatches only — runtime.clipboard.write for the per-fence Copy in
// the Definition drawer and runtime.windowhost.open for Open in Playground
// (ADR-0135 §SD7) — and no persisted keys, because the buffer is committed
// definition.
func manifestFor(def *AppletDef, bookFsys fs.FS) (m app.Manifest) {
	m = app.Manifest{
		Id:       app.AppIdT(appletIdPrefix + def.Slug),
		Version:  "0.1.0",
		Display:  def.Title,
		Title:    def.Title,
		Summary:  def.Summary,
		Icon:     def.Icon,
		Topics:   def.Topics,
		Keywords: def.Keywords,
		Kind:     app.KindApplet,
		Surface:  app.SurfaceWindowed,
		// No hints unless the screenshot knob is set: the host's archetype
		// default is the right window for an applet opened by a person.
		SurfaceHints: appletSurfaceHints(),
		Help:         appletHelp(bookFsys),
		// The operable subset of play's catalog plus get_definition and
		// filtered set_signal (sqlapplet_app_ops.go); store and origin
		// applets mark get_definition untrusted (ADR-0274 §SD2).
		Operations: appletOpsFor(def).Catalog(),
		Caps: []app.SubjectFilter{
			clipboardbroker.WriteCap("Copy a fenced block out of the Definition drawer (ADR-0132 §SD3): the document is the artifact"),
			windowopen.OpenCap("Open in Playground (ADR-0135 §SD7): the §SD3 escape-hatch upgrade"),
		},
	}
	// Declared datasets add the two capabilities their binding needs
	// (ADR-0134 §SD4, ADR-0188 §SD3): resolving an alias at open, and
	// hearing the service's publish/retract events so the binding follows
	// the dataset for the life of the window. A dataset-less applet keeps
	// the two-cap surface.
	if len(def.Datasets) > 0 {
		m.Caps = append(m.Caps,
			adhocdata.ResolveCap("resolve declared dataset aliases to their newest live handles at open (ADR-0134 §SD4)"),
			adhocdata.EventsCap("follow declared datasets as they are published and withdrawn (ADR-0188 §SD3)"),
		)
	}
	return
}
