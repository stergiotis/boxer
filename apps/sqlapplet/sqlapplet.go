// Package sqlapplet makes SQL-defined applets first-class boxer apps
// (ADR-0132): each applet is one committed markdown document — frontmatter
// as the manifest, prose as the help page, the first `sql` fence as the play
// buffer — and the host mints one real app.Manifest per document, serving
// every instance as an attenuated embedded play (`NewLivePlayApp` with the
// exploration chrome removed).
//
// Contributing packages register applet books with appbook.RegisterBook
// under app.KindApplet (an embedded fs.FS of .md documents, mirroring the
// help facility); this package is the kind's [Family], and the shell's
// appbook.MintDefault mints the books before launch resolution, so
// `--launch <appletId>` and the Apps menu see the minted set (ADR-0415).
package sqlapplet

import (
	"bytes"
	"io/fs"
	"maps"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appletstore"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// appletIdPrefix is the synthetic-id namespace minted manifests live under
// (the demo-id precedent: a path extended past the owning package). The slug
// completes it; both halves are durably public — renaming a shipped slug is
// a deprecation event (ADR-0132 §SD2).
const appletIdPrefix = "github.com/stergiotis/boxer/apps/sqlapplet/"

// EndpointE selects the server an applet speaks to (ADR-0132 §SD7).
type EndpointE uint8

const (
	// EndpointDefault — the env-configured ClickHouse, exactly as play's own
	// launcher resolves it.
	EndpointDefault EndpointE = iota
	// EndpointIntrospection — the in-process ADR-0094 `/query` endpoint.
	// Parameter binding works there since ADR-0133 M3 (the chhttp dialect
	// plus the broker's SET-prelude channel); the remaining parity gaps are
	// read counters and progress headers, recorded in ADR-0133 §SD4.
	EndpointIntrospection
)

// String names the endpoint as frontmatter and get_definition spell it.
func (inst EndpointE) String() (s string) {
	switch inst {
	case EndpointIntrospection:
		s = "introspection"
	default:
		s = "default"
	}
	return
}

// TabSel is one entry of an explicit frontmatter `tabs:` list: a result-panel
// slug, optionally bound to a split node by CTE name (`table:recent`,
// ADR-0132 §SD4 riding ADR-0097 slice 6c), and optionally placed in a layout
// zone (`table@bottom`, ADR-0132 Update 2026-08-14).
//
// The full form is `<panel>[:<node>][@<zone>]`. The zone comes last because
// the node binding was there first and a suffix cannot be added in front of
// one without re-reading every existing document.
type TabSel struct {
	ID   string
	Node string
	// Zone is the pane's placement, empty for the panel's own default. See
	// [tabZones] for the three an author may name and why the other two are
	// not among them.
	Zone string
}

// AppletDef is one parsed applet document, ready to mint.
type AppletDef struct {
	Slug   string
	BookID string
	Title  string
	// Summary is the document's required frontmatter `summary:` — the one
	// line the launcher renders beneath the title (ADR-0214 §SD4). Required
	// at parse rather than defaulted from the document's leading prose: that
	// paragraph is written to open a document, and the launcher needs the
	// line that tells this applet from the others in its book.
	Summary  string
	Icon     string
	Tabs     []TabSel // nil = auto (all result panels; accept/reject decides at render)
	Endpoint EndpointE
	SQL      string
	BandsSQL string // optional `sql bands` aux fence (Timeline panel-local SQL)
	// Preamble is the optional `md preamble` aux fence: explanatory markdown
	// the instance renders above the result panes. It is deliberately its own
	// fence rather than the document's leading prose — an author decides what
	// belongs over the numbers and what belongs in the Definition drawer, and
	// existing applets gain nothing they did not ask for. Note that
	// [scanFences] does not nest, so a preamble cannot itself contain a
	// fenced block.
	Preamble string
	// Class is the ADR-0132 §SD5 security class of SQL. It gates AutoRun at
	// mount: only QuerySecurityRead applets run on open.
	//
	// [ParseDocSource] computes it (and HasUnboundSlots) before returning. A
	// def minted from a committed book does not: it carries both pending
	// until [NewEmbedded] first opens it, because classifying means parsing
	// the buffer, and doing that for every applet of every book at startup
	// was most of the shell's boot allocation. Until then Class holds its
	// zero value, QuerySecurityMutating, which is the conservative reading.
	Class analysis.QuerySecurityClassE
	// HasUnboundSlots notes whether the buffer carries `{name:Type}`
	// placeholders its SET prelude does not bind — signals, in ADR-0097
	// terms. Such an applet opens with the Live toggle preset
	// (panel-written signals re-run the buffer, ADR-0132 §SD3); a fully
	// prelude-bound buffer does not (its params re-run via the strip's
	// prelude rewrite and an explicit or auto Run).
	HasUnboundSlots bool
	// Datasets are the stable ad-hoc dataset aliases the buffer references
	// as keelson('<alias>') (ADR-0134 §SD4). An embedder binds each to an
	// ephemeral handle before mount. The corpus gate treats them as
	// valid-by-declaration.
	Datasets []string
	// DatasetsHint is the frontmatter `datasets_hint`: one line telling a
	// reader how to produce the declared datasets, shown in the applet's
	// notice strip while an alias is still unbound. Optional, and only
	// meaningful alongside Datasets.
	//
	// It exists because the alias is the only thing the runtime knows: play
	// can say `pprof_cpu` has nothing behind it, but only the author knows
	// that imzrt's Profiles tab is what puts something there. Without it the
	// empty state names a table the reader has never heard of.
	DatasetsHint string
	// Source is the document's raw markdown — the definition itself, kept so
	// an instance can show a reader what it was minted from (play's
	// "Definition" drawer). Bytes rather than a parsed markdown.Doc: parsing
	// at mint time would hold a segment tree per corpus document for the
	// whole session, where the drawer needs one per opened applet. A def
	// built by hand rather than parsed carries none, and the drawer is
	// simply absent.
	Source []byte
	// Topics classify the applet by subject for the launcher (ADR-0158
	// §SD2). Set from a frontmatter `topics:` list; nil when the document
	// omits it, in which case the *minter* fills the contributing book's
	// default (see Family) — the grouping the corpus already carries,
	// which pre-0158 minting discarded. The default lands at mint rather
	// than at parse because ParseDocSource is shared with the runtime store
	// and with embedders, neither of which has a book to default from.
	//
	// A frontmatter topic outside the registered vocabulary fails the parse
	// rather than being dropped: a silently ignored topic would mint an
	// applet the launcher cannot section.
	Topics []app.TopicT
	// Keywords are the document's optional frontmatter `keywords:` list,
	// passed through to the manifest as free retrieval text (ADR-0158 §SD4).
	Keywords []string

	// pending is non-nil while Class and HasUnboundSlots are still to be
	// computed (see Class). A pointer so the def stays copyable; nil on every
	// def that is classified or built by hand, whose fields are then final.
	pending *pendingClass
}

// pendingClass defers one def's classification to its first use. The def is
// shared by every window of its applet, so the once is what keeps two opens
// from classifying it twice or racing on the fields.
type pendingClass struct {
	once sync.Once
	err  error
}

// ensureClassified computes Class and HasUnboundSlots if they are pending,
// and returns the classification error, which is the same on every call. A
// def that is not pending returns nil without parsing anything.
func (def *AppletDef) ensureClassified() (err error) {
	p := def.pending
	if p == nil {
		return
	}
	p.once.Do(func() {
		p.err = def.classify()
	})
	err = p.err
	return
}

// classify parses SQL and sets Class and HasUnboundSlots from the result.
func (def *AppletDef) classify() (err error) {
	// The §SD5 class. An unclassifiable buffer is a definition error (§SD6),
	// never a runtime surprise — the conservative direction with the corpus
	// test as the gate, which runs every committed applet through here.
	pr, perr := nanopass.Parse(def.SQL)
	if perr != nil {
		err = eb.Build().Str("bookID", def.BookID).Str("slug", def.Slug).Errorf("sqlapplet: buffer does not parse (cannot classify, ADR-0132 §SD5/§SD6): %w", perr)
		return
	}
	class, _, cerr := analysis.ClassifyQuerySecurity(pr)
	if cerr != nil {
		err = eb.Build().Str("bookID", def.BookID).Str("slug", def.Slug).Errorf("sqlapplet: classify: %w", cerr)
		return
	}
	def.Class = class
	// Unbound slots = placeholders minus the prelude-bound names (the
	// ADR-0097 signal definition). Extraction failures leave the flag
	// false — the Live preset is a convenience, never a correctness gate.
	if unbound, uerr := play.UnboundSlotsFromParse(pr); uerr == nil {
		def.HasUnboundSlots = unbound
	}
	return
}

// slugPattern is the accepted applet-slug shape. The slug becomes the minted
// Manifest.Id basename and therefore its NATS-safe SubjectAlias; the rule is
// the applet store's, so a committed and a stored slug obey the same one.
var slugPattern = appletstore.SlugPattern

// datasetAliasPattern is the accepted ad-hoc dataset alias shape: a bare
// ClickHouse identifier, since it is interpolated as keelson('<alias>')
// and rewritten to a handle client-side (ADR-0134 §SD4).
var datasetAliasPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// tabZones are the layout zones a `tabs:` entry may place a pane in, mapped to
// play's own (ADR-0132 Update 2026-08-14, riding ADR-0097 slice 6a).
//
// Three of play's five, and the two missing ones are missing on purpose.
// `editor` holds the buffer an applet does not have, and `tools` is the leaf
// beside it — both are chrome zones, and a result pane placed in one would sit
// in a column whose reason for existing was attenuated away. An author who
// wants a pane elsewhere is asking for a *layout*, and body/side/bottom are the
// three positions a layout has once the editor is gone.
var tabZones = map[string]play.TabZoneE{
	"body":   play.TabZoneBody,
	"side":   play.TabZoneSide,
	"bottom": play.TabZoneBottom,
}

// resultTabIDs are play's result-panel registry slugs an explicit `tabs:`
// list may name (the chrome tabs are never listable — attenuation removes
// them wholesale, ADR-0132 §SD3).
var resultTabIDs = map[string]struct{}{
	"table":       {},
	"projection":  {},
	"timeline":    {},
	"vectorfield": {},
	"bowtie":      {},
	"riskmatrix":  {},
	"tolerance":   {},
	"world":       {},
	"kanban":      {},
	"chat":        {},
	"cards":       {},
	"network":     {},
	"graphview":   {},
	"sankey":      {},
	"dist":        {},
	"icicle":      {},
	"series":      {},
	"treemap":     {},
	"chart":       {},
	"files":       {},
	"schema":      {},
	"detail":      {},
}

// fence is one fenced code block of a document: the info-string language,
// the optional role marker (the second info-string token, ADR-0132 §SD1),
// and the body text.
type fence struct {
	Lang string
	Role string
	Text string
}

// scanFences extracts the fenced code blocks of a markdown source. Fences
// open with three backticks at the start of a line (the corpus convention;
// indented fences are not recognized) and close with a bare three-backtick
// line. Nested longer fences are not supported.
func scanFences(src []byte) (fences []fence) {
	lines := strings.Split(string(src), "\n")
	var cur *fence
	var body []string
	for _, line := range lines {
		if cur == nil {
			if !strings.HasPrefix(line, "```") {
				continue
			}
			info := strings.Fields(strings.TrimPrefix(line, "```"))
			cur = &fence{}
			if len(info) > 0 {
				cur.Lang = info[0]
			}
			if len(info) > 1 {
				cur.Role = info[1]
			}
			body = body[:0]
			continue
		}
		if strings.TrimSpace(line) == "```" {
			cur.Text = strings.Join(body, "\n")
			fences = append(fences, *cur)
			cur = nil
			continue
		}
		body = append(body, line)
	}
	return
}

// ParseBook parses every markdown document of one applet book into applet
// definitions. A document without a role-less `sql` fence is a plain prose
// page and yields no definition (a book may carry an overview page); every
// violation of the ADR-0132 §SD1/§SD6 rules yields one error naming the
// document. defs come back sorted by slug.
//
// Every def comes back classified, which is what makes ParseBook the corpus
// gate (§SD6). Minting uses [parseBookLazy] instead.
func ParseBook(bookID string, fsys fs.FS) (defs []*AppletDef, errs []error) {
	defs, errs = parseBookLazy(bookID, fsys)
	kept := defs[:0]
	for _, def := range defs {
		if err := def.ensureClassified(); err != nil {
			errs = append(errs, err)
			continue
		}
		kept = append(kept, def)
	}
	defs = kept
	return
}

// parseBookLazy is [ParseBook] without classification: every def comes back
// with Class and HasUnboundSlots pending, so no buffer is parsed. Nor is any
// markdown: a document is read for its fences and its frontmatter only. The
// help page each document also is gets parsed when someone opens it.
func parseBookLazy(bookID string, fsys fs.FS) (defs []*AppletDef, errs []error) {
	if fsys == nil {
		errs = append(errs, eb.Build().Str("bookID", bookID).Errorf("sqlapplet: book has a nil fs.FS"))
		return
	}
	// The documents a help book over fsys indexes, and under the same
	// paths: every .md file at any depth, named without its suffix.
	walkErr := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, eb.Build().Str("bookID", bookID).Str("path", p).Errorf("sqlapplet: walk book: %w", err))
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		docPath := strings.TrimSuffix(p, ".md")
		src, rerr := fs.ReadFile(fsys, p)
		if rerr != nil {
			errs = append(errs, eb.Build().Str("bookID", bookID).Str("path", docPath).Errorf("sqlapplet: source unavailable: %w", rerr))
			return nil
		}
		def, derr := parseDocShape(bookID, docPath, src)
		if derr != nil {
			errs = append(errs, derr)
			return nil
		}
		if def != nil {
			def.pending = &pendingClass{}
			defs = append(defs, def)
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, eb.Build().Str("bookID", bookID).Errorf("sqlapplet: walk book: %w", walkErr))
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Slug < defs[j].Slug })
	return
}

