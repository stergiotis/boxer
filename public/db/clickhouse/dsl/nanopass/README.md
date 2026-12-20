---
type: reference
audience: DSL maintainer
status: draft
---

> **Status: draft — pre-human-review.** Not yet verified against the current documentation standard. Do not cite as authoritative.

# nanopass — ClickHouse SQL Transformations

A Go library for composable SQL→SQL transformations of ClickHouse SELECT statements. Each transformation is a self-contained **pass**: a struct value carrying an `Apply` function plus declared `PassProperties`. Passes compose via combinators that take and return passes; the runner threads a shared [`grammarenv.Environment`](../grammarenv) through the chain so settings, params, and FORMAT are first-class Go values.

The current Pass / Environment design is recorded in [ADR-0006](../../../../../doc/adr/0006-nanopass-environment-and-first-class-pass.md). The substrate (stateless passes on CST + scopes) was decided in [ADR-0002](../../../../../doc/adr/0002-nanopass-discipline.md).

## Architecture

```
SQL string
  → grammarenv.Extract           (split SET prelude → Environment, body)
  → Pass.Apply(env, body) (parse, walk CST, rewrite tokens, emit body)
  → grammarenv.Integrate(body)   (re-emit SET prelude + body)
  → next pass repeats
```

`Pass.Run(sql)` does the full round-trip. `Sequence` shares the env across child passes — they all observe each other's mutations to settings and params. Re-parsing each Apply preserves composability; since passes are frequently handed text an earlier pass returned unchanged, `Parse`, `ParseCanonical` and `Pass.Run`'s `grammarenv.Extract` are memoised by input text ([ADR-0306](../../../../../doc/adr/0306-memoise-parsing-and-extraction-by-text.md)), so a repeat costs a lookup. A memoised `ParseResult` is shared between callers and must be treated as read-only. Whitespace and comments are preserved on the hidden channel (`channel(HIDDEN)`), enabling lossless round-trip fidelity.

`Parse` collects both lexer and parser diagnostics (with `line:column` positions): input that fails to lex is rejected instead of having the offending characters silently dropped from the token stream. Panics inside a pass (e.g. conflicting token edits — the ANTLR rewriter panics at `GetText` for partially overlapping replaces) are recovered at the Pass boundary and returned as errors.

`Parse`/`ParseCanonical` are total over arbitrary input: `CheckInputGuards` rejects inputs that would drive the recursive-descent parser into measured pathological regimes — deep parenthesis nesting (adaptive-prediction cost grows ~quadratically: depth 400 ≈ 20s), deep CASE nesting (stack exhaustion between depth 16k and 64k), oversized payloads, and invalid UTF-8 (the rune-based input stream would silently transcode undecodable bytes to U+FFFD, corrupting string literals on any rewrite). Limits: `MaxInputBytes` (1 MiB), `MaxNestingDepth` (128, quote/comment-aware).

Analytical passes signal "discard my body rewrite" via a comment-shaped marker (see `PassDiscardOutput`). The marker scan is quote-aware — marker text inside string literals or quoted identifiers does not trigger — and discard drops the *body rewrite only*: env mutations persist, so `Run(p) == Run(Sequence(p))` holds for analytical passes.

## Pass — first-class value

```go
type Pass struct {
    Name       string
    Apply      func(*grammarenv.Environment, string) (string, error)
    Properties PassProperties
}

type PassProperties struct {
    Idempotent      bool        // f(f(x)) == f(x) — testable via AssertProperties
    NeedsFixedPoint bool        // runner auto-wraps Apply in a fixpoint loop
    Reads, Writes   EnvRegions  // bitset: Body | SessionSettings | StatementSettings | Params | Format
    Requires        []FormTag   // pre/post-condition hints (documentation in v1)
    Produces        []FormTag
}
```

