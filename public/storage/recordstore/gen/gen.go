// Package gen is the recordstore generator (ADR-0100 SD6): one invocation
// takes a leeway TableDesc, a set of component DTO sources and the
// envelope-role bindings, and emits a complete store package by driving
// the existing leeway generators (dml, ddl/clickhouse, readaccess,
// marshallgen) and then emitting the store glue over their output.
//
// It is driven the repo-idiomatic way: a gen_test.go in the target package
// calls Generate (see recordstore/example).
package gen

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse"
	"github.com/stergiotis/boxer/public/semistructured/leeway/dml"
	"github.com/stergiotis/boxer/public/semistructured/leeway/gocodegen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/marshallgen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/readaccess"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// tableNameRe is the shape TableName must have: a single lowercase word
// (see the Input.TableName doc and the Generate gate).
var tableNameRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Scaffold names a generated scaffolding package the store references
// instead of emitting its own copy.
//
// Stylable is the [naming.StylableName] that package was generated under,
// which is what its class names encode — `facts` yields
// `ReadAccessFacts*`, where this generator's own default (TableName +
// "_table") would yield `ReadAccessFactsTable*`. It is stated rather than
// derived because the two generators are independent: nothing here can
// see the other lane's argument, and a wrong guess emits references that
// do not compile.
type Scaffold struct {
	// ImportPath is the package's import path.
	ImportPath string
	// Package is the qualifier its identifiers carry at the reference
	// site — the package's own name, not an alias.
	Package string
	// Stylable is the table name the package was generated under.
	Stylable string
	// CanonWire says the package also carries the table's canonical wire
	// encoder (ADR-0210), generated under the same Stylable, so a store
	// bound to it may set Input.CanonWire: DrainCanonical and
	// CanonicalItem then call the shared encoder instead of an emitted
	// one (ADR-0327 §SD2).
	CanonWire bool
}

// valid reports the first thing missing, so a half-filled Scaffold fails
// at generation rather than as an unresolved identifier in the output.
func (inst *Scaffold) valid() (err error) {
	switch {
	case inst.ImportPath == "":
		err = eh.Errorf("Scaffold.ImportPath is required")
	case inst.Package == "":
		err = eh.Errorf("Scaffold.Package is required")
	case inst.Stylable == "":
		err = eh.Errorf("Scaffold.Stylable is required — the class names encode it, so it cannot be derived here")
	}
	return
}

// FuncRef names an exported function of another package for the emitted
// store to call.
type FuncRef struct {
	// ImportPath is the function's package.
	ImportPath string
	// Package is the qualifier the call carries — the package's own name,
	// not an alias.
	Package string
	// Name is the function's name.
	Name string
}

var goIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (inst *FuncRef) valid() (err error) {
	switch {
	case inst.ImportPath == "":
		err = eh.Errorf("FuncRef.ImportPath is required")
	case !goIdentRe.MatchString(inst.Package):
		err = eh.Errorf("FuncRef.Package must be the package's name, a Go identifier")
	case !goIdentRe.MatchString(inst.Name):
		err = eh.Errorf("FuncRef.Name must be a Go identifier")
	}
	return
}

// Roles binds the ADR-0100 SD2 envelope roles by leeway column name (as
// authored in the TableDesc), overriding the positional defaults — the
// leading EntityId column as Key, the first EntityTimestamp as Order, the
// first u8 EntityLifecycle as Lifecycle. Each field overrides only its own
// role; an empty field keeps that role's positional default, so the zero
// value is exactly the positional binding.
//
// Validation happens at generation time: a named column must exist among
// the schema's plain columns, fit the role's type gate, and no two roles
// may bind one column. The derived DDL defaults follow the declaration —
// ORDER BY binds to the declared Key and Order.
type Roles struct {
	// Key names the point-lookup key column: an EntityId plain column
	// deriving to uint64 or string.
	Key string
	// Order names the version / replay-order column: an EntityTimestamp
	// column on the z64 timestamp lane, or any envelope plain column
	// deriving to uint64 (e.g. a consumer's sequential EntityId). Under a
	// u64 Order the store's verb signatures carry uint64 — Begin, Delete,
	// Ingest<Kind>, Replay (with recordstore.ReplayOptsU64), the cache's
	// MarkStaleIfOlder — the entity field is Ord, and the generated range
	// SQL compares plain integers. The SD2 contract is unchanged: Order
	// values must stay strictly monotonic per key, the caller's
	// obligation, which for tagged id streams means a single writer
	// stream per key per table (cross-tag numeric order follows code bit
	// patterns and carries no meaning — ADR-0106).
	Order string
	// Lifecycle names the state-view marker column: a u8 EntityLifecycle
	// plain column.
	Lifecycle string
	// Revision names a secondary order under Order, so (Key, Order) is
	// one identity that later rows supersede in place: a plain envelope
	// column deriving to uint32 that no other role binds. It stays a
	// pass-through envelope field, so a writer sets it through Begin's
	// envelope. When bound, the DDL orders by (Key, Order, Revision) and
	// every read collapses the rows of one (Key, Order) to its highest
	// revision in SQL — Scan<Kind>, ScanLive<Kind>, Latest, Replay and the
	// cache fetch — so a superseding row is one insert and no read sees
	// both. Commits invalidate attached cache views instead of writing
	// through, since the views' version gate is the Order alone and a
	// revision at the same Order would read as equal there.
	Revision string
}