// ParseDocSource parses one applet document from raw markdown — the shared
// core behind the committed-book path and the runtime store's save gate
// (ADR-0132 Update "O4"): both submit the identical document shape and are
// judged by the identical rules. A nil def with a nil error is a prose
// page. The def comes back classified.
func ParseDocSource(bookID string, path string, src []byte) (def *AppletDef, err error) {
	def, err = parseDocShape(bookID, path, src)
	if err != nil || def == nil {
		return
	}
	err = def.classify()
	return
}

// parseDocShape is [ParseDocSource] up to, and not including, classifying
// the buffer: fences, frontmatter and the rules on both. It parses no
// markdown beyond the frontmatter block.
func parseDocShape(bookID string, path string, src []byte) (def *AppletDef, err error) {
	fences := scanFences(src)
	var primary, bands, preamble *fence
	for i := range fences {
		f := &fences[i]
		switch f.Lang {
		case "sql":
			switch f.Role {
			case "":
				// The FIRST role-less sql fence is the buffer; later ones are
				// prose examples (they keep their Snippets-style Insert buttons
				// when the doc renders as help, and mint nothing).
				if primary == nil {
					primary = f
				}
			case "bands":
				if bands != nil {
					err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: more than one `sql bands` fence")
					return
				}
				bands = f
			default:
				err = eb.Build().Str("bookID", bookID).Str("path", path).Str("role", f.Role).Errorf("sqlapplet: unknown `sql` fence role (known: bands)")
				return
			}
		case "md", "markdown":
			switch f.Role {
			case "":
				// A prose example that happens to be markdown — not a directive.
			case "preamble":
				if preamble != nil {
					err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: more than one `md preamble` fence")
					return
				}
				preamble = f
			default:
				err = eb.Build().Str("bookID", bookID).Str("path", path).Str("lang", f.Lang).Str("role", f.Role).Errorf("sqlapplet: unknown fence role (known: preamble)")
				return
			}
		}
	}
	if primary == nil {
		if bands != nil || preamble != nil {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: aux fence without a buffer (no role-less `sql` fence)")
		}
		// No fences at all: a prose page, not an applet.
		return
	}
	sql := strings.TrimSpace(primary.Text)
	if sql == "" {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: empty sql buffer")
		return
	}
	slug := strings.TrimSuffix(path, ".md")
	if !slugPattern.MatchString(slug) {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Str("slug", slug).Str("pattern", slugPattern.String()).Errorf("sqlapplet: slug must match the required pattern")
		return
	}
	kv, fmErr := markdown.ParseFrontmatter(src)
	if fmErr != nil {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: %w", fmErr)
		return
	}
	fm := map[string]any{}
	if kv != nil {
		maps.Insert(fm, kv.IteratePairs())
	}
	// The frontmatter key, deliberately not DocInfo.Title — the latter falls
	// back to the first heading, and a minted display name should be an
	// explicit authoring decision.
	title, _ := fm["title"].(string)
	if title == "" {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `title` is required")
		return
	}
	summary, _ := fm["summary"].(string)
	if summary == "" {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `summary` is required")
		return
	}
	def = &AppletDef{
		Slug:    slug,
		BookID:  bookID,
		Title:   title,
		Summary: summary,
		SQL:     sql,
		// Cloned: the runtime-store path parses a document off the bus, and
		// a def outlives the request buffer it was read from.
		Source: bytes.Clone(src),
	}
	if bands != nil {
		def.BandsSQL = strings.TrimSpace(bands.Text)
	}
	if preamble != nil {
		def.Preamble = strings.TrimSpace(preamble.Text)
	}
	if icon, has := fm["icon"]; has {
		s, isStr := icon.(string)
		if !isStr {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `icon` must be a string")
			return
		}
		def.Icon = s
	}
	if def.Endpoint, err = parseEndpoint(bookID, path, fm["endpoint"]); err != nil {
		return
	}
	if def.Tabs, err = parseTabs(bookID, path, fm["tabs"]); err != nil {
		return
	}
	if def.Datasets, err = parseDatasets(bookID, path, fm["datasets"]); err != nil {
		return
	}
	if def.DatasetsHint, err = parseDatasetsHint(bookID, path, fm["datasets_hint"], def.Datasets); err != nil {
		return
	}
	if def.Topics, err = parseTopics(bookID, path, fm["topics"]); err != nil {
		return
	}
	if def.Keywords, err = parseKeywords(bookID, path, fm["keywords"]); err != nil {
		return
	}
	return
}

