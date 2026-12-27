package play

// play_completion_panel.go is the completion wiring: the engine and its
// providers, the list at the caret (ADR-0432), and the Completion tool tab
// (ADR-0190) — what may stand where the caret is, with the match state shown
// on the rows and, for an exact match, on the token itself.
//
// It is the Vocabulary tab's sibling, not its replacement. The tab is the
// browse-and-reconcile view — every name this build declares, sectioned by
// where it runs, marked against what the endpoint carries; the pane is the
// glance at the caret. They share a substrate: the same table widget, the same
// muted cell tones, the same provisioning marks, and — since ADR-0190 §SD4 —
// the same registry of declared functions.
//
// The engine runs every frame the editor renders, whether or not this tab is
// open, because the editor's tint reads the same result (§SD9). It is cheap by
// construction: the site walk is a lex-tier scan, every provider here is an
// in-process registry, and nothing on this path parses.

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/db/clickhouse/chtype"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/componentsql"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// completionPaneProbeSalt namespaces this pane's size probe. NOT
// CaptureAvailableSize, which is one process-wide slot the frame's last capture
// wins.
const completionPaneProbeSalt uint64 = 0x704ab1e5a1700002

// completionState is the tab's cross-frame state over the editor's assist,
// which holds this frame's answer.
type completionState struct {
	SqlAssist
	pane sqleditor.PaneState
	// paneEdit is a candidate clicked in the pane, applied by the next editor
	// render: the pane draws after the editor, and an edit made then would be
	// overwritten by the editor's own write-back. paneEditFor is the buffer
	// the clicked row was offered for, which the edit's offsets belong to.
	paneEdit    sqlcomplete.Edit
	paneEditFor string
	paneEditOk  bool

	paneW, paneH float32
}

// sqlAssist is the editor's assist, bound to the window's client and
// vocabulary listing.
func (inst *PlayApp) sqlAssist() *SqlAssist {
	st := &inst.completion.SqlAssist
	st.client, st.vocab = inst.client, inst.vocab
	return st
}

// refreshCompletion recomputes this frame's answer from the editor's site.
//
// Called from renderSqlEditor right after Bind, for the reason every other
// caret-derived producer is: one caret per frame, or the overlays and the pane
// describe different buffers.
func (inst *PlayApp) refreshCompletion(res sqleditor.Result) { inst.sqlAssist().refresh(res) }

// completionProbeGen counts what the completion's probes have banked.
func (inst *PlayApp) completionProbeGen() uint64 { return inst.sqlAssist().probeGen() }

// completionProviders are the providers of the editor's engine.
func (inst *PlayApp) completionProviders() sqlcomplete.Providers { return inst.sqlAssist().providers() }

// completionList is the list at the caret.
func (inst *PlayApp) completionList() *sqleditor.Completion { return inst.sqlAssist().completionList() }