// Input parameterizes one store generation.
type Input struct {
	// PackageName is the Go package the emitted files declare.
	PackageName string
	// StoreName is the exported name prefix (e.g. "Device" yields
	// DeviceStore, DeviceEntity, DeviceEntityBuilder).
	StoreName string
	// TableName is the ClickHouse table (and naming.StylableName base for
	// the generated DML/RA classes, suffixed "_table"). It must be a
	// single lowercase word ([a-z][a-z0-9]*) — the store emitter derives
	// the generated class names from it — and must agree with the
	// TableDesc's own name when that is set.
	TableName string
	// Database optionally qualifies every generated table reference as
	// "<Database>.<TableName>": the composed CREATE TABLE and every
	// runtime statement (SELECT/INSERT/DESCRIBE, and the ALTER on the
	// drift path) — all of which route through the emitted <Store>TableName
	// const. It must be a single lowercase word ([a-z][a-z0-9]*), like
	// TableName. Empty (the default) leaves references unqualified, so the
	// store binds whatever database the executor connects to. When set, the
	// emitted DDL prepends "CREATE DATABASE IF NOT EXISTS <Database>;" so
	// EnsureTable provisions the database before the qualified table,
	// matching its CREATE TABLE IF NOT EXISTS self-provisioning posture.
	Database string
	// Table is the physical schema. Its plain columns form the envelope;
	// the ADR-0100 roles are bound by PlainItemTypeE: EntityId → Key,
	// EntityTimestamp → Order, EntityLifecycle → Lifecycle (state view) —
	// unless Roles names the columns explicitly.
	Table common.TableDesc
	// Roles optionally binds the envelope roles by column name, for a
	// schema whose role columns positional binding cannot elect — several
	// same-typed columns, or an Order that is not the timestamp lane. The
	// zero value keeps the positional defaults (ADR-0100 SD2).
	Roles Roles
	// RowConfig is the leeway table-row configuration.
	RowConfig common.TableRowConfigE
	// ComponentPaths are the lw:-tagged DTO sources, one kind per file.
	ComponentPaths []string
	// OutDir receives the emitted files.
	OutDir string
	// ImportPath is the generated package's own import path (e.g.
	// "github.com/stergiotis/boxer/public/storage/recordstore/internal/example");
	// the store file imports the internal/lowlevel scaffolding through
	// it. Required unless Flat.
	ImportPath string
	// Flat keeps every emitted file in one package directory — the
	// pre-Update layout. The default (false) places the DML and RA
	// scaffolding in internal/lowlevel beneath OutDir, so the generated
	// package's public surface stays the store family (ADR-0100 Update
	// 2026-07-04).
	Flat bool
	// SharedRA binds read-access scaffolding that already exists instead
	// of emitting a copy. nil (the default) emits it as usual.
	//
	// The RA classes are a function of the table alone — TableDesc and
	// RowConfig — so every store over one table generates the same ones.
	// That is free when the store owns its table, and pure duplication
	// when it does not: a store over `boxer.facts` re-emits ~206 KB the
	// tree already carries in `factsschema/ra` (ADR-0184, Consequences).
	//
	// Only RA is shareable this way. The DML builder carries the
	// entity-frame control surface a store owns (ADR-0100 SD6), and the
	// wall around it *is* the internal/lowlevel import barrier — see
	// [Input.privateControl]. RA has no control surface, so binding an
	// existing package costs nothing but the reference.
	SharedRA *Scaffold
	// SharedDML binds DML scaffolding that already exists instead of emitting
	// a copy under internal/lowlevel. nil (the default) emits it as usual.
	//
	// Binding a shared DML package (such as `factsschema/dml`) removes ~7,000
	// lines of duplicated per-store DML code; entity-frame control isolation
	// is enforced by the `gov codelint` CS022 AST rule rather than per-store
	// unexported lowlevel copies.
	SharedDML *Scaffold
	// ReadTableDefault names a function the emitted constructor asks for
	// the read table when the store's configuration names none. nil (the
	// default) emits no call, and the store is byte-identical to one
	// generated before the field existed.
	//
	// It is for a table whose read relation is a deployment's setting
	// rather than a caller's knowledge — the facts table (ADR-0402 §SD3),
	// for which storegen sets it. A store over any other table does not
	// get it, which is why this is an input and not something the emitter
	// decides from a table's name.
	//
	// The function has the signature
	// func(table string) (readTable string, err error). It receives the
	// table the store writes to — the configured override or the baked
	// name — and returns the relation to read, or "" to read the written
	// table. An error panics at construction, as a malformed table
	// reference does. An explicit ReadTable in the store's configuration
	// is never overridden.
	ReadTableDefault *FuncRef
	// FullCodecs emits the complete exported marshallgen codec per kind
	// (SoA <Kind>Columns, BuildEntities, FillFromArrow) as keelson and
	// the anchor demos consume it. The default (false) emits the trimmed
	// store-support codec — AddSections and ReadRow with unexported
	// names — because nothing else is consumed by or safe around a
	// store: BuildEntities on Raw() would drive entity frames past the
	// store's bookkeeping (ADR-0100 Update 2026-07-04).
	FullCodecs bool
	// Wrapper selects the marshallgen membership-id storage for the
	// emitted per-component codecs — and thereby the ids baked into the
	// store's Scan filter literals and the <Store>MembershipIds map,
	// which all resolve from this one source so they cannot disagree. It
	// must implement marshallgen.MembershipIdSourceI. nil defaults to
	// marshallgen.NoOpWrapper{} (package-local declaration-order ids,
	// byte-identical to the pre-seam output), under which components must
	// bind disjoint sections. A wrapper reporting globally-unique ids
	// (marshallgen.FixedIdsWrapper over a registry snapshot) relaxes that
	// gate to id-level disjointness, so components may share sections
	// (ADR-0100 SD6 as corrected 2026-08-10; ADR-0105 D2).
	Wrapper marshallgen.WrapperEmitterI
	// ExternallyProvisioned states that something other than this store
	// creates the table — a migration tool, a DBA, a view or a table the
	// store may only read and append to. The emitted store then carries no
	// way to run DDL: no EnsureTable method, no embedded DDLCreate string,
	// and no DDLTail config field (which exists only as EnsureTable's raw
	// suffix, so leaving it would be config that silently does nothing).
	// The <table>_ddl_clickhouse.out.sql file is still written — it is the
	// physical schema the store decodes positionally, and whoever does
	// provision the table needs it. VerifySchema is still emitted and
	// matters more here: nothing in the store guarantees the live table's
	// shape, so run it at startup.
	ExternallyProvisioned bool

	// TombstoneView emits the state view (Delete / GetLive and the cache
	// twins) for a schema WITHOUT a u8 EntityLifecycle role, driven
	// entirely by the tombstone pair the store's constructor then
	// requires (<Store>StoreConfig.TombstoneDetect / TombstoneWrite).
	// Refused on a schema that binds the role — its state view exists
	// already, with the u8 marker as the pair's default binding.
	TombstoneView bool

	// Cas makes the table a compare-and-set table (ADR-0223 §SD3, through
	// rowcas): its rows are rewritten in place by a guarded lightweight
	// update instead of superseded by a newer row. The DDL carries the
	// block-position settings, EnsureTable applies them to a table that
	// exists already, and the store gains UpdateIf plus, per component,
	// the value-column constants and the typed set and guard helpers.
	// Every component must be rewritable in place — plain scalar fields,
	// one per section, on a static low-cardinality membership, sections
	// unshared — or generation refuses (unless CasModePlain is set). The
	// table then lives under rowcas's conditions, which the store's doc
	// states: no heavyweight mutation ever, an immutable key, no
	// async_insert on the claim path, one server.
	Cas bool

	// CasModePlain opts a Cas store into direct plain-column compare-and-set
	// updates instead of single-element tagged-array sections. Requires
	// Cas: true. Every non-Key plain scalar column with a supported SQL
	// literal rendering receives direct <Store>Col<Field>, <Store>Set<Field>,
	// and <Store>Guard<Field> helpers (emitting `col = lit` without `[1]` or
	// array-wrapping overhead), plus <Store>PlainSets over pass-through
	// envelope fields. Existing tagged-mode Cas stores keep CasModePlain: false.
	CasModePlain bool

	// InsertSettings are the settings every insert of the store carries
	// (ADR-0309 §SD4: async_insert = 0 on journal inserts). Flush sends
	// them, with the insert's deduplication token, through an executor that
	// implements recordstore.InsertSettingsI — every in-tree executor does —
	// and falls back to a plain insert otherwise, logging once per store
	// that the settings and the token were not sent. A Cas table always inserts with
	// async_insert = 0, whatever this says: async_insert never sits on the
	// claim path (rowcas).
	InsertSettings recordstore.InsertSettings

	// KeyStream mints the Key from a tagged id stream (ADR-0319 §SD2): the
	// store's config gains Keys, an identifier.IdGeneratorI — typically a
	// rowalloc sequence leasing blocks from the deployment's one server —
	// and the store gains MintKey and MintKeyFor, which hands the generator
	// the row's natural key: a keyed generator then resolves an entity's
	// rows to one Key. The Key must derive to uint64; a string Key is
	// refused at generation.
	KeyStream bool

	// CanonWire emits the table's canonical wire encoder (ADR-0210) beside
	// the read-access scaffolding, and gives the store DrainCanonical,
	// which encodes the rows buffered since the last Flush as canonical
	// wire items instead of inserting them, and CanonicalItem, the item of
	// one entity as the store would write it. A store opened for nothing
	// else needs no executor: it is how a writer computes the canonical
	// item of a row it has not stored (ADR-0325 §SD2). The encoder reads
	// the read-access classes by name, so under SharedRA the bound package
	// must carry one (Scaffold.CanonWire; ADR-0327 §SD2).
	CanonWire bool

	// Contributions gives the builder StartContribution and one
	// Contribute<Section> per tagged section: attributes the caller writes
	// itself through the raw section, into the same deferred frame the
	// components write into, so a hand-written attribute can share a
	// section with a component on one entity (ADR-0183 D4's buffer). The
	// section types live in internal/lowlevel, so the methods are for code
	// in the generated package. An entity with a contribution is not
	// mirrored into cache views. The narrow seam before the generator owns
	// such attributes itself (plan002 B6).
	Contributions bool

	// DDL overrides the table-level clauses (ADR-0102 seam). nil derives
	// the defaults: CREATE TABLE IF NOT EXISTS, ENGINE MergeTree(),
	// ORDER BY (Key[, Order]) resolved to physical names, and the
	// low-cardinality settings. When set, non-zero fields override their
	// derived counterparts and Indexes are taken as given; the runtime
	// DDLTail remains a raw suffix on top of whatever is composed here.
	DDL *clickhouse.TableOptions

	// Evidence is the evidence profile (ADR-0327 §SD2): the
	// chain, the written-by component and the vault, emitted into the
	// store's package as components and a store of its own and taken
	// through the component pipeline with the hand-written ones. nil opts
	// into nothing.
	Evidence *Evidence

	// Views declares optional flat current-state SQL views (and optional
	// ReplacingMergeTree materialized projection tables + MATERIALIZED VIEWs)
	// emitted alongside the store as <Store>View<Kind>SQL constants and
	// <Store>ViewsDDL().
	Views []ViewSpec

	// passthroughCols emits a <Store>Col<Field> constant per pass-through
	// envelope column beside ColKey and ColOrder. Set by the vault store's
	// generation, whose component column the ledger's wrapper predicates
	// on; every store could carry them, and would on its next
	// regeneration, which is why it is not yet a public option.
	passthroughCols bool
}

