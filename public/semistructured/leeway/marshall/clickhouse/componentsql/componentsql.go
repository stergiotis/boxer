// Package componentsql publishes the ADR-0066 read-back artefacts a component
// definition generates, and the registry a SQL-authoring surface looks them up
// in (ADR-0189).
//
// The artefacts are produced by
// [github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/readback]
// and baked into a generated record store. Until this package existed the
// store kept only the Filter, unexported, so the predicate a component
// definition produces was reachable only by copying it out of generated code.
//
// This package holds no leeway or storage dependency of its own: it is the
// leaf both a generated store and a nanopass pass can import.
//
// # The one property a caller must know
//
// [Artefacts.Projection] alone is **not** the exact read. It locates an
// attribute with indexOf, so under a membership carried by more than one
// attribute it silently returns the first; [Artefacts.Validator] is what
// rejects that row and [Artefacts.Filter] is the form carrying both
// (ADR-0066's 2026-07-27 Update). A caller embedding Projection without
// Filter gets first-match semantics, not conformance — a wrong answer that
// looks like a right one. ADR-0189 §SD4 is why the expansion pass injects the
// Filter rather than trusting each author to remember this.
package componentsql

import (
	"maps"
	"sort"
	"sync"

	"github.com/stergiotis/boxer/public/db/clickhouse/chtype"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// FieldExpr describes one projected field of a component kind: its Go field
// name, ClickHouse SQL type, extraction expression over the physical columns,
// and whether the projected type is Nullable.
type FieldExpr struct {
	GoField  string
	SQLType  string
	Expr     string
	Nullable bool
}

// Artefacts are the ClickHouse read-back fragments generated for one component
// kind. Each is a SQL expression over the bound table's physical columns, with
// membership ids baked as literals at generation time.
type Artefacts struct {
	// Presence is a necessary-but-not-sufficient prefilter: no false
	// negatives, and the only index-eligible part. Its has/hasAll terms are
	// what ClickHouse prunes granules for through a bloom-filter skip index,
	// which it never does for Validator's countEqual — so Presence earns its
	// keep only in a WHERE clause, never wrapped in an expression.
	Presence string
	// Validator is the exact conformance check: semantically complete on its
	// own and index-blind, so embedding it without Presence forces a scan.
	Validator string
	// Filter is Presence AND Validator — the form to embed in WHERE, and the
	// one that is both exact and prunable. It uses ClickHouse built-ins only
	// (has / hasAll / countEqual), so it needs no UDF installed.
	Filter string
	// Projection is a CAST to a named Tuple extracting every field, so a
	// caller addresses slots by their Go field name. Unlike Filter it
	// references the leeway read-back helper UDFs, so it needs them installed.
	// See the package doc for why it must not travel without Filter.
	Projection string
	// Fields carries the structured per-field expressions and ClickHouse types
	// behind Projection so flat view builders and Elements() do not have to
	// re-parse the CAST string literal. Optional for legacy callers.
	Fields []FieldExpr
}

// Equal reports whether two Artefacts describe the exact same component read
// surface.
func (inst Artefacts) Equal(other Artefacts) bool {
	if inst.Presence != other.Presence ||
		inst.Validator != other.Validator ||
		inst.Filter != other.Filter ||
		inst.Projection != other.Projection ||
		len(inst.Fields) != len(other.Fields) {
		return false
	}
	for i := range inst.Fields {
		if inst.Fields[i] != other.Fields[i] {
			return false
		}
	}
	return true
}

// Set is one generated store's published artefacts: every component kind it
// carries, over the one table it binds.
type Set struct {
	// Store names the publishing store, for diagnostics — it is what a
	// collision message points at.
	Store string
	// Table is the database-qualified table the artefacts' column references
	// resolve against. The column names are unqualified, so a consumer must
	// bind them to this table itself (ADR-0189 §SD6).
	Table string
	// Kinds maps the component's Go type name to its artefacts.
	Kinds map[string]Artefacts
}

// Binding is what a lookup answers: one kind's artefacts and the table they
// read.
type Binding struct {
	Artefacts
	Kind  string
	Store string
	Table string
}

// Registry resolves a component kind to its artefacts. Hosts populate it
// explicitly at their wiring site rather than by package init: a registry
// filled by init has a link-set-dependent extent, and an authoring surface
// that silently knows about fewer kinds in one binary than another is worse
// than one line of wiring (ADR-0189 §SD7).
type Registry struct {
	mu    sync.RWMutex
	kinds map[string]Binding
}

// Default is the registry a host registers into unless it is building its own.
var Default = NewRegistry()

// NewRegistry returns an empty registry.
func NewRegistry() (inst *Registry) {
	inst = &Registry{kinds: make(map[string]Binding)}
	return
}

// Register adds every kind in set.
//
// A kind already registered is refused rather than overwritten, and the error
// names both publishers: two stores whose component types collide would
// otherwise make a query's meaning depend on wiring order. The refusal is the
// same posture ADR-0121's condition pass takes on a name collision.
//
// One exception: a kind already registered over the same table with the same
// artefacts is taken as registered. That is a component several stores bind
// — the shared origin every writer of `boxer.facts` carries (ADR-0330 §SD3)
// — and a query naming it means the same thing whichever store published
// it, so there is no wiring order to depend on.
//
// Registration is all-or-nothing: a set carrying one bad kind adds none of
// them, so a failed Register leaves the registry as it was.
func (inst *Registry) Register(set Set) (err error) {
	if set.Table == "" {
		err = eb.Build().Str("store", set.Store).Errorf("componentsql: set has no table")
		return
	}
	if len(set.Kinds) == 0 {
		err = eb.Build().Str("store", set.Store).Str("table", set.Table).
			Errorf("componentsql: set carries no kinds")
		return
	}

	staged := make(map[string]Binding, len(set.Kinds))
	for _, kind := range sortedKeys(set.Kinds) {
		a := set.Kinds[kind]
		if a.Filter == "" || a.Projection == "" {
			err = eb.Build().Str("store", set.Store).Str("kind", kind).
				Errorf("componentsql: kind has no filter or no projection; a set that cannot answer is worse than an absent one")
			return
		}
		inst.mu.RLock()
		prev, dup := inst.kinds[kind]
		inst.mu.RUnlock()
		if dup && sameBinding(prev, set.Table, a) {
			if len(prev.Artefacts.Fields) == 0 && len(a.Fields) > 0 {
				upgraded := prev
				upgraded.Artefacts.Fields = a.Fields
				staged[kind] = upgraded
			}
			continue
		}
		if dup {
			err = eb.Build().Str("kind", kind).Str("store", set.Store).
				Str("alreadyRegisteredBy", prev.Store).Str("table", prev.Table).
				Errorf("componentsql: two stores publish the same component kind; a query naming it would resolve by wiring order")
			return
		}
		staged[kind] = Binding{Artefacts: a, Kind: kind, Store: set.Store, Table: set.Table}
	}

	inst.mu.Lock()
	defer inst.mu.Unlock()
	// Re-check under the write lock: the staging pass read with RLock, so a
	// concurrent Register could have claimed a kind in between.
	for kind, b := range staged {
		if prev, dup := inst.kinds[kind]; dup && !sameBinding(prev, b.Table, b.Artefacts) {
			err = eb.Build().Str("kind", kind).Str("store", set.Store).
				Str("alreadyRegisteredBy", prev.Store).
				Errorf("componentsql: two stores publish the same component kind")
			return
		}
	}
	maps.Copy(inst.kinds, staged)
	return
}

// sameBinding reports whether prev reads table with artefacts a: the same
// component published twice rather than two components under one name.
// When one registration carries structured Fields and the other does not (e.g.
// across staggered store regeneration), matching SQL fragments still count as
// the same binding.
func sameBinding(prev Binding, table string, a Artefacts) bool {
	if prev.Table != table ||
		prev.Artefacts.Presence != a.Presence ||
		prev.Artefacts.Validator != a.Validator ||
		prev.Artefacts.Filter != a.Filter ||
		prev.Artefacts.Projection != a.Projection {
		return false
	}
	if len(prev.Artefacts.Fields) == 0 || len(a.Fields) == 0 {
		return true
	}
	return prev.Artefacts.Equal(a)
}

// MustRegister is Register for a wiring site that cannot proceed without it.
func (inst *Registry) MustRegister(set Set) {
	err := inst.Register(set)
	if err != nil {
		panic(err)
	}
}

// Lookup resolves a component kind. ok is false for a kind no registered store
// publishes — which a caller should report as an error naming the kind, never
// expand to nothing.
func (inst *Registry) Lookup(kind string) (b Binding, ok bool) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	b, ok = inst.kinds[kind]
	return
}

