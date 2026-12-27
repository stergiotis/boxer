package play

// play_sql_assist.go is what a SQL editor needs to help the person who types
// in it, held by whoever hosts one: the completion engine over this build's
// registries and the endpoint's catalog (ADR-0190), the list at the caret
// (ADR-0432), and the underlines that say which names were recognised. play's
// editor and the notebook's query cell are its two hosts.

import (
	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/chtype"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// SqlAssist is the help one SQL editor gives. It is used from the render
// goroutine alone; its questions to the endpoint run off it.
//
// The engine runs on every frame the editor renders. That is cheap by
// construction: the site walk is a lex-tier scan, the registries are in
// process, a probe answers from its memo, and nothing here parses.
type SqlAssist struct {
	client *Client
	// vocab is the endpoint's function listing, the host's own where it has
	// one; ownVocab says it was made here.
	vocab    *vocabProbe
	ownVocab bool

	// tables are the names the host has beside the endpoint's; see
	// [SqlAssistOptions].
	opts      SqlAssistOptions
	tables    []SqlTable
	tablesGen uint64

	engine *sqlcomplete.Engine
	// result is recomputed every frame from the editor's published site, so
	// the tint, the list at the caret and the pane never disagree about which
	// caret they describe.
	result sqlcomplete.Result
	// list is the list at the caret and the signature hint (ADR-0432).
	list *sqleditor.Completion
	// vocabAsked says a provider has asked the vocabulary probe, so the
	// frames that follow look for its answer ([SqlAssist.pollProbes]).
	vocabAsked bool

	// catalog is the endpoint half of the providers, one probe per question.
	catalog *catalogProbe

	// findings is the off-caret validation of the buffer's literals (§SD9),
	// memoised by the buffer it describes. Recomputed only when the buffer
	// changes, because it walks every literal in the statement while the site
	// walk is per caret.
	findings    []sqlcomplete.Finding
	findingsFor string

	// result is memoised by the request it answers: the engine resolves its
	// providers on every Complete, and the editor asks once a frame whether
	// or not the caret moved. resultValid is separate from a zero key because
	// an empty buffer at caret 0 is a real request with a real (silent)
	// answer.
	resultKey   completionKey
	resultValid bool

	// exprItems is the composed expression-position answer — the source's
	// columns, this build's declared vocabulary, and every function the
	// endpoint carries — memoised by the table it is for. Composing it walks
	// and sorts a few thousand names, which is not a per-frame cost.
	exprItems []sqlcomplete.Item
	exprTable string
	exprGen   uint64
	exprValid bool
}

// SqlTable is a table the host knows and the endpoint does not: a query of a
// notebook, which the ones after it read by name.
type SqlTable struct {
	Name string
	Doc  string
	// Columns are its columns as far as they are known; none before the
	// query has run.
	Columns []SqlColumn
}

// SqlColumn is one of a table's columns, its type as ClickHouse spells it, ""
// when that is not known.
type SqlColumn struct {
	Name string
	Type string
}

// SqlColumnsOf are the columns of a result as ClickHouse has their types. A
// type it has no one spelling for is left unsaid.
func SqlColumnsOf(schema *arrow.Schema) (cols []SqlColumn) {
	cols = make([]SqlColumn, 0, schema.NumFields())
	for _, f := range schema.Fields() {
		cols = append(cols, SqlColumn{Name: f.Name, Type: clickHouseTypeOf(f.Type)})
	}
	return
}

var clickHouseScalars = map[arrow.Type]string{
	arrow.BOOL: "Bool", arrow.INT8: "Int8", arrow.INT16: "Int16", arrow.INT32: "Int32", arrow.INT64: "Int64",
	arrow.UINT8: "UInt8", arrow.UINT16: "UInt16", arrow.UINT32: "UInt32", arrow.UINT64: "UInt64",
	arrow.FLOAT32: "Float32", arrow.FLOAT64: "Float64", arrow.STRING: "String", arrow.BINARY: "String",
	arrow.LARGE_STRING: "String", arrow.LARGE_BINARY: "String", arrow.DATE32: "Date32",
}

func clickHouseTypeOf(dt arrow.DataType) string {
	switch t := dt.(type) {
	case *arrow.DictionaryType:
		return clickHouseTypeOf(t.ValueType)
	case *arrow.TimestampType:
		zone := ""
		if t.TimeZone != "" {
			zone = ", " + marshalling.EscapeString(t.TimeZone)
		}
		return "DateTime64(" + itoa(int(t.Unit)*3) + zone + ")"
	case *arrow.ListType:
		if of := clickHouseTypeOf(t.Elem()); of != "" {
			return "Array(" + of + ")"
		}
		return ""
	}
	return clickHouseScalars[dt.ID()]
}

// SqlAssistOptions says what an editor's text may name.
type SqlAssistOptions struct {
	// HostTablesOnly offers the host's tables and their columns and nothing
	// of the endpoint, for a text that is not sent there.
	HostTablesOnly bool
}

// NewSqlAssist returns the help for an editor whose list draws under ids. A
// nil client asks no endpoint: this build's own names are offered, and the
// host's tables.
func NewSqlAssist(ids *c.WidgetIdStack, scopeKey string, client *Client) (inst *SqlAssist) {
	return &SqlAssist{client: client, list: sqleditor.NewCompletion(ids, scopeKey)}
}

// SetTables gives the names the host has beside the endpoint's, and says what
// the text may name. gen identifies them: the same gen is the same tables.
func (inst *SqlAssist) SetTables(gen uint64, tables []SqlTable, opts SqlAssistOptions) {
	if gen == inst.tablesGen && opts == inst.opts {
		return
	}
	inst.tables, inst.tablesGen, inst.opts = tables, gen, opts
	inst.resultValid, inst.exprValid = false, false
	inst.findingsFor, inst.findings = "", nil
	// The providers were wired for the options.
	inst.engine = nil
}

// Edit draws ed bound to f and helps in it. unhandled are the captured keys
// the list did not use: the host reads these and not the result's Keys, since
// an Escape that closed the list is not one that closes the host's cell.
//
// The capture fields of f are the host's own; what the list needs is added.
func (inst *SqlAssist) Edit(ed *sqleditor.Editor, f sqleditor.Frame) (res sqleditor.Result, unhandled []c.CapturedKey) {
	// What to capture is last frame's decision, because the keys are part of
	// the frame this Bind is about to resolve.
	capture := inst.completionList().Capture()
	f.CaptureTab = f.CaptureTab || capture.Tab
	f.CaptureKeys |= capture.Keys
	f.CaptureChords |= capture.Chords
	res = ed.Bind(f)
	inst.refresh(res)
	var edited bool
	if unhandled, edited = inst.advance(ed, res); edited {
		// An accepted candidate edits the buffer under this frame, so the
		// frame is bound again: what follows reads one buffer and one caret
		// (ADR-0432 §SD3).
		f.Insert = ""
		res = ed.Bind(f)
		inst.refresh(res)
		inst.advance(ed, res)
	}
	ed.Render(sqleditor.Decoration{Styled: inst.styled(res.Buffer)})
	inst.completionList().Render(ed)
	return
}

// advance runs the list at the caret for this frame: this frame's answer, and
// last frame's keys and click (ADR-0432). edited says the buffer was, by a
// candidate accepted or a line break handed back, so the caller must bind the
// editor again before it derives anything further from the frame.
func (inst *SqlAssist) advance(ed *sqleditor.Editor, res sqleditor.Result) (unhandled []c.CapturedKey, edited bool) {
	ev := inst.completionList().Update(sqleditor.CompletionInput{
		Editor:  res,
		Result:  inst.result,
		Focused: ed.Focused(),
	})
	// A line break the list took from the editor and did not use is applied
	// the way a candidate is.
	return ev.Unhandled, (ev.Accepted || ev.LineBreak) && ed.Replace(ev.Edit)
}

// Busy reports a question to the endpoint that is still open, so that the host
// draws the frame its answer lands in.
func (inst *SqlAssist) Busy() bool {
	for _, l := range inst.probeLanes() {
		if l != nil && l.peek().loading {
			return true
		}
	}
	return false
}

func (inst *SqlAssist) probeLanes() (lanes []*nodeLane) {
	if inst.vocab != nil {
		lanes = append(lanes, inst.vocab.lane)
	}
	if inst.catalog != nil {
		for _, l := range inst.catalog.lanes {
			lanes = append(lanes, l)
		}
	}
	return
}

// Close ends the questions to the endpoint.
func (inst *SqlAssist) Close() {
	if inst.catalog != nil {
		for _, l := range inst.catalog.lanes {
			l.close()
		}
	}
	if inst.ownVocab {
		inst.vocab.close()
	}
}

// styled are the underlines of the names the engine could check: the token at
// the caret where it matched exactly, and every literal of the text.
func (inst *SqlAssist) styled(buffer string) (out []codeview.StyledSection) {
	if sec, ok := inst.resolvedToken(buffer); ok {
		out = append(out, sec)
	}
	return append(out, inst.findingSections(buffer)...)
}

// resolvedToken is the editor half of the two-way match report (ADR-0190
// §SD9): an underline in the resolved tone over the token the completion
// engine matched exactly.
func (inst *SqlAssist) resolvedToken(buffer string) (sec codeview.StyledSection, ok bool) {
	res := inst.result
	if res.Match != sqlcomplete.MatchExact {
		return
	}
	r := res.Partial
	if r.Stop <= r.Start || r.Stop > len(buffer) {
		return
	}
	sec = codeview.StyledSection{
		Start: uint32(r.Start), Stop: uint32(r.Stop),
		Flags: codeview.StyleUnderline,
		Color: sqleditor.ToneResolved,
	}
	ok = true
	return
}

// findingSections tints the literals the completion engine could
// check (ADR-0190 §SD9). Ranges that no longer index the buffer are dropped
// rather than clamped: a tint in the wrong place is worse than none.
func (inst *SqlAssist) findingSections(buffer string) (out []codeview.StyledSection) {
	findings := inst.findings
	if len(findings) == 0 {
		return
	}
	out = make([]codeview.StyledSection, 0, len(findings))
	for i := range findings {
		r := findings[i].Range
		if r.Stop <= r.Start || r.Stop > len(buffer) {
			continue
		}
		tone := styleErrorTone
		if findings[i].Resolved {
			tone = sqleditor.ToneResolved
		}
		out = append(out, codeview.StyledSection{
			Start: uint32(r.Start), Stop: uint32(r.Stop),
			Flags: codeview.StyleUnderline,
			Color: tone,
		})
	}
	return
}

// completionKey identifies the request a memoised answer belongs to.
//
// The site is not in here because it does not need to be: the lex-tier walk
// derives it from the buffer and the caret alone (ADR-0147 §SD2), so those two
// fields pin it. scope is compared by identity — a new sentinel parse
// publishes a new one. gen catches the remaining input, a probe answering.
type completionKey struct {
	buffer string
	caret  int
	scope  *sqlcomplete.Scope
	gen    uint64
}

// refresh recomputes this frame's answer from the editor's site. Call it right
// after Bind: one caret per frame, or the overlays and the list describe
// different buffers.
func (inst *SqlAssist) refresh(res sqleditor.Result) {
	st := inst
	if st.engine == nil {
		if st.catalog == nil {
			st.catalog = newCatalogProbe(inst.client)
		}
		if inst.vocab == nil && inst.client != nil {
			inst.vocab, inst.ownVocab = newVocabProbe(inst.client), true
		}
		st.engine = &sqlcomplete.Engine{
			Vocab:     sqlvocab.Default,
			Providers: inst.providers(),
			// grammar1 takes `expr.name` on a named tuple since ADR-0190
			// §SD11, so the fields of a call receiver are a spelling that
			// parses, canonicalises and runs — which is the condition §SD7
			// gates that receiver on.
			NamedTupleAccess: true,
		}
	}
	// The off-caret validation walks every literal, so it is keyed on the
	// buffer rather than on the caret. The caret is passed anyway: the token
	// being typed is excluded, because a name half written is not a wrong one.
	if st.findingsFor != res.Buffer {
		st.findings = st.engine.Validate(res.Buffer, res.Scope, res.Caret)
		st.findingsFor = res.Buffer
	}
	inst.pollProbes()
	key := completionKey{
		buffer: res.Buffer,
		caret:  res.Caret,
		scope:  res.Scope,
		gen:    inst.probeGen(),
	}
	if st.resultValid && st.resultKey == key {
		return
	}
	st.result = st.engine.Complete(sqlcomplete.Request{
		Site:      res.Site,
		Scope:     res.Scope,
		Statement: res.Buffer,
		Caret:     res.Caret,
	})
	st.resultKey = key
	st.resultValid = true
}

// pollProbes asks the questions still open once more.
//
// A probe's answer is banked by the demand that finds it landed, and while
// the buffer and the caret hold still nothing demands: the memo in
// [SqlAssist.refresh] answers before any provider runs. Without this
// an answer that arrives after the person stopped typing would wait for their
// next key, and a list that was armed for it would not open.
func (inst *SqlAssist) pollProbes() {
	st := inst
	st.catalog.poll()
	if st.vocabAsked {
		if _, ready := inst.vocab.demand(); ready {
			st.vocabAsked = false
		}
	}
}

// probeGen counts what the completion's probes have banked.
//
// Every probe behind these providers is write-once per session: the catalog
// memoises one entry per question it has asked and never evicts, and the
// vocabulary probe fills its container once and short-circuits after. So this
// only ever increases, and an answer stamped with it is stale exactly when a
// probe has landed since — which is the one thing that can change a
// provider's reply for an unchanged buffer and caret.
func (inst *SqlAssist) probeGen() (gen uint64) {
	if c := inst.catalog; c != nil {
		gen = uint64(len(c.memo)) + uint64(len(c.types))
	}
	if v := inst.vocab; v != nil && v.installed != nil {
		gen++
	}
	return
}

// providers wires the in-process registries this build can answer
// from (ADR-0190 §SD12's A rows).
//
// A domain with no provider here is silent, and the pane says so — that is
// §SD1's posture, not an omission to fill in with a guess. What is missing
// today is what needs a source this build does not have in process: the leeway
// sections of the bound table (ADR-0147 §SD9's schema reader), the membership
// registry, the identity tag registry, and everything under `system.*`.
func (inst *SqlAssist) providers() (p sqlcomplete.Providers) {
	p = inProcessCompletionProviders(inst.datasetAliases)
	inst.addEndpointProviders(&p)
	inst.addHostTables(&p)
	return
}

// addEndpointProviders wires the endpoint half (§SD12's B rows)
// and the expression position, which mixes both halves. Render-goroutine
// only: every catalog provider demands its probe.
func (inst *SqlAssist) addEndpointProviders(p *sqlcomplete.Providers) {
	// The endpoint half (§SD12's B rows). Every one is a probe: off the frame
	// thread, cached, and "not yet" until it answers.
	p.Catalog = sqlcomplete.Catalog{
		Databases: func() ([]sqlcomplete.Item, bool) { return inst.catalog.databases() },
		Tables:    func(db string) ([]sqlcomplete.Item, bool) { return inst.catalog.tables(db) },
		Columns:   func(table string) ([]sqlcomplete.Item, bool) { return inst.catalog.columns(table) },
		ColumnType: func(table string, column string) (chtype.Type, bool) {
			return inst.catalog.columnType(table, column)
		},
		Settings:  func() ([]sqlcomplete.Item, bool) { return inst.catalog.settings() },
		TypeNames: func() ([]sqlcomplete.Item, bool) { return inst.catalog.typeNames() },
		TimeZones: func() ([]sqlcomplete.Item, bool) { return inst.catalog.timeZones() },
		Formats:   func() ([]sqlcomplete.Item, bool) { return inst.catalog.formats() },
		Dictionaries: func() ([]sqlcomplete.Item, bool) {
			return inst.catalog.dictionaries()
		},
	}
	// A free expression position is not one catalogue: a column of the
	// statement's source and a callable name are both valid there, and
	// offering only one of them would be exactly as wrong as offering neither.
	//
	// The vocabulary half is this build's own declared set, which needs no
	// probe; the endpoint's function list rides the Vocabulary tab's lane
	// (§SD12 B5) — one lane, two readers.
	//
	// Memoised on the table it is for, because it is the one provider here
	// whose population is large: the endpoint's function list runs to a few
	// thousand names, and composing plus sorting them is not something a
	// frame should repeat for an answer that cannot have changed. The
	// returned slice is shared with the memo — [sqlcomplete.Engine.Complete]
	// copies before it stamps kinds and insert texts, so no caller writes to
	// it.
	p.Expressions = func(table string) (items []sqlcomplete.Item, ready bool) {
		st := inst
		// Asked before the memo check, so that a question this position has
		// is asked even where the items below are served from the memo. The
		// answer is banked by a later demand — the next call here, or the
		// frame's poll (pollProbes) — and banking it moves gen.
		pairs, pairsReady := st.catalog.combinators()
		// A listing that has not landed — a slow endpoint, a table it does
		// not have — leaves the columns out rather than the answer: the
		// functions and the vocabulary do not depend on it, and a list that
		// stayed shut until the probe answered would stay shut for good where
		// it never does (ADR-0432 §SD6). Demanded here for the reason the
		// pairs are: landing moves gen, so the memo does not outlive the gap.
		var cols []sqlcomplete.Item
		if table != "" {
			cols, _ = st.columnsOf(table)
		}
		gen := inst.probeGen()
		if st.exprValid && st.exprTable == table && st.exprGen == gen {
			return st.exprItems, true
		}
		items = appendNear(items, cols, sqlcomplete.NearStatement)
		items = append(items, inst.vocabularyItems()...)
		installed, probeReady := inst.vocab.demandAll()
		st.vocabAsked = !probeReady
		if probeReady {
			// Sorted iteration, not a map range: the order a map hands these
			// back is randomised per range, so the sort below used to get a
			// freshly shuffled few-thousand-element input every time it ran
			// and could never recognise one it had already ordered.
			for name := range installed.IterateKeys() {
				items = append(items, sqlcomplete.Item{
					Text: name, Kind: sqlcomplete.ItemFunction, Source: "on this endpoint",
					Near: sqlcomplete.NearEndpoint,
				})
			}
		}
		if pairsReady {
			items = appendNear(items, pairs, sqlcomplete.NearEndpoint)
		}
		sortCompletionItems(items)
		st.exprItems = items
		st.exprTable = table
		st.exprGen = gen
		st.exprValid = true
		return items, true
	}
}

// addHostTables puts the host's tables before the endpoint's, whose name they
// take where both have it, or in place of them.
func (inst *SqlAssist) addHostTables(p *sqlcomplete.Providers) {
	of := p.Catalog
	p.Catalog.Tables = func(db string) (items []sqlcomplete.Item, ready bool) {
		if db == "" {
			for i := range inst.tables {
				items = append(items, sqlcomplete.Item{Text: inst.tables[i].Name, Kind: sqlcomplete.ItemTable,
					Doc: inst.tables[i].Doc, Source: "this document", Near: sqlcomplete.NearStatement})
			}
		}
		if inst.opts.HostTablesOnly {
			return items, true
		}
		theirs, ready := of.Tables(db)
		for _, it := range theirs {
			if _, own := inst.hostTable(it.Text); !own || db != "" {
				items = append(items, it)
			}
		}
		// The host's names are an answer while the endpoint's are not in yet.
		return items, ready || len(items) > 0
	}
	p.Catalog.Columns = func(table string) (items []sqlcomplete.Item, ready bool) {
		if t, own := inst.hostTable(table); own {
			return t.columnItems(), true
		}
		if inst.opts.HostTablesOnly {
			return nil, true
		}
		return of.Columns(table)
	}
	p.Catalog.ColumnType = func(table string, column string) (t chtype.Type, ok bool) {
		if own, is := inst.hostTable(table); is {
			for _, col := range own.Columns {
				if col.Name == column {
					t, err := chtype.Parse(col.Type)
					return t, err == nil
				}
			}
			return
		}
		if inst.opts.HostTablesOnly {
			return
		}
		return of.ColumnType(table, column)
	}
	if inst.opts.HostTablesOnly {
		none := func() ([]sqlcomplete.Item, bool) { return nil, true }
		p.Catalog.Databases, p.Catalog.Settings, p.Catalog.Dictionaries, p.IntrospectionTables = none, none, none, none
		p.Expressions = func(table string) ([]sqlcomplete.Item, bool) {
			if t, own := inst.hostTable(table); own {
				return t.columnItems(), true
			}
			// Before the text says what it reads, it may read any of them.
			seen := make(map[string]bool)
			var items []sqlcomplete.Item
			for _, t := range inst.tables {
				for _, it := range t.columnItems() {
					if !seen[it.Text] {
						seen[it.Text] = true
						items = append(items, it)
					}
				}
			}
			return items, true
		}
	}
}

// columnsOf are a table's columns, the host's or the endpoint's.
func (inst *SqlAssist) columnsOf(table string) ([]sqlcomplete.Item, bool) {
	if t, own := inst.hostTable(table); own {
		return t.columnItems(), true
	}
	return inst.catalog.columns(table)
}

func (inst *SqlAssist) hostTable(name string) (t SqlTable, ok bool) {
	for i := range inst.tables {
		if inst.tables[i].Name == name {
			return inst.tables[i], true
		}
	}
	return
}

func (inst SqlTable) columnItems() (items []sqlcomplete.Item) {
	items = make([]sqlcomplete.Item, 0, len(inst.Columns))
	for _, col := range inst.Columns {
		items = append(items, sqlcomplete.Item{Text: col.Name, Kind: sqlcomplete.ItemColumn, Type: col.Type,
			Source: inst.Name, Near: sqlcomplete.NearStatement})
	}
	return
}

// vocabularyItems are the names this build declares, with the marks
// the Vocabulary tab shows.
//
// The marks travel WITH the row rather than filtering it: a function this
// endpoint is missing is still a name the buffer may use — the expansion may
// be client-side, or the endpoint may be about to be provisioned — and hiding
// it would hide the provisioning fact the tab exists to report (§SD8).
func (inst *SqlAssist) vocabularyItems() (items []sqlcomplete.Item) {
	installed, ready := inst.vocab.demand()
	return vocabularyCompletionItems(installed, ready)
}

// datasetAliases are the ad-hoc dataset aliases bound in this session.
func (inst *SqlAssist) datasetAliases() (out []string) {
	if inst.client == nil {
		return
	}
	return inst.client.DatasetAliases()
}

// completionList is the list at the caret, made on first use for an instance
// built without one; such a list has no ids and draws nothing.
func (inst *SqlAssist) completionList() *sqleditor.Completion {
	st := inst
	if st.list == nil {
		st.list = sqleditor.NewCompletion(nil, "")
	}
	return st.list
}