// Generate emits the store package: <table>_ddl_clickhouse.out.sql, one
// <kind>.out.go per component and <store>_store.out.go into OutDir, plus
// the <table>_dml.out.go / <table>_ra.out.go scaffolding — into
// internal/lowlevel by default, or beside the rest with Flat.
func (inst Input) Generate() (err error) {
	if inst.PackageName == "" || inst.StoreName == "" || inst.TableName == "" || inst.OutDir == "" {
		err = eh.Errorf("PackageName, StoreName, TableName and OutDir are required")
		return
	}
	if !inst.Flat && inst.ImportPath == "" && (inst.SharedDML == nil || inst.SharedRA == nil) {
		err = eh.Errorf("ImportPath is required for the internal/lowlevel layout (set Flat for the single-package layout)")
		return
	}
	if inst.SharedRA != nil {
		err = inst.SharedRA.valid()
		if err != nil {
			err = eh.Errorf("SharedRA: %w", err)
			return
		}
	}
	if inst.SharedDML != nil {
		err = inst.SharedDML.valid()
		if err != nil {
			err = eh.Errorf("SharedDML: %w", err)
			return
		}
	}
	if inst.CasModePlain && !inst.Cas {
		err = eh.Errorf("CasModePlain requires Cas: true")
		return
	}
	if inst.ReadTableDefault != nil {
		err = inst.ReadTableDefault.valid()
		if err != nil {
			err = eh.Errorf("ReadTableDefault: %w", err)
			return
		}
	}
	if err = inst.vaultPreconditions(); err != nil {
		return
	}
	if err = inst.sealPreconditions(); err != nil {
		return
	}
	// The store emitter derives the DML/RA class names by capitalizing
	// TableName's first letter; a multi-word name would disagree with the
	// generators' own style conversion and emit non-compiling references.
	if !tableNameRe.MatchString(inst.TableName) {
		err = eb.Build().Str("tableName", inst.TableName).Errorf("TableName must be a single lowercase word ([a-z][a-z0-9]*) — the store emitter derives the generated class names from it")
		return
	}
	if n := string(inst.Table.DictionaryEntry.Name); n != "" && n != inst.TableName {
		err = eb.Build().Str("tableName", inst.TableName).Str("descName", n).Errorf("Input.TableName and the TableDesc's own name disagree — the emitted DDL and SQL use TableName; align the two")
		return
	}
	// The database name is emitted unquoted into the qualified reference
	// (and into CREATE DATABASE), so it carries the same simple-identifier
	// constraint as TableName.
	if inst.Database != "" && !tableNameRe.MatchString(inst.Database) {
		err = eb.Build().Str("database", inst.Database).Errorf("Database must be a single lowercase word ([a-z][a-z0-9]*) — it is emitted unquoted into the qualified table reference")
		return
	}
	conv, err := ddl.NewHumanReadableNamingConvention(":")
	if err != nil {
		err = eh.Errorf("naming convention: %w", err)
		return
	}
	// A chained store digests its rows' canonical items (ADR-0325 §SD2).
	if inst.evidenceChain() {
		inst.CanonWire = true
	}
	tableStylable := naming.MustBeValidStylableName(inst.TableName + "_table")

	// 1. DML (the Arrow write target) — emitted unless the caller bound an
	// existing shared DML package.
	var code []byte
	if inst.SharedDML == nil {
		dmlDriver := dml.NewGoCodeGeneratorDriver(conv, clickhouse.NewTechnologySpecificCodeGenerator())
		if inst.privateControl() {
			// Wall the builder's frame control so an external holder of Raw()
			// cannot drive it (ADR-0100 SD6). Off under Flat/FullCodecs.
			dmlDriver.EmitControlPrivate()
		}
		namer := gocodegen.NewMultiTablePerPackageGoClassNamer()
		code, _, err = dmlDriver.GenerateGoClasses(inst.scaffoldPkg(), tableStylable, inst.Table, inst.RowConfig, namer)
		if err != nil {
			err = eh.Errorf("generate dml: %w", err)
			return
		}
		err = inst.write(inst.scaffoldFile(inst.TableName+"_dml.out.go"), code)
		if err != nil {
			return
		}
	}

	// 2. The table IR — shared by the DDL composition (step 6) and the
	// store emission.
	ir := common.NewIntermediateTableRepresentation()
	err = ir.LoadFromTable(&inst.Table, clickhouse.NewTechnologySpecificCodeGenerator())
	if err != nil {
		err = eh.Errorf("load table IR: %w", err)
		return
	}

	// 3. RA (the read-access classes decode drives) — emitted unless the
	// caller bound an existing package.
	if inst.SharedRA == nil {
		raDriver := readaccess.NewGoCodeGeneratorDriver(conv, clickhouse.NewTechnologySpecificCodeGenerator(), true)
		code, _, err = raDriver.GenerateGoClasses(inst.scaffoldPkg(), tableStylable, inst.Table, inst.RowConfig, gocodegen.NewMultiTablePerPackageGoClassNamer())
		if err != nil {
			err = eh.Errorf("generate ra: %w", err)
			return
		}
		err = inst.write(inst.scaffoldFile(inst.TableName+"_ra.out.go"), code)
		if err != nil {
			return
		}
	}

	// 3b. The canonical wire encoder over the read-access classes: emitted
	// beside the store's own, or bound from the shared package when that
	// package carries it (Scaffold.CanonWire).
	if inst.CanonWire && inst.SharedRA != nil && !inst.SharedRA.CanonWire {
		err = eh.Errorf("CanonWire needs a canonical wire encoder over the read-access classes; SharedRA binds a package that carries none (set Scaffold.CanonWire once it does)")
		return
	}
	if inst.CanonWire && inst.SharedRA == nil {
		cwSrc, wellFormed, cwErr := canonwire.NewGoCodeGeneratorDriver(conv, clickhouse.NewTechnologySpecificCodeGenerator()).EncoderOnly().
			GenerateGoClasses(inst.scaffoldPkg(), tableStylable, inst.Table, inst.RowConfig, gocodegen.NewMultiTablePerPackageGoClassNamer())
		if cwErr != nil {
			err = eh.Errorf("generate canonwire: %w", cwErr)
			return
		}
		if !wellFormed {
			err = eh.Errorf("generate canonwire: the emitted source is not well-formed")
			return
		}
		err = inst.write(inst.scaffoldFile(inst.TableName+"_canonwire.out.go"), cwSrc)
		if err != nil {
			return
		}
	}

	// 4. Per-component marshallgen codecs (Columns, BuildEntities,
	// AddSections, FillFromArrow), emitted under the configured
	// membership-id wrapper. The store bakes membership ids into its Scan
	// filter SQL and cross-check map, so the wrapper must state them at
	// generation time.
	wrapper := inst.wrapper()
	if _, ok := wrapper.(marshallgen.MembershipIdSourceI); !ok && len(inst.ComponentPaths) > 0 {
		err = eb.Build().Type("wrapper", wrapper).Errorf("Wrapper does not provide generation-time membership ids (marshallgen.MembershipIdSourceI) — the store bakes ids into its Scan filter SQL and the <Store>MembershipIds map")
		return
	}
	// The evidence profile's own components, emitted and then taken as the
	// hand-written ones are (ADR-0327 §SD2).
	if inst.evidenceOn() {
		var emitted []string
		if emitted, err = inst.emitEvidenceDTOs(); err != nil {
			return
		}
		inst.ComponentPaths = append(append([]string(nil), inst.ComponentPaths...), emitted...)
	}
	plans := make([]*mappingplan.Plan, 0, len(inst.ComponentPaths))
	for _, in := range inst.ComponentPaths {
		out := codecFileName(in)
		var plan *mappingplan.Plan
		plan, err = marshallgen.ParsePlan(in)
		if err != nil {
			err = eb.Build().Str("componentPath", in).Errorf("parse component: %w", err)
			return
		}
		reconcileU8ArrayCanonical(plan, &inst.Table)
		mode := marshallgen.EmitModeStoreSupport
		if inst.FullCodecs {
			mode = marshallgen.EmitModeCodec
		}
		var rendered []byte
		// The codec declares the store's package: a component defined in
		// another package is taken through a type alias in this one.
		rendered, err = marshallgen.EmitPlan(plan, wrapper, marshallgen.EmitOpts{Mode: mode, Package: inst.PackageName})
		if err != nil {
			err = eb.Build().Str("componentPath", in).Errorf("emit component codec: %w", err)
			return
		}
		err = inst.write(out, rendered)
		if err != nil {
			return
		}
		plans = append(plans, plan)
	}

	// 5. The store glue over everything above. Runs before the DDL
	// composition so the role gates (duplicate roles, unsupported shapes)
	// report their domain-level errors rather than a downstream
	// column-reference failure.
	var vaultPlans []*mappingplan.Plan
	if inst.evidenceVault() {
		if vaultPlans, err = inst.parseVaultPlans(); err != nil {
			return
		}
	}
	storeCode, vocab, err := inst.emitStore(ir, conv, plans, vaultPlans)
	if err != nil {
		err = eh.Errorf("emit store: %w", err)
		return
	}
	err = inst.write(strings.ToLower(inst.StoreName)+"_store.out.go", storeCode)
	if err != nil {
		return
	}

	// 6. DDL — the complete CREATE TABLE through the ADR-0102 table-clause
	// seam: derived clause defaults (roles → ORDER BY, resolved to
	// physical names) merged with Input.DDL overrides.
	ddlSql, err := clickhouse.ComposeCreateTable(inst.qualifiedTableName(), ir, inst.RowConfig, conv, withDedupWindow(inst.tableOptions()))
	if err != nil {
		err = eh.Errorf("generate ddl: %w", err)
		return
	}
	if inst.Database != "" {
		// Provision the database ahead of the qualified CREATE TABLE so
		// EnsureTable succeeds against a fresh server. The file is a
		// two-statement script; the emitted EnsureTable splits it
		// (recordstore.ProvisioningStatements) and issues one statement
		// per Exec, which the HTTP executor requires.
		ddlSql = "CREATE DATABASE IF NOT EXISTS " + inst.Database + ";\n\n" + ddlSql
	}
	// 6b. The column list, read back out of the composed DDL, for the
	// schema check and the reconciler (ADR-0387).
	cols, err := recordstore.ParseCreateTableColumns(ddlSql)
	if err != nil {
		err = eh.Errorf("read the composed DDL's columns: %w", err)
		return
	}
	// The stamp names the schema that created the table; it goes on a
	// line of its own after every other clause.
	stamp := recordstore.TableStamp{Kind: inst.TableName, Columns: recordstore.ColumnsDigest(cols),
		Naming: recordstore.LeewayNamingVersion, Vocab: recordstore.VocabDigest(vocab)}.String()
	ddlSql = strings.TrimRight(ddlSql, " \t\n;") + recordstore.CommentClause(stamp)
	err = inst.write(inst.TableName+"_ddl_clickhouse.out.sql", []byte(ddlSql))
	if err != nil {
		return
	}
	schemaCode, err := inst.emitSchema(cols, stamp)
	if err != nil {
		return
	}
	err = inst.write(strings.ToLower(inst.StoreName)+"_schema.out.go", schemaCode)
	if err != nil || !inst.evidenceVault() {
		return
	}
	// 7. The vault store beside the ledger (ADR-0327 §SD4).
	err = inst.generateVault()
	return
}

