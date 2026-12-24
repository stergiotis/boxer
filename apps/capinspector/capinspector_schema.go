package capinspector

// capinspector_schema.go renders the leeway schema of the table a capability's
// backend persists into — boxer.facts behind the Facts cap and
// boxer.persiststate behind the persist cap — with the schemaview
// inspector widget (ADR-0075): a section
// navigator on the left, and the decoded canonical type / encoding
// hints / value semantics / membership spec of the selected node on the
// right. The rest of the detail page says which backend serves the cap
// and what it promises; this section says what the rows look like once
// they land.
//
// It is the *authored* schema — the mapping LoadRuntimeFactsMapping or
// persiststore's schema declares — not a live DESCRIBE TABLE. Nothing
// here connects to ClickHouse, so the section reads the same whether the
// effective backend is the durable one or the in-memory fallback.

import (
	"strconv"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/persist/persiststore"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/schemaview"
)

// loadFactsTableDesc is CapFacts' CapSchema.Load: the boxer.facts
// TableDesc, built at most once per process and shared by every open
// inspector window. Memoised rather than built at init because the
// build runs the leeway describe pipeline (CBOR round-trip through the
// table marshaller) and most sessions never open the schema section —
// the same reason the runtime's own DDL path reads the generated
// factsschema/ddl package instead of building a TableDesc at startup.
// Sharing is safe: schemaview treats the TableDesc as read-only and
// mutates only its per-window Model.
var loadFactsTableDesc = sync.OnceValues(buildFactsTableDesc)

func buildFactsTableDesc() (tbl *common.TableDesc, err error) {
	manip, err := factsschema.GetSchemaInManipulator()
	if err != nil {
		err = eh.Errorf("unable to load the boxer.facts schema: %w", err)
		return
	}
	t, err := manip.BuildTableDesc()
	if err != nil {
		err = eh.Errorf("unable to build the boxer.facts table description: %w", err)
		return
	}
	tbl = &t
	return
}

// loadPersistTableDesc is CapPersist's CapSchema.Load: the
// boxer.persiststate TableDesc the generated persist store was emitted
// from (ADR-0105 D3a), memoised for the same reasons as the facts one.
var loadPersistTableDesc = sync.OnceValues(buildPersistTableDesc)

func buildPersistTableDesc() (tbl *common.TableDesc, err error) {
	manip, err := persiststore.GetPersistSchemaInManipulator()
	if err != nil {
		err = eh.Errorf("unable to load the boxer.persiststate schema: %w", err)
		return
	}
	t, err := manip.BuildTableDesc()
	if err != nil {
		err = eh.Errorf("unable to build the boxer.persiststate table description: %w", err)
		return
	}
	tbl = &t
	return
}

// loadWatchbillTableDesc is CapWatchbill's CapSchema.Load: the job
// table's TableDesc the generated store was emitted from (ADR-0223 §SD1),
// memoised for the same reasons as the facts one. The lightweight-update
// settings the table carries beyond this description are rowcas's.
var loadWatchbillTableDesc = sync.OnceValues(buildWatchbillTableDesc)

func buildWatchbillTableDesc() (tbl *common.TableDesc, err error) {
	manip, err := watchbillstore.GetJobSchemaInManipulator()
	if err != nil {
		err = eh.Errorf("unable to load the watchbill job schema: %w", err)
		return
	}
	t, err := manip.BuildTableDesc()
	if err != nil {
		err = eh.Errorf("unable to build the watchbill job table description: %w", err)
		return
	}
	tbl = &t
	return
}

// schemaScopeSalt namespaces the schemaview instance's scope key, which
// the widget turns into *absolute* ids for its tethered legend window
// and its pane probe (schemaview.legendScope, c.ProbeSeq) — ids that
// bypass the id stack and would therefore be identical in two open
// inspector windows. Folding the host's per-window salt in (the
// archgraph idiom, ADR-0026 §SD9) keeps each window's legend and probe
// its own.
const schemaScopeSalt uint64 = 0xbf58476d1ce4e5b9

// schemaScopePrefix derives the per-window half of the scope key, on
// first use rather than at construction: windowhost pushes its salt as
// an id scope around Frame, so a stack read in Mount is still empty.
// Derive() is non-zero by construction, so the empty string is a safe
// "not yet" sentinel.
func (inst *App) schemaScopePrefix() (prefix string) {
	if inst.schemaScope == "" {
		inst.schemaScope = "capschema-" + strconv.FormatUint(inst.ids.PrepareHighEntropy(schemaScopeSalt).Derive(), 36)
	}
	prefix = inst.schemaScope
	return
}

// noTableText is the Storage tab of a capability that owns no table.
const noTableText = "This capability keeps no table of its own. The requests made to it are recorded in the facts store."

// renderStorage is the Storage tab: the table the capability's backend writes,
// and its schema.
func (inst *App) renderStorage(spec CapSpec) {
	if spec.Schema == nil {
		inst.problems.Clear(sourceSchema)
		c.Label(noTableText).Wrap().Send()
		return
	}
	inst.bindSchema(spec)
	c.LabelAtoms(c.Atoms().Text("Rows are written to the ClickHouse table ").
		BeginRichText(spec.Schema.Qualified()).Monospace().End().
		Text(". This is its schema as declared, not read from a server.").Keep()).Wrap().Send()
	if inst.renderSectionProblems(anchorSchema) {
		return
	}
	schemaview.Render(schemaview.Input{
		Ids:      inst.ids,
		ScopeKey: inst.schemaScopePrefix() + "-" + spec.Id,
		Table:    inst.schemaTable,
		State:    &inst.schemaState,
		FillHost: true,
	})
}

// sourceSchema and anchorSchema name the schema section's condition on the
// problem board.
const (
	sourceSchema = "schema"
	anchorSchema = "schema"
)

// bindSchema loads the selected cap's table the first time, and again when
// the selection moves to another schema-carrying cap. A failed build is the
// "schema" condition, replaced at the next bind.
func (inst *App) bindSchema(spec CapSpec) {
	if inst.schemaCap == spec.Id {
		return
	}
	tbl, err := spec.Schema.Load()
	inst.schemaCap = spec.Id
	inst.schemaTable = tbl
	inst.problems.Check(sourceSchema, err, problems.Problem{Code: "schema_unavailable", Anchor: anchorSchema,
		Message: "The storage schema of " + spec.Display + " did not build, so it cannot be shown; the schema's definition has a fault.",
		Values:  []problems.Value{{Key: "cap", Value: string(spec.Id)}, {Key: "table", Value: spec.Schema.Qualified()}}})
}