// inProcessCompletionProviders are the providers this build answers without
// asking an endpoint: pure functions of in-process registries, plus the
// session's bound dataset aliases. complete_sql and validate_sql build their
// own engine over them off the render goroutine (play_ops_completion.go).
func inProcessCompletionProviders(aliases func() []string) (p sqlcomplete.Providers) {
	p.ComponentKinds = func() (items []sqlcomplete.Item, ready bool) {
		kinds := componentsql.Default.Kinds()
		items = make([]sqlcomplete.Item, 0, len(kinds))
		for _, k := range kinds {
			it := sqlcomplete.Item{Text: k, Kind: sqlcomplete.ItemComponentKind, Source: "components"}
			if b, ok := componentsql.Default.Lookup(k); ok {
				it.Doc = "published by " + b.Store + " over " + b.Table
			}
			items = append(items, it)
		}
		return items, true
	}
	p.ComponentType = func(kind string) (t chtype.Type, ok bool) {
		b, hit := componentsql.Default.Lookup(kind)
		if !hit {
			return
		}
		t, err := b.ProjectionType()
		return t, err == nil
	}
	p.IntrospectionTables = func() (items []sqlcomplete.Item, ready bool) {
		// The plane's own catalog: a host serves its registry, not
		// introspect.Default. The datasets it holds under their handles are
		// left out — a buffer names them by the alias it bound.
		names := slices.DeleteFunc(introspect.LocalTableNames(), adhocdata.IsHandle)
		var bound []string
		if aliases != nil {
			bound = aliases()
		}
		items = make([]sqlcomplete.Item, 0, len(names)+len(bound))
		for _, n := range names {
			items = append(items, sqlcomplete.Item{Text: n, Kind: sqlcomplete.ItemTable, Source: "introspection"})
		}
		// Ad-hoc dataset aliases are tables no catalogue enumerates: they exist
		// only because this session bound them (ADR-0134 §SD4), which is why
		// the answer is per buffer rather than per build.
		for _, a := range bound {
			items = append(items, sqlcomplete.Item{
				Text: a, Kind: sqlcomplete.ItemTable, Source: "bound dataset",
				Doc: "an ad-hoc dataset this session bound",
			})
		}
		return items, true
	}
	p.Channels = func() (items []sqlcomplete.Item, ready bool) {
		return membershipChannelItems(""), true
	}
	p.SupportRoles = func() (items []sqlcomplete.Item, ready bool) {
		items = make([]sqlcomplete.Item, 0, len(common.AllColumnRoles))
		for _, r := range common.AllColumnRoles {
			items = append(items, sqlcomplete.Item{
				Text: r.String(), Kind: sqlcomplete.ItemSupportRole, Source: "leeway roles",
			})
		}
		return items, true
	}
	p.Aspects = func() (items []sqlcomplete.Item, ready bool) {
		return aspectItems(), true
	}
	// The extraction family's trailing tokens are one position taking three
	// prefixes in any order, so the answer is their union. `col:` is absent
	// until ADR-0147 §SD9's schema reader can name a section's value columns;
	// deferred: add it there, keyed on the section this call names.
	p.ExtractionTokens = func(section string) (items []sqlcomplete.Item, ready bool) {
		return membershipChannelItems("chan:"), true
	}
	p.Glosses = func() (items []sqlcomplete.Item, ready bool) {
		for g := range gloss.Default().All() {
			items = append(items, sqlcomplete.Item{
				Text: g.MediaType(), Kind: sqlcomplete.ItemGloss, Source: "gloss catalog", Doc: g.Doc(),
			})
		}
		slices.SortFunc(items, func(a sqlcomplete.Item, b sqlcomplete.Item) int {
			return strings.Compare(a.Text, b.Text)
		})
		return items, true
	}
	p.GlossKeys = func(mediaType string) (items []sqlcomplete.Item, ready bool) {
		g, ok := gloss.Default().Lookup(mediaType)
		if !ok {
			return nil, true
		}
		specs := g.Params()
		items = make([]sqlcomplete.Item, 0, len(specs))
		for _, s := range specs {
			doc := s.Doc
			if len(s.Values) > 0 {
				doc = strings.TrimSpace(doc + " — one of " + strings.Join(s.Values, ", "))
			}
			items = append(items, sqlcomplete.Item{
				Text: s.Name, Kind: sqlcomplete.ItemGlossKey, Source: mediaType, Doc: doc,
			})
		}
		return items, true
	}
	return
}

// appendNear appends src to dst with the candidates placed at near
// (ADR-0432 §SD2): the same listing is the statement's own in one position
// and the endpoint's at large in another, so the place is the caller's to say.
// src is not written to — a catalog listing is shared with its memo.
func appendNear(dst []sqlcomplete.Item, src []sqlcomplete.Item, near sqlcomplete.NearE) []sqlcomplete.Item {
	for i := range src {
		it := src[i]
		it.Near = near
		dst = append(dst, it)
	}
	return dst
}