// tableOptions merges the derived clause defaults with Input.DDL:
// non-zero override fields win, Indexes are taken as given. The defaults
// bind ORDER BY to the envelope roles — Key leading (the point-lookup
// guidance), Order second when the schema has one. Both are addressed by
// column name, so a composite id (several EntityId columns, the rest
// pass-through) leaves the ORDER BY unambiguous; the Key is the declared
// Roles.Key or the leading EntityId column, matching enumeratePlain's
// binding (Generate runs the store emission — and thereby the role
// validation — before composing the DDL, so the names are resolved here
// only after they are known to exist).
func (inst Input) tableOptions() (opts clickhouse.TableOptions) {
	opts = clickhouse.TableOptions{
		Mode:     clickhouse.CreateModeIfNotExists,
		Engine:   "MergeTree()",
		Settings: []string{"allow_suspicious_low_cardinality_types=1"},
	}
	if inst.Cas {
		// rowcas.TableSettingsTail, as settings: the block-position columns
		// a lightweight update needs.
		opts.Settings = append(opts.Settings, "enable_block_number_column=1", "enable_block_offset_column=1")
	}
	keyName, hasKey := firstPlainName(inst.Table, common.PlainItemTypeEntityId)
	if inst.Roles.Key != "" {
		keyName, hasKey = naming.StylableName(inst.Roles.Key), true
	}
	if hasKey {
		opts.OrderBy = []clickhouse.ColumnRef{{Plain: keyName}}
		orderName, hasOrder := firstPlainName(inst.Table, common.PlainItemTypeEntityTimestamp)
		if inst.Roles.Order != "" {
			orderName, hasOrder = naming.StylableName(inst.Roles.Order), true
		}
		if hasOrder {
			opts.OrderBy = append(opts.OrderBy, clickhouse.ColumnRef{Plain: orderName})
			if inst.Roles.Revision != "" {
				opts.OrderBy = append(opts.OrderBy, clickhouse.ColumnRef{Plain: naming.StylableName(inst.Roles.Revision)})
			}
		}
	}
	if inst.DDL == nil {
		return
	}
	o := *inst.DDL
	if o.Mode != clickhouse.CreateModePlain {
		opts.Mode = o.Mode
	}
	if o.Engine != "" {
		opts.Engine = o.Engine
	}
	if o.OrderBy != nil {
		opts.OrderBy = o.OrderBy
	}
	if o.PartitionBy != "" {
		opts.PartitionBy = o.PartitionBy
	}
	if o.PartitionByRef != nil {
		opts.PartitionByRef = o.PartitionByRef
	}
	if o.PartitionByFunc != "" {
		opts.PartitionByFunc = o.PartitionByFunc
	}
	if o.TTL != "" {
		opts.TTL = o.TTL
	}
	if o.Settings != nil {
		opts.Settings = o.Settings
	}
	if o.Tail != "" {
		opts.Tail = o.Tail
	}
	opts.Indexes = o.Indexes
	opts.SkipIndexes = o.SkipIndexes
	return
}

