// Package grammarenv models the Chez-Scheme-style environment that surrounds a
// ClickHouse SELECT statement. An Environment holds settings, parameters, and
// the FORMAT clause as Go values — anything a pass might want to manipulate
// without round-tripping through SQL text.
//
// Decision and scope: see ADR-0006 (doc/adr/0006-nanopass-environment-and-first-class-pass.md).
//
// v1 scope. [Extract] handles the leading `SET key = value;` prelude — comments
// included, see [Environment.PreludeComments] — (split into session settings vs.
// params via the `param_` name prefix) and populates
// [Param].Type by scanning `{name: Type}` slots in the body. The inline
// `... SETTINGS k=v` clause and the `... FORMAT FormatName` clause are not
// stripped from the body in v1 — passes that operate on them continue to
// rewrite the body's CST. SessionSettings and Params round-trip cleanly;
// StatementSettings and Format are read-only views populated by [Extract]
// (or mirrored by passes) and are not re-emitted by [Environment.Integrate].
package grammarenv

import "maps"

// Environment holds the SETTINGS / params / FORMAT context of a SELECT.
//
// Maps are nil-safe to read but must be allocated before write. [NewEnvironment]
// returns a zero-value Environment with all maps allocated.
type Environment struct {
	// SessionSettings hold values from leading `SET key = value;` lines whose
	// key does NOT start with `param_`.
	SessionSettings map[string]Setting

	// StatementSettings hold values from inline `... SETTINGS k=v` clauses.
	// Read-only view populated by [Extract] (or mirrored by settings passes).
	StatementSettings map[string]Setting

	// Params hold the unified view of named parameters: from `SET param_x = ...;`
	// lines and from `{x: Type}` slot occurrences in the body.
	Params map[string]Param

	// Format holds the value of a `FORMAT FormatName` clause. "" if absent.
	// Read-only view populated by [Extract] (or mirrored by format passes).
	Format string

	// PreludeComments holds the comments [Extract] found in the prelude
	// region, verbatim, each followed by a newline. Empty when there were
	// none.
	//
	// It exists so the prelude can span comments without eating them. The
	// prelude is rebuilt from this Environment rather than carried as text,
	// so a comment that leaves the body has to be kept somewhere or it is
	// deleted on the next [Environment.Integrate] — silently, and precisely
	// on the `-- play: …` directive lines that sit above a prelude.
	// See ADR-0006's 2026-08-15 Update.
	PreludeComments string
}

// Setting represents a single SETTINGS-style key/value pair.
type Setting struct {
	Name string
	// Raw is the verbatim SQL text of the value (e.g. `5`, `'foo'`, `[1,2]`).
	Raw string
	// Value is the Go-typed value when known; nil if the value has not been
	// (or cannot yet be) deserialised.
	Value any
}

// Param represents a named parameter under the unified Params view.
//
// Resolution states:
//   - Both Raw and Type populated → resolved; Value holds the deserialised value.
//   - Only Type populated (slot exists, no SET) → unresolved.
//   - Only Raw populated (SET exists, no slot) → resolved-without-slot-type;
//     Value remains nil until a consumer requests deserialisation against an
//     explicit type.
//   - Neither → not in the env.
type Param struct {
	Name string
	// Type is the ClickHouse type from a `{name: Type}` slot occurrence in the
	// body. Empty if no slot was seen.
	Type string
	// Raw is the verbatim SQL text from `SET param_name = <here>`. Empty if no
	// SET was seen.
	Raw string
	// Value is the deserialised Go value when both Raw and Type are populated;
	// nil otherwise.
	Value any
}

// NewEnvironment returns a fresh Environment with all maps allocated.
func NewEnvironment() *Environment {
	return &Environment{
		SessionSettings:   make(map[string]Setting, 4),
		StatementSettings: make(map[string]Setting, 4),
		Params:            make(map[string]Param, 8),
	}
}

// Clone returns an Environment whose maps are copies of e's, so that writes to
// the clone's maps do not reach e. Setting.Value and Param.Value are copied as
// interface values, not deep-copied — [Extract] leaves them nil.
func (e *Environment) Clone() *Environment {
	c := *e
	c.SessionSettings = maps.Clone(e.SessionSettings)
	c.StatementSettings = maps.Clone(e.StatementSettings)
	c.Params = maps.Clone(e.Params)
	return &c
}

// LookupParam looks up a bound parameter value by its slot name. It checks
// e.Params[name] first and falls back to e.Params[ParamPrefix+name] so both
// `SET x = ...` (matching a slot `{x: T}`) and ClickHouse's `SET param_x = ...`
// resolve through one contract. Returns the matching Param, its map key in
// e.Params, and true when an entry with non-empty Raw is found.
func (e *Environment) LookupParam(name string) (param Param, key string, found bool) {
	if e == nil || name == "" {
		return
	}
	if p, ok := e.Params[name]; ok && p.Raw != "" {
		return p, name, true
	}
	prefixed := ParamPrefix + name
	if p, ok := e.Params[prefixed]; ok && p.Raw != "" {
		return p, prefixed, true
	}
	return
}

// IsResolved reports whether the param has both a slot type and a SET value.
func (p Param) IsResolved() bool {
	return p.Type != "" && p.Raw != ""
}

// IsUnresolved reports whether the param is referenced from the body (slot
// type known) but has no SET value bound to it.
func (p Param) IsUnresolved() bool {
	return p.Type != "" && p.Raw == ""
}
