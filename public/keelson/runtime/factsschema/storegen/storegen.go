// Package storegen generates a record store bound to the `boxer.facts`
// table: it hands [github.com/stergiotis/boxer/public/storage/recordstore/gen]
// the facts schema and a registry-resolved membership-id snapshot, so the
// store's baked ids agree with the vocabulary its writers use.
//
// This is ADR-0105 D2 (the store-side sibling of `codec/factswrapper`) and
// ADR-0183 D2. Where `factswrapper` resolves membership ids at package init,
// a store must state them at *generation* time — they reach the emitted Scan
// filter SQL and the `<Store>MembershipIds` cross-check map, and an id baked
// from any source other than the codec's own would match nothing on read,
// silently. [MembershipIds] is that one source.
//
// # The store does not own the table
//
// `boxer.facts` is provisioned by `factsstore/chstore`'s SetupTable, which is
// its sole DDL author. A store generated here therefore must not run its own
// EnsureTable against a live server; ADR-0184 SD2 suppresses the verb at
// generation time. The emitted DDL file remains the schema of record for
// review and diffing.
//
// # Not vdd-only
//
// The registry is a parameter, not a constant. `boxer.facts` is shared by
// several vocabularies kept apart by tag value (keelson vdd at 1, the runtime
// vocabulary at 2, capmap at 16, per ADR-0168 §SD6), and a store binds
// whichever one its components are written against.
//
// # Generation lane
//
// Driven by a gen-test in the target package, the way `recordstore/example`
// and `recordstore/sharedsection` are driven. No CLI command exists — the
// repo has none for any record store, and the gen test is its proven lane.
package storegen

import (
	"iter"

	"github.com/stergiotis/boxer/public/keelson/runtime/vocab"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/marshallgen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/registry"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	"github.com/stergiotis/boxer/public/storage/recordstore/gen"
)

// NaturalKeySourceI is the minimal view of a natural-key registry
// [MembershipIds] needs. Declared as a local interface rather than taking
// [registry.HumanReadableNaturalKeyRegistry] so a caller need not thread the
// registry's contract type parameter through, and so a test can supply a
// synthetic vocabulary.
type NaturalKeySourceI interface {
	IterateAll() iter.Seq2[naming.StylableName, registry.RegisteredNaturalKey]
}

// MembershipIds materializes src as the membership name → id map
// [marshallgen.FixedIdsWrapper] takes.
//
// Registries spell natural keys in their own naming style (lower-spinal, for
// every vocabulary in this tree); a component DTO's `lw:` tag spells the same
// membership lowerCamel. This function is the one seam where that conversion
// happens, so the ids a store bakes and the names its DTOs carry cannot
// disagree about which spelling is which.
//
// # Why the conversion is safe, and what is still checked
//
// A registry validates and normalizes at registration: `MustBegin("foo2Bar")`
// stores `foo2-bar`, and a name that is not a valid stylable name is refused
// there rather than here. Every key reaching this function is therefore
// already canonical, and spinal↔lowerCamel is a bijection over canonical
// names — so the documented lossy case (an internal digit-then-letter run,
// which only the upper-case styles mangle) cannot arrive, and two distinct
// keys cannot converge on one lowerCamel spelling. TestMembershipIds_
// RoundTripsEveryRegisteredName pins that over the whole vdd vocabulary,
// which is where ADR-0183 D1 asks for the check.
//
// The two conditions below are consequently *not* reachable through a
// registry. They are checked anyway because [NaturalKeySourceI] is an
// interface — a test, a synthetic vocabulary, or a future non-registry source
// can yield anything — and because the failure they prevent is silent: a
// duplicate map key overwrites, and a zero id matches no row while looking
// like an ordinary number.
//
//   - Two names converging on one lowerCamel spelling is an error naming both.
//   - A zero id is an error. Tag value zero is reserved as invalid
//     (ADR-0106 §SD8), so a zero here means a partially built or zero-value
//     key, never a legitimate assignment.
//
// The snapshot's extent is link-set dependent: a registry populates by
// package-init side effects, so which names appear depends on which
// vocabulary packages the generating binary links. Their *values* do not —
// ids are fixed by registration, not by what else is linked.
func MembershipIds(src NaturalKeySourceI) (ids map[string]uint64, err error) {
	if src == nil {
		err = eh.Errorf("storegen: nil natural-key source")
		return
	}
	ids = make(map[string]uint64)
	// Registered spelling per emitted key, so a collision can name both sides.
	from := make(map[string]naming.StylableName)
	for nk, reg := range src.IterateAll() {
		camel := string(naming.ConvertNameStyle(nk, naming.LowerCamelCase))
		if prev, dup := from[camel]; dup {
			err = eb.Build().Str("membership", camel).
				Str("registered", string(nk)).Str("alsoRegistered", string(prev)).
				Errorf("storegen: two registered names converge on one lowerCamel membership spelling")
			ids = nil
			return
		}
		id := reg.GetId().Value()
		if id == 0 {
			err = eb.Build().Str("naturalKey", string(nk)).
				Errorf("storegen: membership resolves to id zero, which is reserved as invalid (ADR-0106 §SD8)")
			ids = nil
			return
		}
		ids[camel] = id
		from[camel] = nk
	}
	return
}