`Idempotent` and `NeedsFixedPoint` are mutually exclusive — flagged by [`AssertProperties`](#assertproperties-machine-checked-annotations).

## Combinators

```go
func Sequence(name string, ps ...Pass) Pass
func FixedPoint(p Pass, maxIter int) Pass
func Validating(g Grammar, p Pass) Pass
func Conditional(name string, pred func(*grammarenv.Environment) bool, p Pass) Pass
func LiftBodyPass(name string, fn func(string)(string,error), props PassProperties) Pass
```

The runner auto-wraps any pass with `NeedsFixedPoint: true` in `FixedPoint(p, DefaultFixedPointMaxIter)` (128). Pass authors who need a different cap call `FixedPoint(p, n)` explicitly. `Validating(g, p)` runs `p.Apply` then validates the body against grammar `g`; for pre-validation, insert `nanopass.ValidateGrammar1` as a prior step in a `Sequence`.

Property propagation: `Validating` and `Conditional` delegate to the wrapped pass's own fixpoint execution and therefore *clear* `NeedsFixedPoint` on the wrapper (no nested double loop). `FixedPoint` preserves the wrapped properties, clears `NeedsFixedPoint`, and declares `Idempotent` — a converged fixpoint is a fixpoint of itself.

## Environment

[`dsl/env`](../grammarenv) models the execution context surrounding a SELECT.

```go
type Environment struct {
    SessionSettings   map[string]Setting   // from leading `SET k = v;` (non-param)
    StatementSettings map[string]Setting   // read-only view of inline `SETTINGS k=v`
    Params            map[string]Param     // unified view: SET param_x AND {x: T} slots
    Format            string               // read-only view of trailing `FORMAT X`
}
```

`grammarenv.Extract` parses the SET prelude exhaustively: keys with the `param_` prefix or that match a body slot become `Params`; everything else becomes `SessionSettings`. The inline SETTINGS clause and FORMAT clause are populated as **read-only views** — they live in body, and passes that mutate them rewrite the body's CST (which then refreshes the env on the next Extract). `grammarenv.Integrate` re-emits SET-prelude lines only.

## Components

| File | Purpose |
|------|---------|
| `nanopass_pipeline.go` | `Pass`, `PassProperties`, combinators, `Pass.Run`, `Pass.Apply`, validators, discard-marker contract |
| `nanopasstest/` | `nanopasstest.AssertProperties(t, p, corpus)` — corpus-backed contract enforcement, apart so a binary running passes does not link `testing` |
| `nanopass_parse.go` | `Parse` (Grammar1) and `ParseCanonical` (Grammar2), lexer+parser diagnostics |
| `nanopass_walk.go` | `WalkCST`, `FindAll`, `FindFirst` — depth-first CST traversal |
| `nanopass_rewrite.go` | `RewriterI`, `ReplaceNode`, `DeleteNode`, `InsertBefore`, `InsertAfter`, `TrackedRewriter` |
| `nanopass_scope.go` | `BuildScopes`, `FlattenScopes` — lexical scope tree with UNION ALL / CTE / subquery awareness |
| `nanopass_macro.go` | `MacroExpander` — function-call macro expansion with literal arguments |
| `nanopass_identifier.go` | `DecodeIdentifier`, `QuoteIdentifier`, `NormalizeCallName` — identifier spelling codec |
| `nanopass_observation.go` | `Observation`, `SourceRange` (half-open byte ranges), observer hook signature |

## Scope System

`BuildScopes(pr, "defaultDB")` walks the CST and builds a tree of `SelectScope` objects (returns an error for unexpected tree shapes):

- Enumerates all UNION ALL branches, flattening parenthesised nested unions (`UnionMembers` lists every member including the scope itself)
- Resolves table aliases in FROM/JOIN — both `t AS x` and bare `t x` forms
- Tags CTE references vs. real tables (`TableSource.IsCTE`); CTE visibility covers chained CTEs (`WITH a …, b AS (… FROM a)`), `selectStmt`-level WITH clauses in union branches and subqueries, and nested WITH inside CTE bodies
- Captures table functions (`numbers(10) AS n`) as `IsFunction` sources so aliases resolve; their arguments stay opaque
- Links FROM subqueries (`TableSource.Scopes`, one per union branch) and expression subqueries — scalar, IN, and projection/function-argument position — to inner scopes
- Tracks default database for unqualified table resolution (`TableSource.ResolvedDatabase(scope)`)

Names (`Table`, `Database`, `Alias`, `CTEDef.Name`) are stored decoded — quoting and escapes removed — so `FROM "x"` matches `WITH x AS (…)`. Re-encode with `QuoteIdentifier` (or splice original node text) when rewriting.

```go
scopes, err := nanopass.BuildScopes(pr, "production")
if err != nil { … }
for _, scope := range nanopass.FlattenScopes(scopes) { // every scope exactly once
    for _, ts := range scope.Tables {
        db := ts.ResolvedDatabase(scope) // "production" for unqualified, explicit for qualified
    }
}
```

Iterate the full tree with `FlattenScopes` (CTE definitions are shared between union members; `FlattenScopes` and `AllScopes` deduplicate on traversal).

Database resolution matches ClickHouse behavior: each table resolves independently against the connection default, with no ambient database inheritance from sibling tables.

## Included Passes

All passes live in [`passes/`](passes). Properties shown reflect declared `PassProperties` and are corpus-checked by `AssertProperties`.

The local-rewrite `Canonicalize*` passes share an unexported combinator core
(`passes/nanopass_passes_rewrite_core.go`, [ADR-0098](../../../../../doc/adr/0098-nanopass-local-rewrite-combinator-core.md)):
each is a `nodeRule` / `tokenRule` returning replacement text built from original
child spans, while `rewriteNodes` / `rewriteTokens` own the walk, the
skip-subtree + fixpoint contract, and the emit. Passes that need cross-token
state, structural reordering, or a node-conditional token rename
(`CanonicalizeMultiIf`, `CanonicalizeKeywordCase`, `CanonicalizeIdentifiers`,
`RemoveRedundantParens`, `CanonicalizeJoin`) stay hand-written.

### Lexical (token-level)

| Pass | Description | Idempotent |
|------|-------------|-----------|
| `StripComments` | Removes single-line and multi-line comments | Yes |
| `CanonicalizeKeywordCase` | Uppercases SQL keywords; preserves identifier case | Yes |
| `CanonicalizeWhitespace` | Collapses whitespace, preserves single newlines | Yes |
| `CanonicalizeWhitespaceSingleLine` | Collapses all whitespace to single spaces | Yes |
| `CanonicalizeEquals` | Replaces `==` with `=` | Yes |
| `CanonicalizeIdentifiers` | Wraps identifiers in double quotes; param slots (`{name: Type}`) and type expressions stay bare; a setting name — in SETTINGS, in SET, and in the SET prelude, which it reaches through env.SessionSettings — is quoted only when it lexes as a keyword | Yes |

### Structural (scope-aware)

| Pass | Description | Idempotent |
|------|-------------|-----------|
| `QualifyTables(db)` | Adds default database prefix to unqualified tables, skips CTEs | Yes |
| `ExpandColumns(schema, defaultDB)` | Expands `*`, `table.*`, `COLUMNS('regex')` using schema | Yes |
| `WrapColumnsWithDynamic(pattern)` | Wraps matching column names in `COLUMNS('^name$')` | Yes |
| `ResolveColumnNames(resolver, defaultDB, sink)` | Rewrites domain column handles to physical names wherever a column appears (projection, WHERE, GROUP BY, ARRAY JOIN, …); a `:*` handle expands to a column list. The domain policy lives behind the `ColumnResolverI` seam ([ADR-0116](../../../../../doc/adr/0116-play-leeway-column-handle-resolution.md)) | Yes |
| `ExposeSelectionConditions(config)` | Reports which part of a retrieval query's WHERE admitted each row: every condition — a maximal OR-free part of the predicate — becomes a `cond_<n>` column in the projection, and the WHERE is rebuilt from the names. Gated on the [ADR-0117](../../../../../doc/adr/0117-passthrough-table-classifier.md) passthrough classifier — which, rejecting aliases, also rejects this pass's own output, so idempotency needs no guard. Opt-in: it changes the result schema, so it is **not** in the standard pre-execute set. Attributes a row to part of the *query*; it is **not** why-/how-/where-provenance or lineage, which attribute to part of the *data* ([ADR-0121](../../../../../doc/adr/0121-selection-condition-columns.md)) | Yes |

### Expression Canonicalisation

| Pass | Description | Properties |
|------|-------------|-----------|
| `CanonicalizeJoin` | Strictness-before-direction, a bare strictness gets INNER, removes OUTER, comma→CROSS, parenthesises USING | Idempotent |
| `CanonicalizeSugar` | DATE/TIMESTAMP/EXTRACT/SUBSTRING/TRIM → function-call form, and `f(args) FILTER (WHERE c)` → `fIf(args, c)` as the server's parser rewrites it, and `EXISTS (q)` / `exists(q)` → `"exists"((q))`, the call the server holds; sugar nests, outermost first | NeedsFixedPoint |
| `CanonicalizeCasts` | `expr::Type` and `CAST(expr AS Type)` → `CAST(expr, 'Type')` | NeedsFixedPoint |
| `CanonicalizeCaseConditionals` | CASE → `if`/`multiIf`/`caseWithExpression`; leaf-level | NeedsFixedPoint |
| `CanonicalizeMultiIf` | `multiIf(c, r, d)` (3-arg) → `if(c, r, d)` | Idempotent |
| `CanonicalizeTernary` | `cond ? a : b` → `if(cond, a, b)`; leaf-level | NeedsFixedPoint |
| `CanonicalizeConstructors(form)` | tuple/array between literal and function form | NeedsFixedPoint |
| `RemoveRedundantParens` | Removes parentheses unnecessary given operator precedence (grammar ladder: BETWEEN and `?:` bind looser than OR; parens around them and around BETWEEN operands are load-bearing) | Idempotent |

`CanonicalizeFull(maxIter)` returns a `Sequence` of the above in the canonical order, ending in `CanonicalizeKeywordCase` and `CanonicalizeIdentifiers`.

### Query-Level

| Pass | Description | Properties |
|------|-------------|-----------|
| `SetFormat(name)` | Sets, replaces, or removes the FORMAT clause (inserted before a trailing `;`, never into a trailing comment); mirrors into env.Format | Idempotent |
| `RemoveFormat` | `SetFormat("")` | Idempotent |
| `WriteSettings(map)` | Replaces the statement's SETTINGS clause (= the first SELECT's; subquery/CTE/later-branch clauses are out of scope); mirrors into env.StatementSettings | Idempotent |
| `ModifySettings(fn)` | Atomic read-modify-write of SETTINGS | (factory; not idempotent under arbitrary modifier) |