// Kinds returns every registered kind, sorted — for diagnostics, for the
// vocabulary panel, and so a "no such kind" message can list the alternatives.
func (inst *Registry) Kinds() (kinds []string) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	kinds = make([]string, 0, len(inst.kinds))
	for kind := range inst.kinds {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return
}

// Reset empties the registry. For tests and for a host rebuilding its wiring;
// a served registry is written once at startup.
func (inst *Registry) Reset() {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.kinds = make(map[string]Binding)
}

// Register adds set to [Default].
func Register(set Set) error { return Default.Register(set) }

// Lookup resolves kind in [Default].
func Lookup(kind string) (Binding, bool) { return Default.Lookup(kind) }

func sortedKeys(m map[string]Artefacts) (keys []string) {
	keys = make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return
}

// ProjectionType returns the named Tuple type [Artefacts.Projection] casts to.
// When [Artefacts.Fields] is populated, it constructs the Tuple directly from
// structured field metadata; otherwise it falls back to parsing the CAST's
// trailing string literal.
func (inst Artefacts) ProjectionType() (t chtype.Type, err error) {
	if len(inst.Fields) > 0 {
		args := make([]chtype.Arg, len(inst.Fields))
		for i, f := range inst.Fields {
			ft, perr := chtype.Parse(f.SQLType)
			if perr != nil {
				err = eb.Build().Str("field", f.GoField).Str("sqlType", f.SQLType).Errorf("field SQLType does not parse: %w", perr)
				return
			}
			args[i] = chtype.Arg{Name: f.GoField, Type: &ft}
		}
		t = chtype.Type{Name: "Tuple", Args: args}
		return
	}
	body, ok := lastStringLiteral(inst.Projection)
	if !ok {
		err = eb.Build().Errorf("projection carries no string literal to read the slot list from")
		return
	}
	t, err = chtype.Parse(chtype.Unescape(body))
	if err != nil {
		err = eb.Build().Errorf("projection's cast type does not parse: %w", err)
		return
	}
	return
}