// AddOriginIds adds the memberships of the shared origin component —
// `audit.Origin`, run, app and instance (ADR-0330 §SD3, ADR-0277 §SD1) — to
// ids, from the runtime vocabulary that owns them. A store whose own
// vocabulary is not the runtime one binds the component through this, so
// its rows carry the slots under the ids every other writer of
// `boxer.facts` uses. A name already in ids under another id is an error:
// it would bake an origin no reader selects.
func AddOriginIds(ids map[string]uint64) (err error) {
	if ids == nil {
		err = eh.Errorf("storegen: nil membership-id map")
		return
	}
	for _, m := range []registry.RegisteredNaturalKey{vocab.MembRuntimeRun, vocab.MembRuntimeApp, vocab.MembLifecycleTileKey} {
		name := string(naming.ConvertNameStyle(m.GetNaturalKey(), naming.LowerCamelCase))
		id := m.GetId().Value()
		if prev, has := ids[name]; has && prev != id {
			err = eb.Build().Str("membership", name).Uint64("id", id).Uint64("already", prev).
				Errorf("storegen: the origin's membership is already in the map under another id")
			return
		}
		ids[name] = id
	}
	return
}

// Input parameterizes one facts-bound store generation. The schema, table
// name, database and row config are not parameters — they are what makes the
// store facts-bound.
type Input struct {
	// PackageName is the Go package the emitted files declare.
	PackageName string
	// StoreName is the exported name prefix (e.g. "Sysmetrics" yields
	// SysmetricsStore, SysmetricsEntity).
	StoreName string
	// ComponentPaths are the lw:-tagged DTO sources, one kind per file.
	ComponentPaths []string
	// OutDir receives the emitted files.
	OutDir string
	// ImportPath is the generated package's own import path; the store file
	// reaches its internal/lowlevel scaffolding through it.
	ImportPath string
	// Ids is the membership-id snapshot, from [MembershipIds]. Every
	// ref-channel membership of every component must appear in it — a missing
	// name fails generation rather than baking a wrong id.
	Ids map[string]uint64
	// DDL optionally overrides the emitted table clauses, including the
	// ADR-0181 §SD4 skip-index policy. Note that the emitted DDL is a
	// statement of intent here and not applied by the store: `chstore` owns
	// this table's DDL (ADR-0184 SD2/SD5). The engine, partition key and
	// sorting key are not among the clauses it overrides: they are the facts
	// layout's, factsschema.DefaultEngineClause (ADR-0397).
	DDL *clickhouse.TableOptions
	// CanonWire gives the store DrainCanonical and CanonicalItem over the
	// facts canonical wire encoder `factsschema/ra` carries (ADR-0327
	// (proposed) §SD2); nothing is emitted for it.
	CanonWire bool
	// Evidence is the evidence profile (ADR-0327 §SD2). Its
	// components' memberships must be in Ids, like every other component's.
	Evidence *gen.Evidence
	// Views declares optional flat current-state SQL views and materialized
	// projection tables emitted via recordstore/gen.ViewSpec.
	Views []gen.ViewSpec
	// Contributions and InsertSettings are gen.Input's, passed through.
	Contributions  bool
	InsertSettings recordstore.InsertSettings
}

// sharedRA is not an option either.
//
// The read-access classes are a function of the table, so a facts-bound
// store's own copy would duplicate `factsschema/ra` — ~206 KB, which
// ADR-0184 measured and recorded as the follow-up this closes. Binding the
// existing package is strictly better here: it is the same generator over
// the same TableDesc, and it is the package `codec/factswrapper` already
// emits into every keelson wire codec, so a store and a codec decoding the
// same row now share one definition of what its columns are.
//
// Not a parameter because there is no second answer. A facts-bound store
// that emitted its own RA would be duplicating a package it links anyway.
//
// The DML is *not* shared. Its entity-frame control surface is walled by
// the internal/lowlevel import barrier (ADR-0100 SD6), and `factsschema/dml`
// exports that surface for the hand-written facts writers — so binding it
// would drop the wall. That is a decision for ADR-0100, not a default here.
var sharedRA = gen.Scaffold{
	ImportPath: "github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/ra",
	Package:    "ra",
	// factsschema/codegen generates under the bare table name, where this
	// generator's default would be "facts_table".
	Stylable: factsschema.TableName,
	// The package carries the canonical wire encoder too
	// (codegen.GenerateCanonWire), so a store may bind it.
	CanonWire: true,
}