// parseEndpoint maps the frontmatter `endpoint` value; absent or "default"
// is the env-configured ClickHouse.
func parseEndpoint(bookID string, path string, v any) (ep EndpointE, err error) {
	if v == nil {
		return
	}
	s, isStr := v.(string)
	if !isStr {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `endpoint` must be a string")
		return
	}
	switch s {
	case "", "default":
		ep = EndpointDefault
	case "introspection":
		ep = EndpointIntrospection
	default:
		err = eb.Build().Str("bookID", bookID).Str("path", path).Str("endpoint", env.RedactURL(s)).Errorf("sqlapplet: unknown endpoint (known: default, introspection)")
	}
	return
}

// parseTabs maps the frontmatter `tabs` value: absent or "auto" is nil (all
// result panels; per-panel accept/reject decides at render, ADR-0132 §SD4);
// a list pins the set and order, each entry `panel` or `panel:ctename`.
func parseTabs(bookID string, path string, v any) (tabs []TabSel, err error) {
	if v == nil {
		return
	}
	if s, isStr := v.(string); isStr {
		if s == "auto" || s == "" {
			return
		}
		err = eb.Build().Str("bookID", bookID).Str("path", path).Str("tabs", s).Errorf("sqlapplet: frontmatter `tabs` must be \"auto\" or a list")
		return
	}
	list, isList := v.([]any)
	if !isList {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `tabs` must be \"auto\" or a list")
		return
	}
	seen := make(map[string]struct{}, len(list))
	for _, item := range list {
		entry, isStr := item.(string)
		if !isStr {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: `tabs` entries must be strings")
			return
		}
		sel := TabSel{ID: entry}
		if head, zone, hasZone := strings.Cut(entry, "@"); hasZone {
			sel.ID = head
			sel.Zone = zone
			if _, known := tabZones[sel.Zone]; !known {
				err = eb.Build().Str("bookID", bookID).Str("path", path).Str("entry", entry).Str("zone", sel.Zone).
					Errorf("sqlapplet: a `tabs` entry names an unknown zone; the zones a document may place a pane in are body, side and bottom")
				return
			}
		}
		if id, node, hasNode := strings.Cut(sel.ID, ":"); hasNode {
			sel.ID = id
			sel.Node = node
			if sel.Node == "" {
				err = eb.Build().Str("bookID", bookID).Str("path", path).Str("entry", entry).Errorf("sqlapplet: `tabs` entry has an empty node binding")
				return
			}
		}
		if _, known := resultTabIDs[sel.ID]; !known {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("entry", entry).Errorf("sqlapplet: `tabs` entry is not a result panel")
			return
		}
		if _, dup := seen[sel.ID]; dup {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("entry", sel.ID).Errorf("sqlapplet: `tabs` lists an entry twice")
			return
		}
		seen[sel.ID] = struct{}{}
		tabs = append(tabs, sel)
	}
	return
}