// withDedupWindow adds the non-replicated deduplication window to a
// plain MergeTree-family table that does not set one, so the token a
// retried insert carries is honoured (ADR-0387). Replicated engines keep
// their own window; other engines have none.
func withDedupWindow(opts clickhouse.TableOptions) clickhouse.TableOptions {
	engine := strings.TrimSpace(opts.Engine)
	if i := strings.IndexByte(engine, '('); i >= 0 {
		engine = engine[:i]
	}
	if !recordstore.IsPlainMergeTree(engine) {
		return opts
	}
	for _, s := range opts.Settings {
		if strings.Contains(s, recordstore.DedupWindowSetting) {
			return opts
		}
	}
	opts.Settings = append(slices.Clip(opts.Settings), recordstore.DedupWindowSetting+"="+strconv.Itoa(recordstore.DedupWindowBlocks))
	return opts
}

// insertSettings is the settings the store bakes: InsertSettings, with
// async_insert forced off on a Cas table.
func (inst Input) insertSettings() (s recordstore.InsertSettings) {
	s = inst.InsertSettings
	if inst.Cas {
		s.AsyncInsert = recordstore.ToggleOff
	}
	return
}

// toggleLiteral is a ToggleE as the Go expression naming it.
func toggleLiteral(t recordstore.ToggleE) string {
	switch t {
	case recordstore.ToggleOn:
		return "recordstore.ToggleOn"
	case recordstore.ToggleOff:
		return "recordstore.ToggleOff"
	}
	return "recordstore.ToggleUnset"
}