### Param Lifecycle

| Pass | Description | Properties |
|------|-------------|-----------|
| `ExtractLiterals(config)` | Walks body, replaces qualifying literals with `{name: Type}` slots, writes Raw values to `env.Params` | (factory) |
| `InjectParamsAsCTE(prefix, predicate, mapper)` | Selected `env.Params` entries become WITH-clause CTE definitions; their slots become bare references | Idempotent |
| `InjectNamedParamsAsCTE(accept, bareNames...)` / `InjectNamedParamsAsCastCTE(accept, bareNames...)` | A parameter of any name with both a SET value and a `{name: Type}` slot becomes `value AS name` (the cast form: `CAST(value, 'Type') AS name`) on the outermost query's WITH, in name order, and its slots become the name; its SET line is dropped. A column written by the parameter's bare name is refused, since the definition would replace it; list a name in `bareNames` when its bare references mean the parameter. The value text is never parsed, so it may exceed `MaxInputBytes`; a later pass would parse it, so run this one last | Idempotent |
| `PruneUnreferencedParams(prefix)` | Drops `env.Params` entries no longer referenced by body | Idempotent |

### Validation

| Pass | Description |
|------|-------------|
| `nanopass.ValidateGrammar1` | Parses body with Grammar1; returns body unchanged or error |
| `nanopass.ValidateGrammar2` | Parses body with Grammar2 (canonical-only); same |
| `ValidateColumnNames(pattern)` | Checks all column names match a regex; returns body unchanged or `*ColumnNameValidationError` |