// membershipChannelItems renders the authorable membership channels — the
// mixed ones excluded, since they carry two lanes and no per-column spelling
// mints two columns (ADR-0181 §SD8).
func membershipChannelItems(prefix string) (items []sqlcomplete.Item) {
	items = make([]sqlcomplete.Item, 0, len(common.AllMembershipSpecs))
	for _, m := range common.AllMembershipSpecs {
		if m.ContainsMixed() || m == common.MembershipSpecNone {
			continue
		}
		items = append(items, sqlcomplete.Item{
			Text: prefix + m.String(), Kind: sqlcomplete.ItemChannel, Source: "leeway channels",
		})
	}
	return
}

// aspectItems are the three aspect vocabularies under the prefixes the
// authoring surface spells them with.
func aspectItems() (items []sqlcomplete.Item) {
	items = make([]sqlcomplete.Item, 0,
		len(encodingaspects.AllAspects)+len(valueaspects.AllAspects)+len(useaspects.AllAspects))
	for _, a := range encodingaspects.AllAspects {
		items = append(items, sqlcomplete.Item{
			Text: "enc:" + a.String(), Kind: sqlcomplete.ItemAspect, Source: "encoding aspects",
		})
	}
	for _, a := range valueaspects.AllAspects {
		items = append(items, sqlcomplete.Item{
			Text: "sem:" + a.String(), Kind: sqlcomplete.ItemAspect, Source: "value aspects",
		})
	}
	for _, a := range useaspects.AllAspects {
		items = append(items, sqlcomplete.Item{
			Text: "use:" + a.String(), Kind: sqlcomplete.ItemAspect, Source: "use aspects",
		})
	}
	return
}

// renderCompletionTab draws the tab body.
//
// No ScrollArea around it, for the Vocabulary tab's reason: the pane's table is
// an etable, which brings its own scroll and culls the rows outside it.
func (inst *PlayApp) renderCompletionTab() {
	st := &inst.completion
	for rt := range c.RichTextLabel(sqleditor.PaneHeading(st.result)) {
		rt.Small().Weak()
	}
	c.Separator().Horizontal().Send()

	// Probed HERE: after the chrome and before the table, because the rect a
	// probe reports is the room left for the NEXT widget.
	if w, h, ok := c.CapturePaneSize(inst.ids.PrepareHighEntropy(completionPaneProbeSalt).Derive()); ok {
		st.paneW, st.paneH = w, h
	}

	res := sqleditor.RenderPane(sqleditor.PaneInput{
		Ids:       inst.ids,
		ScopeKey:  "completion",
		State:     &st.pane,
		Result:    st.result,
		MaxHeight: st.paneH,
		Width:     st.paneW,
	})
	if res.Accepted {
		st.paneEdit, st.paneEditFor, st.paneEditOk = res.Edit, st.resultKey.buffer, true
		// The edit sets the caret and asks for the focus, and a hidden tab's
		// body is discarded uninterpreted (see InsertSqlAtCaret).
		inst.raiseDockTab(dockTabEditor)
	}
}

// vocabularyCompletionItems is [SqlAssist.vocabularyItems] over an installed
// set already in hand, which complete_sql reads from the snapshot.
func vocabularyCompletionItems(installed map[string]string, ready bool) (items []sqlcomplete.Item) {
	entries := vocabDeclared(sqlvocab.Default)
	vocabMarkInstalled(entries, installed)
	items = make([]sqlcomplete.Item, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if _, dup := seen[e.Name]; dup {
			continue
		}
		seen[e.Name] = struct{}{}
		it := sqlcomplete.Item{
			Text: e.Name, Kind: sqlcomplete.ItemFunction, Doc: e.Doc, Source: e.Family,
		}
		if mark, _ := vocabRowMark(e, e.Where, ready); mark != "" {
			it.Marks = []string{mark}
		}
		items = append(items, it)
	}
	return
}