// firstPlainName returns the leeway name of the first plain column carrying
// item type it — the leading EntityId is the Key, the EntityTimestamp the
// Order.
func firstPlainName(t common.TableDesc, it common.PlainItemTypeE) (name naming.StylableName, ok bool) {
	for _, c := range t.PlainColumns {
		if c.ItemType == it {
			return c.Name, true
		}
	}
	return "", false
}

// qualifiedTableName is the table reference the generated SQL uses: the
// bare TableName, or "<Database>.<TableName>" when a Database is set. It
// feeds both the composed CREATE TABLE and the <Store>TableName const that
// every runtime statement routes through, so a single value qualifies the
// whole generated surface.
func (inst Input) qualifiedTableName() string {
	if inst.Database == "" {
		return inst.TableName
	}
	return inst.Database + "." + inst.TableName
}

// wrapper resolves the configured membership-id wrapper, defaulting to
// the package-local declaration-order NoOpWrapper.
func (inst Input) wrapper() marshallgen.WrapperEmitterI {
	if inst.Wrapper == nil {
		return marshallgen.NoOpWrapper{}
	}
	return inst.Wrapper
}

// scaffoldPkg is the package the DML/RA scaffolding declares: the
// consumer package itself in the Flat layout, "lowlevel" otherwise.
func (inst Input) scaffoldPkg() string {
	if inst.Flat {
		return inst.PackageName
	}
	return "lowlevel"
}