// parseDatasets maps the frontmatter `datasets` value: absent is nil; a
// list of identifier-shaped aliases the buffer references as
// keelson('<alias>'), each bound to an ephemeral handle by the embedder
// before mount (ADR-0134 §SD4). Duplicates are a definition error.
func parseDatasets(bookID string, path string, v any) (datasets []string, err error) {
	if v == nil {
		return
	}
	list, isList := v.([]any)
	if !isList {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `datasets` must be a list")
		return
	}
	seen := make(map[string]struct{}, len(list))
	for _, item := range list {
		alias, isStr := item.(string)
		if !isStr {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: `datasets` entries must be strings")
			return
		}
		if len(alias) > 64 || !datasetAliasPattern.MatchString(alias) {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("alias", alias).Errorf("sqlapplet: `datasets` alias is not a bare identifier")
			return
		}
		if _, dup := seen[alias]; dup {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("alias", alias).Errorf("sqlapplet: `datasets` lists an alias twice")
			return
		}
		seen[alias] = struct{}{}
		datasets = append(datasets, alias)
	}
	return
}

// parseDatasetsHint maps the frontmatter `datasets_hint` value: absent is
// empty; a string is the one line the notice strip shows while a declared
// alias is unbound. Declaring it without `datasets` is a definition error —
// the hint would never render, which is a typo worth catching at the corpus
// gate rather than a harmless extra key.
func parseDatasetsHint(bookID string, path string, v any, datasets []string) (hint string, err error) {
	if v == nil {
		return
	}
	s, isStr := v.(string)
	if !isStr {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `datasets_hint` must be a string")
		return
	}
	hint = strings.TrimSpace(s)
	if hint != "" && len(datasets) == 0 {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: `datasets_hint` without `datasets` never renders")
		return
	}
	return
}