// Elements are the component's slots — Go field name and ClickHouse type, in
// the order the Projection's tuple builds them.
//
// When [Artefacts.Fields] is populated, each element is built directly from it
// without scraping the CAST string literal.
func (inst Artefacts) Elements() (elems []chtype.Arg, err error) {
	t, err := inst.ProjectionType()
	if err != nil {
		return
	}
	elems, ok := t.Elements()
	if !ok {
		err = eb.Build().Str("type", t.String()).
			Errorf("projection casts to something other than a Tuple with named elements")
		return
	}
	return
}

// lastStringLiteral returns the body — quotes excluded, escapes untouched — of
// the last complete single-quoted literal in s.
//
// It steps over double-quoted identifiers, which is what the physical column
// names the Projection references are spelled as, so a quote inside one cannot
// open a literal.
func lastStringLiteral(s string) (body string, ok bool) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' {
					i++
				}
				i++
			}
		case '\'':
			start := i + 1
			i++
			for i < len(s) {
				if s[i] == '\\' {
					i += 2
					continue
				}
				if s[i] == '\'' {
					if i+1 < len(s) && s[i+1] == '\'' {
						i += 2
						continue
					}
					break
				}
				i++
			}
			if i < len(s) {
				body = s[start:i]
				ok = true
			}
		}
	}
	return
}