// scaffoldFile places a scaffolding file: beside the store in the Flat
// layout, under internal/lowlevel otherwise.
func (inst Input) scaffoldFile(name string) string {
	if inst.Flat {
		return name
	}
	return filepath.Join("internal", "lowlevel", name)
}

func (inst Input) write(name string, data []byte) (err error) {
	path := filepath.Join(inst.OutDir, name)
	err = os.MkdirAll(filepath.Dir(path), 0755)
	if err != nil {
		err = eb.Build().Str("path", path).Errorf("create directory: %w", err)
		return
	}
	err = os.WriteFile(path, data, 0644)
	if err != nil {
		err = eb.Build().Str("path", path).Errorf("write: %w", err)
	}
	return
}

// reconcileU8ArrayCanonical resolves the Go `[]byte` == `[]uint8` ambiguity
// against the bound TableDesc (Q10.3): when a non-Option, non-unit DTO field
// has no explicit `,ct=` override and classified to the scalar blob `y`, but
// its target section column in tbl has canonical type `u8h` (e.g. `u8Array`),
// promote the field's canonical to `u8h` so `[]uint8` fields targeting
// `u8Array` work without requiring `,ct=u8h`.
func reconcileU8ArrayCanonical(plan *mappingplan.Plan, tbl *common.TableDesc) {
	if plan == nil || tbl == nil {
		return
	}
	u8h := canonicaltypes.MachineNumericTypeAstNode{
		BaseType:       canonicaltypes.BaseTypeMachineNumericUnsigned,
		Width:          8,
		ScalarModifier: canonicaltypes.ScalarModifierHomogenousArray,
	}
	for i := range plan.Fields {
		f := &plan.Fields[i]
		if f.IsConst || f.IsOption || f.Flags.Unit || f.Flags.CanonicalType != "" || f.Canonical == nil {
			continue
		}
		st, isStr := f.Canonical.(canonicaltypes.StringAstNode)
		if !isStr || st.BaseType != canonicaltypes.BaseTypeStringBytes ||
			st.WidthModifier != canonicaltypes.WidthModifierNone ||
			st.ScalarModifier != canonicaltypes.ScalarModifierNone {
			continue
		}
		colName := f.LWColumn
		if colName == "" {
			colName = "value"
		}
		if sectionColumnCanonical(tbl, f.LWSection, colName) == u8h.String() {
			f.Canonical = u8h
		}
	}
}

func sectionColumnCanonical(tbl *common.TableDesc, section, col string) string {
	for _, sec := range tbl.TaggedValuesSections {
		if sec.Name.String() != section {
			continue
		}
		for _, c := range sec.Columns {
			if c.Name.String() == col && c.CanonicalType != nil {
				return c.CanonicalType.String()
			}
		}
	}
	return ""
}