// parseTopics maps the frontmatter `topics` value into the ADR-0158 §SD1
// vocabulary: absent is nil, which leaves the caller's book default in
// place; a list overrides it wholesale. An unregistered token is a
// definition error rather than a skip — a silently dropped topic would mint
// an applet the launcher cannot section, and the corpus gate is the right
// place to catch a typo (§SD9: at runtime the same mistake costs the applet
// its registration).
func parseTopics(bookID string, path string, v any) (topics []app.TopicT, err error) {
	if v == nil {
		return
	}
	list, isList := v.([]any)
	if !isList {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `topics` must be a list")
		return
	}
	seen := make(map[app.TopicT]struct{}, len(list))
	for _, item := range list {
		name, isStr := item.(string)
		if !isStr {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: `topics` entries must be strings")
			return
		}
		t, known := app.ParseTopic(name)
		if !known {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("topic", name).Errorf("sqlapplet: `topics` names an unregistered topic (ADR-0158 §SD1)")
			return
		}
		if _, dup := seen[t]; dup {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("topic", name).Errorf("sqlapplet: `topics` lists a topic twice")
			return
		}
		seen[t] = struct{}{}
		topics = append(topics, t)
	}
	return
}

// parseKeywords maps the frontmatter `keywords` value: absent is nil, a list
// of free-text retrieval aids otherwise. Deliberately unvalidated beyond
// shape and non-emptiness (ADR-0158 §SD4) — keywords are never rendered as
// structure, so there is no vocabulary for one to violate. Duplicates are
// still refused, since a repeated keyword is a typo rather than a choice.
func parseKeywords(bookID string, path string, v any) (keywords []string, err error) {
	if v == nil {
		return
	}
	list, isList := v.([]any)
	if !isList {
		err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: frontmatter `keywords` must be a list")
		return
	}
	seen := make(map[string]struct{}, len(list))
	for _, item := range list {
		kw, isStr := item.(string)
		if !isStr {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: `keywords` entries must be strings")
			return
		}
		kw = strings.TrimSpace(kw)
		if kw == "" {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Errorf("sqlapplet: `keywords` has an empty entry")
			return
		}
		if _, dup := seen[kw]; dup {
			err = eb.Build().Str("bookID", bookID).Str("path", path).Str("keyword", kw).Errorf("sqlapplet: `keywords` lists a keyword twice")
			return
		}
		seen[kw] = struct{}{}
		keywords = append(keywords, kw)
	}
	return
}