### Compile-Time Evaluation

| Component | Description |
|-----------|-------------|
| `MacroExpander` | Expands registered function calls with literal arguments into SQL fragments. Declares `NeedsFixedPoint` (nested macros). A registered macro whose arguments never become literals is an error — macros are not real ClickHouse functions. Name matching is case- and quoting-insensitive. |
| `FunctionEvaluator` | Evaluates registered functions in Go, with recursive nested evaluation, partial evaluation, and `env.Params` slot resolution. Evaluation and serialisation failures fail the pass. |
| `ExprMacroExpander` (`passes/`) | Expands registered calls whose arguments are column expressions — identifiers, slots, arrays, nested calls, lambdas — into `/* NAME BEGIN */ (<expansion>) /* NAME END */`. Each argument reaches the macro function as its source text, parenthesised unless it is an atom; the expansion must be one expression. Declares `NeedsFixedPoint` (outermost call first; calls in arguments and expansions follow). Arity, DISTINCT, parameters, FILTER, OVER and macro-function errors fail the pass with the macro's name. `Mentions(sql)` reports without parsing whether a statement may call a registered macro; it can over-report but not under-report. |

`FunctionEvaluator.Pass()` declares `NeedsFixedPoint: true`. It handles:

- **Full evaluation**: `myAdd(myAdd(1,2), 3)` → `6`
- **Partial evaluation**: `myAdd(a, myAdd(1,2))` → `myAdd(a, 3)`
- **Param resolution**: `{a: UInt64}` slots resolve via `env.Params`. A resolved param contributes its `Value` (unwrapped from `marshalling.ResolvedParamSlot` when `useAny=true`); an unresolved slot makes the outer call non-evaluable, mirroring `marshalling.VerbatimSql` semantics.