// sharedDML binds the canonical `factsschema/dml` package so facts-bound
// stores do not each emit a ~7,000-line copy under internal/lowlevel.
// Entity-frame control isolation on `factsschema/dml.InEntityFacts` is
// enforced by `gov codelint` rule CS022.
var sharedDML = gen.Scaffold{
	ImportPath: "github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml",
	Package:    "dml",
	Stylable:   factsschema.TableName,
}

// readTableDefault is what a store over the facts table asks for its read
// table when its caller names none: the relation a deployment's setting
// names when the store writes to the facts table itself, and nothing when
// it was pointed at another table (ADR-0402 §SD3). It is set here, for
// stores generated against the facts table, and not in the generator, whose
// other stores own their tables and read what they write.
var readTableDefault = gen.FuncRef{
	ImportPath: "github.com/stergiotis/boxer/public/semistructured/leeway/factsschema",
	Package:    "factsschema",
	Name:       "ReadTableFor",
}

// externallyProvisioned is not an option.
//
// `boxer.facts` is provisioned by `factsstore/chstore`'s SetupTable, which is
// its sole DDL author, so every store generated here is externally
// provisioned by construction: the emitted store carries no EnsureTable, no
// embedded DDLCreate and no DDLTail. A store that cannot run DDL cannot be
// wired up to run it by a later caller who did not read ADR-0184 §SD2, which
// is the point of deciding it here rather than at each call site.
//
// (Until 2026-08-15 the transport also enforced this by accident — the
// ClickHouse HTTP interface rejects multi-statement bodies and EnsureTable
// shipped its script whole. EnsureTable now issues one statement per Exec,
// so the suppression here is the only thing keeping a facts-bound store from
// running DDL, which is why it is decided here.)
//
// The DDL *file* is still written — it is the physical schema the store
// decodes positionally, and whoever does provision the table needs it.
const externallyProvisioned = true

// factsLayout is the table options the emitted DDL states: ddl's, with the
// engine clause the facts table is created with (ADR-0397), so the golden
// says what chstore creates. The clause carries the partition and sorting
// keys, so the generator's own ORDER BY over the envelope roles is left out.
func factsLayout(ddl *clickhouse.TableOptions) (opts *clickhouse.TableOptions) {
	o := clickhouse.TableOptions{}
	if ddl != nil {
		o = *ddl
	}
	o.Engine = factsschema.DefaultEngineClause
	o.OrderBy = []clickhouse.ColumnRef{}
	o.PartitionBy = ""
	return &o
}

// Generate emits the store package against the `boxer.facts` schema.
func (inst Input) Generate() (err error) {
	if len(inst.Ids) == 0 {
		err = eh.Errorf("storegen: empty membership-id snapshot — pass the result of MembershipIds over the vocabulary the components are written against")
		return
	}
	manip, err := factsschema.GetSchemaInManipulator()
	if err != nil {
		err = eh.Errorf("storegen: facts schema: %w", err)
		return
	}
	td, err := manip.BuildTableDesc()
	if err != nil {
		err = eh.Errorf("storegen: build facts table desc: %w", err)
		return
	}
	err = gen.Input{
		PackageName:    inst.PackageName,
		StoreName:      inst.StoreName,
		TableName:      factsschema.TableName,
		Database:       factsschema.DatabaseName,
		Table:          td,
		RowConfig:      factsschema.TableRowConfig,
		ComponentPaths: inst.ComponentPaths,
		OutDir:         inst.OutDir,
		ImportPath:     inst.ImportPath,
		Wrapper:        marshallgen.FixedIdsWrapper{Ids: inst.Ids},
		SharedRA:       &sharedRA,
		SharedDML:      &sharedDML,
		// A store over the facts table reads the relation a deployment
		// names (ADR-0402 §SD3) unless its caller names one.
		ReadTableDefault: &readTableDefault,
		DDL:              factsLayout(inst.DDL),
		CanonWire:        inst.CanonWire,
		Evidence:         inst.Evidence,
		Views:            inst.Views,
		Contributions:    inst.Contributions,
		InsertSettings:   inst.InsertSettings,
		// Not a parameter — see the externallyProvisioned doc.
		ExternallyProvisioned: externallyProvisioned,
		// Not a parameter either: every row of the facts table carries an
		// id minted from the table's stream (ADR-0405 §SD3), so every store
		// over it takes the generator and mints its key.
		KeyStream: true,
	}.Generate()
	if err != nil {
		err = eb.Build().Str("storeName", inst.StoreName).Errorf("storegen: generate store: %w", err)
	}
	return
}