// sortCompletionItems orders a composed list by name, case-insensitively so a
// mixed-case corpus does not split into two runs.
//
// The comparison folds in place rather than lowering both operands. This runs
// over the endpoint's whole function list, and a comparator that allocated two
// strings per call made strings.ToLower the largest single allocation source
// in the process — enough garbage that collection, not rendering, was what
// tripped the slow-frame warning.
func sortCompletionItems(items []sqlcomplete.Item) {
	slices.SortFunc(items, func(a sqlcomplete.Item, b sqlcomplete.Item) int {
		return compareFoldThenExact(a.Text, b.Text)
	})
}

// compareFoldThenExact is the completion corpus's total order: case-insensitive
// first, so a mixed-case population stays in one run, then the exact spelling.
//
// The second tier is what keeps it a TOTAL order rather than merely a grouping,
// and that matters beyond sort stability: [vocabProbe] keys a container on this
// comparator, and names that folded together without a tiebreak would be one
// key. ClickHouse registers case-variant aliases as separate functions
// (`substring` and `SUBSTRING` are both in system.functions), so collapsing
// them would drop names the endpoint really carries.
func compareFoldThenExact(a string, b string) int {
	if c := compareFold(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// compareFold orders a against b the way a bytewise comparison of
// strings.ToLower(a) and strings.ToLower(b) would, without building either.
//
// The two agree because ToLower maps rune for rune — it is Map(unicode.ToLower)
// with no special-casing — and UTF-8 preserves code-point order, so comparing
// lowered runes pairwise reaches the same verdict as comparing the lowered
// encodings byte by byte.
func compareFold(a string, b string) int {
	// What this orders is SQL identifiers, so the ASCII path is the one that
	// normally runs to completion; the rune path picks up from the first byte
	// either side puts out of range, by which point the prefixes fold equal.
	for i := 0; i < len(a) && i < len(b); i++ {
		ca, cb := a[i], b[i]
		if ca >= utf8.RuneSelf || cb >= utf8.RuneSelf {
			return compareFoldRunes(a[i:], b[i:])
		}
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	return compareLen(a, b)
}

// compareFoldRunes is compareFold's non-ASCII tail.
func compareFoldRunes(a string, b string) int {
	for len(a) > 0 && len(b) > 0 {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		ra, rb = unicode.ToLower(ra), unicode.ToLower(rb)
		if ra != rb {
			if ra < rb {
				return -1
			}
			return 1
		}
		a, b = a[na:], b[nb:]
	}
	return compareLen(a, b)
}

// compareLen breaks the tie when one string ran out first, which under a
// prefix-wise comparison is what makes the shorter one sort first.
func compareLen(a string, b string) int {
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

// advanceCompletion runs the list at the caret for this frame: this frame's
// answer, and last frame's keys and click (ADR-0432). ok says the buffer was
// edited — a candidate accepted, or a line break handed back — so the caller
// must bind the editor again before it derives anything further from the
// frame.
func (inst *PlayApp) advanceCompletion(res sqleditor.Result) (ok bool) {
	st := &inst.completion
	if st.paneEditOk {
		// A click in the pane, on a row offered for the buffer of the frame
		// it was drawn in. Dropped when this frame's buffer is another one:
		// the edit's offsets would land somewhere else in it.
		st.paneEditOk = false
		if st.paneEditFor == res.Buffer && inst.editor.Replace(st.paneEdit) {
			return true
		}
	}
	unhandled, edited := st.advance(inst.editor, res)
	for _, k := range unhandled {
		// The list takes Enter while it is open, and with it the run chord,
		// which the editor would otherwise have left for the poll.
		if k.Code == keycodes.Enter && (k.Command() || k.Ctrl()) {
			inst.claimRunChord(!k.Shift(), k.Shift())
		}
	}
	return edited
}