## AssertProperties — machine-checked annotations

`nanopasstest.AssertProperties(t, p, corpus)` enforces declared properties against a corpus:

- `Idempotent: true` ⇒ `p.Apply(p.Apply(b)) == p.Apply(b)` byte-for-byte.
- `NeedsFixedPoint: true` ⇒ at least one corpus entry exhibits non-convergence on the second Apply.
- `Idempotent` and `NeedsFixedPoint` not both set.
- A declared property must be *exercised*: if `Apply` fails on every corpus entry the check fails instead of passing vacuously.

The sweep covers factory-built passes too: `MacroExpander.Pass()`, `ExprMacroExpander.Pass()` and `FunctionEvaluator.Pass()` run against corpora containing registered call sites (the evaluator's `NeedsFixedPoint` is justified by the `VerbatimSql` escape hatch — plain nested literal calls fold in a single Apply via recursion), and `ValidateGrammar2` runs against the canonicalised corpus.

`TestAssertProperties` in [`passes_test/`](passes_test/nanopass_passes_assert_properties_test.go) covers every exported pass against the shared `testdata/corpus/`, with a small additional nested-forms corpus for passes that declare `NeedsFixedPoint`.

## Usage Examples

### Pipeline

```go
result, err := nanopass.Sequence("normalize+validate",
    passes.StripComments,
    passes.CanonicalizeKeywordCase,
    passes.RemoveRedundantParens,
    passes.QualifyTables("production"),
    passes.SetFormat("JSON"),
    passes.CanonicalizeWhitespaceSingleLine,
    nanopass.ValidateGrammar1,
).Run(sql)
```

### Macro Expansion

```go
expander := nanopass.NewMacroExpander()
expander.Register("jsonCol", func(args []nanopass.LiteralArg) (string, error) {
    return "JSONExtractString(payload, " + args[0].Value + ")", nil
})

result, err := nanopass.Sequence("expand+validate",
    expander.Pass(),
    nanopass.ValidateGrammar1,
).Run(sql)
```

### Expression Macros

```go
macros := passes.NewExprMacroExpander()
err := macros.Register("MY_UDF_EXACT", 2, 2, func(args []string) (string, error) {
    return "hasAny(" + args[0] + ", " + args[1] + ")", nil
})

if macros.Mentions(sql) {
    sql, err = macros.Pass().Run(sql)
}
// MY_UDF_EXACT(tags, {wanted: Array(String)})
// → /* MY_UDF_EXACT BEGIN */ (hasAny(tags, {wanted: Array(String)})) /* MY_UDF_EXACT END */
```

### Compile-Time Function Evaluation

```go
eval := passes.NewFunctionEvaluator()
eval.RegisterBuiltins() // array(), tuple()
eval.Register("daysInMonth", func(args []any) (any, error) {
    year, month := args[0].(uint64), args[1].(uint64)
    // ... compute ...
    return days, nil
}, true)

result, err := eval.Pass().Run("SELECT daysInMonth(2024, 2)")
// result: "SELECT 29"
```

### Param Lifecycle

```go
// 1) Extract literals; SET param_* lines emitted into env.Params on Run.
result, err := nanopass.Sequence("extract+inject+prune",
    passes.ExtractLiterals(passes.NewExtractLiteralsConfig(0)),
    passes.InjectParamsAsCTE("", nil, nil),
    passes.PruneUnreferencedParams(""),
).Run(sql)
```

### Settings Manipulation

```go
result, err := passes.ModifySettings(func(settings map[string]any) error {
    if v, ok := settings["max_threads"]; ok {
        settings["max_threads"] = v.(int64) * 2
    }
    settings["optimize_read_in_order"] = int64(1)
    return nil
}).Run("SELECT a FROM t SETTINGS max_threads = 4")
```

### Column Expansion with Schema

```go
schema := passes.NewStaticSchemaProvider(map[string][]string{
    "prod.orders": {"id", "amount", "tenant_id", "created"},
    "customers":   {"id", "name", "email"},
})
result, err := passes.ExpandColumns(schema, "prod").Run(
    "SELECT * FROM orders AS o JOIN customers AS c ON o.id = c.id",
)
```

## Analysis Functions

| Function | Package | Returns |
|----------|---------|---------|
| `ExtractTables(pr)` | `analysis` | `[]TableRef` — table references (excluding column qualifiers) |
| `ExtractColumns(pr)` | `analysis` | `[]ColumnRef` — column references with optional table qualifier |
| `ExtractFunctions(pr)` | `analysis` | `[]FunctionRef` — function calls (regular, parametric, window) |

## Test Corpus

Embedded SQL files in `testdata/corpus/` cover SELECT features from simple literals to complex CTEs with window functions, UNION ALL, parametric aggregates, JSON functions, ARRAY JOIN, PREWHERE, SETTINGS with arrays/tuples, and FORMAT clauses — plus the shapes surfaced by the 2026-06 reviews: chained CTEs, parenthesised unions, `selectStmt`-level WITH, bare aliases, projection scalar subqueries, table functions, quoted CTE references, nested WITH, non-ASCII literals, nested sugar/casts, tuple-IN, and precedence-sensitive parens. Loaded via `embed.FS` with `testdata.LoadCorpus()`.

## Benchmarks

`nanopass_test/nanopass_bench_test.go` benchmarks the core: `Parse` (the dominant per-pass cost — a pipeline parses per pass per fixpoint iteration, memoised by text; parse benchmarks turn the memo off, pass and pipeline benchmarks empty it per iteration), `ParseCanonical`, `BuildScopes`/`FlattenScopes`, `WalkCST`/`FindAll`, the rewrite cycle, `Pass.Run` (including the full `CanonicalizeFull` pipeline), `IsDiscardOutput`, `SourceRangeOf`, the identifier codec, and `MacroExpander`; `highlight_test` benchmarks the editor highlighter. Run:

```
go test -bench BenchmarkNanopass -benchmem -run xxx ./public/db/clickhouse/dsl/nanopass_test/
```

## Fuzzing

`nanopass_test/nanopass_fuzz_test.go` carries four targets, seeded from the corpus and run as a regression table in plain `go test`:

- `FuzzParse` — Parse is total (guards, never panics); successful parses reconstruct the input byte-for-byte; scope building terminates without duplicates.
- `FuzzIdentifierCodec` — `QuoteIdentifier`∘`DecodeIdentifier` is identity on arbitrary names.
- `FuzzIsDiscardOutput` — quote-aware marker-scan laws.
- `FuzzCanonicalizeFull` — differential oracle: every Grammar1-parseable input canonicalises to Grammar2-parseable output or fails loudly (never via recovered panic).

```
go test -run xxx -fuzz FuzzParse -fuzztime 60s ./public/db/clickhouse/dsl/nanopass_test/
```

## Test Strategy

Every pass is tested with:

1. **Explicit input/output pairs** — 5–10+ cases covering the transformation
2. **Idempotency / fixpoint** — `AssertProperties` corpus check enforces declared `Idempotent` / `NeedsFixedPoint`
3. **Corpus validity** — every corpus entry produces parseable SQL
4. **UNION ALL / CTEs / subqueries** — transformations apply to all branches; CTE references untouched, CTE bodies transformed
5. **Invalid SQL rejection** — empty strings, whitespace, incomplete statements
6. **Pipeline integration** — composes correctly with other passes

Additional robustness tests: pipeline ordering permutations, scope structure preservation for pure passes, full corpus × all passes cross-product.

## Dependencies

- `github.com/antlr4-go/antlr/v4` — ANTLR4 Go runtime
- `github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1`, `grammar2` — Generated ClickHouse lexer/parser
- `github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv` — Environment package
- `github.com/stergiotis/boxer/public/observability/eh` — Error handling
- `github.com/stretchr/testify` — Test assertions

## Grammar Modifications

The upstream ClickHouse ANTLR4 grammar has these required modifications:

- **Whitespace/comments**: `-> skip` changed to `-> channel(HIDDEN)` for `WHITESPACE`, `SINGLE_LINE_COMMENT`, `MULTI_LINE_COMMENT`. Without this, the `TokenStreamRewriter` cannot preserve original formatting.
- **Setting values**: `settingExpr` extended with `settingValue` rule supporting arrays (`[1,2]`), tuples (`(1,2)`), and function-form constructors (`array(1,2)`, `tuple(1,2)`) alongside scalar literals.
- **Grammar2 `typeName`**: type positions accept the lexer keywords that double as ClickHouse type names (`Array`, `Date`, `Interval`, `Timestamp`, `UUID`) — the shared lexer wins these over `IDENTIFIER`, and Grammar1 admits them via its keyword-tolerant `identifier` rule, so Grammar2 must too or canonicalisation cannot close `{d: Array(UInt8)}` / `CAST(x, 'Date')` into it.
- **`WITH RECURSIVE`** (ClickHouse ≥ 24.4 recursive CTEs): the `RECURSIVE`
  keyword token plus an optional `RECURSIVE?` in both grammars' `ctes` and
  `withClause` rules; Grammar1's `keyword` rule admits it so `recursive`
  stays usable as an identifier. The modifier is semantics, not sugar, so
  canonicalisation keeps it (Grammar2 accepts it) and `ast.Query.Recursive`
  / `ast.Select.Recursive` carry it through ToSQL/CBOR/ToGoCode. In
  `BuildScopes`, a recursive definition is visible inside its own body
  (`CTEDef.Recursive`; the self-entry carries nil `Scopes`, so traversals
  never descend from a body into itself).

- **`EXISTS (query)`**, also written `exists(query)`: a `ColumnExprExists`
  alternative in Grammar1, ahead of the call alternatives, because EXISTS,
  SELECT and FROM are also names and `exists(SELECT * FROM t)` would otherwise
  read as a call on an expression that names no table. Its query is an
  expression-level subquery scope. `CanonicalizeSugar` rewrites it to the
  call `"exists"((query))`, so Grammar2 and the AST see a call.
- **`WITH name AS MATERIALIZED (query)`**: an optional `MATERIALIZED` after
  `AS` in both grammars' `namedQuery`. It is part of the definition, so
  canonicalisation keeps it and `ast.CTE.Materialized` carries it. ClickHouse
  has no `NOT MATERIALIZED`.
- **Several ARRAY JOIN clauses**: `arrayJoinClause*` after the FROM in both
  grammars. Each clause unfolds over the rows of the one before, unlike one
  clause listing all the arrays, so they are kept apart: `AllArrayJoinClause()`
  on the CST, `ast.Select.ArrayJoin` and `MoreArrayJoins` in the AST.

## Known Grammar Limitations

- Param slots with keyword names (`{date: UInt64}`) parse in Grammar1 but not Grammar2 — slot names there are bare `IDENTIFIER` tokens
- `FROM t SELECT a` (FROM-first syntax)
- `WITH (SELECT x) AS name` (scalar subquery CTE)
- `FROM t ARRAY JOIN a AS x JOIN u ON ...` (a JOIN after an ARRAY JOIN)
- `x = ANY (SELECT ...)`, `x = ALL (SELECT ...)` (quantified comparisons)
- `* EXCEPT(col)`, `COLUMNS('...') APPLY(func)`, `REPLACE(...)` (column modifiers)
- Map literals in SET (`SET param = {'key': [1,2]}`)

Grammar1 also *over-accepts* a few shapes that ClickHouse itself rejects (empty quoted identifiers, param-slot **type** expressions that are not real data types, `INTERVAL <expr> <non-unit>`); the converter rejects them at the AST boundary. The full pipeline limitations list lives in [`../EXPLANATION.md`](../EXPLANATION.md#limitations-and-over-acceptance-boundaries).
