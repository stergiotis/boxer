---
type: adr
status: accepted
date: 2026-05-13
reviewed-by: "p@stergiotis"
reviewed-date: 2026-05-13
---

# ADR-0009: Environment variable registry under `public/config/env`

## Context

A survey of the boxer codebase finds **24 distinct environment variables read across 9 packages**, through **three different mechanisms**:

- **CLI flag framework** (urfave/cli/v2 `EnvVars`): 13 `BOXER_*` vars declared in per-package flag struct files (`public/observability/logging/flags.go`, `public/observability/tracing/flightrecorder.go`, `public/dev/debugger.go`, `public/docgen/docflags.go`).
- **Direct `os.Getenv` / `os.LookupEnv`**: 11 vars, including credentials (`GEMINI_API_KEY`), system vars consumed for path shortening (`GOPATH`, `HOME`), and the ClickHouse test integration (`CLICKHOUSE_USER`, `CLICKHOUSE_PASSWORD`, `CLICKHOUSE_DATABASE`, `CLICKHOUSE_ENDPOINT`, lowercase `clickhouse` for the binary path).
- **`os.Environ` manipulation**: `GOWORK` in two test setups.

The fragmentation has produced concrete defects already visible in the survey:

- A lowercase env var name (`clickhouse` in `lw_ddl_clickhouse_testutils.go:11`) when every other declared name is uppercase.
- A naming typo: `BOXER_LOG_MODULE_INFO_IN_START` versus the four sibling `..._ON_START` flags.
- Inconsistent default-declaration patterns (`Value`, `DefaultText`, inline post-`Getenv` fallback, file fallback, test-skip).
- No discoverability surface: no `.env.example`, no markdown index, no runtime introspection. The only documentation is the inline `Usage` strings on `cli.Flag` declarations, which only cover the 13 `BOXER_*` vars.

Two additional pressures push beyond "tidy what's there":

- **Cross-project sharing.** A downstream consumer (not in this repo) also reads `CLICKHOUSE_USER` / `CLICKHOUSE_PASSWORD` / `CLICKHOUSE_ENDPOINT`, plus its own private credential/parameter var family. A third consumer of boxer (also not in this repo) consumes `public/config` and would benefit from the same registry. Whatever boxer adopts has to work as a stable, shared API surface, not a boxer-internal helper.
- **Coexistence with the Configer pattern.** `public/config/config.go` defines `Configer` (`ToCliFlags(nameTransf, envVarNameTransf)`, `FromContext(...)`, `Validate(...)`) and `NameTransformFunc`. Configer is actively used by a downstream consumer for flag-name composition (composing a client config under a prefix name-transform). It is **not** used to declare env vars — across both projects, no Configer impl populates `EnvVars` on its `cli.Flag`. The `envVarNameTransf` parameter is held for the unnamed third consumer.

The question is how to introduce env-var declaration as a first-class concern without disturbing Configer, without forcing a rewrite of the `BOXER_*` flag struct files, and while extending naturally to downstream consumers.

## Design space (QOC)

**Question.** How should environment variable declarations in boxer (and consumers of `public/config`) be unified so that (a) every read is discoverable from a central registry, (b) defaults, types, descriptions, and sensitivity are declared in one place per variable, (c) the existing `Configer` flag-composition pattern is unaffected, and (d) downstream consumers (not in this repo) participate in the same registry without coordination?

**Options.**

- **O1** — Status quo: `os.Getenv` + `cli.Flag.EnvVars` literals + ad-hoc `os.LookupEnv`. No registry.
- **O2** — Manual markdown index in `doc/env-vars.md` plus a CI grep test that fails when undocumented `os.Getenv` calls appear. No code change to reads.
- **O3** — Struct-tag decoding (Kelsey Hightower `envconfig` / `koanf` style): each subsystem declares a struct with `env:"X"` and `default:"…"` tags; a library walks the struct and populates fields.
- **O4** — Multi-source config object (Viper-style): env vars are one layer behind a unified configuration object that also pulls from CLI, file, and remote sources.
- **O5** — Registry + typed declarative globals (Tailscale `envknob`, CockroachDB `pkg/util/envutil` lineage): each variable is declared once as a package-level `var X = env.NewString(env.Spec{...})`; the act of declaration registers it; reads happen through `X.Get()`; CLI flags are derived via `X.AsCliFlag()`. *(chosen)*
- **O6** — Registry + functional accessor (`env.String("X", "default", "desc")` at the read site, no named value): terser than O5 but provides no value to pass around.

**Criteria.**

- **C1 — Discoverability:** can the full set of env vars boxer (and linked consumers) read be enumerated at runtime and rendered as documentation?
- **C2 — Single read path:** do all env reads go through one typed API, so type parsing, defaults, and caching live in one place?
- **C3 — Cross-project participation:** does a downstream consumer (not in this repo) get its declarations into the same registry without coordination?
- **C4 — Configer coexistence:** does the option leave the existing `Configer` flag-composition pattern intact, including the `envVarNameTransf` parameter that the unnamed third consumer relies on?
- **C5 — Per-spec metadata:** can each variable carry type, default, description, category, sensitivity (for redaction), and origin (which module declared it)?
- **C6 — Lint enforceability:** can a CI test prevent new stray `os.Getenv` / `os.LookupEnv` calls outside the registry?
- **C7 — Migration cost:** how disruptive across boxer + its downstream consumers?
- **C8 — API stability for downstreams:** does the API have a small enough surface that downstream projects can depend on it long-term?

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 | O5 | O6 |
|----|----|----|----|----|----|----|
| C1 | −− | +  | +  | ++ | ++ | ++ |
| C2 | −− | −− | +  | ++ | ++ | ++ |
| C3 | −  | −  | +  | +  | ++ | ++ |
| C4 | ++ | ++ | +  | −− | ++ | ++ |
| C5 | −− | −  | +  | ++ | ++ | +  |
| C6 | −− | +  | −  | −  | ++ | ++ |
| C7 | ++ | ++ | −  | −− | −  | −  |
| C8 | n/a | +  | +  | −  | ++ | +  |

O5 dominates O6 on C5 (the `*StringVar` value carries metadata that the bare accessor can't expose) and C8 (a named value is a stable target for downstreams to consume; an accessor name is a function-call site that can't be passed around). O5 dominates O3 on C2/C6 because struct-tag decoding leaves the read site implicit and grep-unfriendly, which weakens lint enforcement. O4 is rejected on C4/C7: Viper-style multi-source config replaces, rather than coexists with, urfave/cli + Configer.

## Decision

We introduce **`public/config/env`** as a typed env-var registry. Each variable is declared as a package-level `var X = env.New*(env.Spec{...})` in the package that owns it; declaration registers the spec globally; reads go through `X.Get()` / `X.Lookup()`; CLI flags are constructed by `X.AsCliFlag()`. `ConfigerI` is left unchanged. A lint test bans `os.Getenv` / `os.LookupEnv` outside an allowlist from day one.

The decision has six parts.

### 1. Package layout

```
public/config/
├── config.go        // existing Configer interface — unchanged
└── env/
    ├── env.go       // Spec, registry, base Var, AsCliFlag
    ├── string.go    // *StringVar
    ├── bool.go      // *BoolVar
    ├── int.go       // *IntVar
    ├── duration.go  // *DurationVar
    ├── path.go      // *PathVar (FS paths; allows ~ expansion)
    └── doc_gen.go   // go:generate target → doc/env-vars.md
```

### 2. Spec and constructors

```go
package env

type CategoryE string
const (
    CategoryObservability    CategoryE = "observability"
    CategoryDev              CategoryE = "dev"
    CategoryDocgen           CategoryE = "docgen"
    CategoryLLM              CategoryE = "llm"
    CategoryDatabase         CategoryE = "database"
    CategorySystem           CategoryE = "system"            // HOME, GOPATH, GOWORK
    CategoryTestIntegration  CategoryE = "test-integration"  // CLICKHOUSE_*
)

type Spec struct {
    Name        string    // canonical, fully-qualified env var name; immutable
    Default     string    // string form; type-specific parsing happens in the var
    Description string
    Category    CategoryE
    Sensitive   bool      // redact from runtime dumps and generated docs
    CliFlagName string    // if non-empty, AsCliFlag() emits a cli.Flag with this name
    // Origin and Type are filled at registration time, not by the caller:
    Origin      Origin
    Type        TypeE     // string|bool|int64|duration|path; set by NewXxx
}

type TypeE string
const (
    TypeString   TypeE = "string"
    TypeBool     TypeE = "bool"
    TypeInt64    TypeE = "int64"
    TypeDuration TypeE = "duration"
    TypePath     TypeE = "path"
)

type Origin struct {
    Module string  // e.g. "github.com/stergiotis/boxer"
    Package string // e.g. "github.com/stergiotis/boxer/public/observability/logging"
}

func NewString(s Spec) *StringVar
func NewBool(s Spec) *BoolVar
func NewInt(s Spec) *IntVar
func NewDuration(s Spec) *DurationVar
func NewPath(s Spec) *PathVar
```

`Origin` is auto-derived at registration via `runtime.Caller(2)` and `runtime.FuncForPC`, then mapped to module + package path. Callers do not set it. Rationale: no coordination needed when a new project (boxer or a downstream consumer) adopts the package; the registry can answer "which module declared this var?" without per-spec annotation.

### 3. Var API

```go
func (v *StringVar) Get() string                       // cached after first read
func (v *StringVar) Lookup() (val string, set bool)    // set=true iff env var is non-empty
func (v *StringVar) Spec() Spec                        // for inspection/docs
func (v *StringVar) AsCliFlag(opts ...FlagOption) cli.Flag

// Test helper:
func (v *StringVar) SetForTest(t testing.TB, value string) // uses t.Setenv + cache reset on t.Cleanup
```

`AsCliFlag` constructs a `cli.StringFlag` with `Name = spec.CliFlagName`, `EnvVars = []string{spec.Name}`, `Value = spec.Default`, `Usage = spec.Description`. The flag's `Action` writes the parsed value back through the var's cache, so `X.Get()` reflects the post-flag-parsed value uniformly regardless of whether the user supplied the flag, the env var, or relied on the default.

`FlagOption` exists to support the Configer composition path:

```go
type FlagOption func(*flagOptions)
func WithCliFlagName(name string) FlagOption
```

A `Configer` impl that wants to attach the existing name-transform pattern calls:

<!-- boxer:lint disable=DL013 reason="the original API, kept as decided; the Updates entry of 2026-11-20 names its successor in envcli" -->
```go
spec.AsCliFlag(env.WithCliFlagName(nameTransf(spec.CliFlagName)))
```

The Spec's `Name` (env var side) is **canonical and not transformable**. This is consistent with current practice: no Configer impl in any consumer sets `EnvVars`, so freezing the env name introduces no regression. `envVarNameTransf` on `Configer.ToCliFlags` stays in the interface for the unnamed third consumer; the env package simply ignores it.

### 4. Registry introspection

```go
func All() []Spec                          // every spec registered process-wide
func ByCategory(c CategoryE) []Spec
func ByOrigin(modulePath string) []Spec    // e.g. boxer's specs vs a downstream consumer's
func ByPrefix(prefix string) []Spec        // e.g. ByPrefix("BOXER_")
```

Surfaces:

- **`boxer env list` subcommand** — table output filterable by `--category`, `--origin`, `--prefix`. Respects `Sensitive` by displaying `<redacted>` for the current value.
- **`go generate ./public/config/env/...`** — emits `doc/env-vars.md`. Same redaction rules.

### 5. Lint enforcement from day one

Direct env-var access (`os.Getenv` / `os.LookupEnv` / `os.Environ` / `syscall.Getenv`) outside `public/config/env` is flagged at error severity by **codelint CS011** (see ADR-0011). The check is part of `scripts/ci/lint.sh`; a regression sets rc=1 and fails CI.

Downstream consumers (not in this repo) can adopt the same rule in their own modules; boxer cannot enforce against external ones.

### 6. Migration scope

**In scope for an initial migration PR**:

- Move the 13 `BOXER_*` cli.Flag declarations to spec-derived form. Fix `BOXER_LOG_MODULE_INFO_IN_START` → `BOXER_LOG_MODULE_INFO_ON_START` in passing.
- Migrate the 11 direct `os.Getenv` / `os.LookupEnv` call sites. Fix the lowercase `clickhouse` to a properly-named `BOXER_CLICKHOUSE_BINARY_PATH` (or similar) in passing.
- Register the system vars (`HOME`, `GOPATH`, `GOWORK`) with `CategorySystem`. Reads of these go through `env.Home.Get()` etc., even though the *defaults* are owned by the OS.
- `GEMINI_API_KEY` registers with `Sensitive: true`. The existing `LoadGeminiApiKey` composite stays: it reads through the spec and the `~/.config/gemini/api_key` file fallback.

**Out of scope for the initial PR**:

- Migrating downstream consumers. That's a follow-up coordinated with their owners, once the boxer-side API has been exercised.
- Migrating Configer impls to use spec-derived flags. They currently expose zero env vars, so there is no pressure.

## Alternatives

- **O1 (status quo).** Rejected: the fragmentation is what the survey was prompted to address.
- **O2 (manual markdown + CI grep).** Rejected: cheap but inevitable drift, no read-path unification, no type/default centralization.
- **O3 (struct-tag decoding).** Rejected on C2/C6: reads via reflection-populated struct fields are grep-unfriendly, weakening lint enforcement, and duplicate the Configer struct-field pattern without adding value.
- **O4 (Viper-style multi-source).** Rejected on C4/C7: replaces rather than coexists with the existing CLI + Configer machinery, and brings file-source / remote-source mechanisms boxer does not currently need.
- **O6 (functional accessor).** Rejected on C5/C8: the lack of a named value to pass around removes the cleanest path for `AsCliFlag` composition and weakens the downstream API surface.

## Consequences

### Positive

- All env-var reads become enumerable at runtime via the registry; documentation is generated, not maintained by hand.
- Type parsing, default handling, and caching live in one place — three latent defects identified in the survey (lowercase `clickhouse`, `IN_START` typo, mixed default-declaration patterns) are fixed mechanically during migration and prevented going forward.
- Downstream consumers (not in this repo) opt in by importing `public/config/env` and using `env.New*` for their own variables; their specs join the same registry automatically. `CLICKHOUSE_*` becomes a single shared spec instead of duplicated string literals.
- `Configer` is unaffected. The `envVarNameTransf` parameter that the third consumer depends on stays in the interface.
- Day-one lint catches future drift before it lands.

### Negative

- Every existing `os.Getenv` / `os.LookupEnv` site must migrate. The boxer-internal count is small (~13 read sites across 24 specs), but the change touches packages that don't otherwise change often.
- `Origin` auto-derivation uses `runtime.Caller` + `runtime.FuncForPC` at registration time. This is mildly reflective and ties registration to Go's runtime symbol tables. The alternative (explicit `Origin` per Spec) was rejected because it requires every adopting project to remember to set it.
- The registry is a **process-global singleton**. Binaries that link both boxer and a downstream consumer share one registry. This is the intended outcome (single `CLICKHOUSE_USER` spec across both), but it means specs cannot be locally scoped, and a misregistration in one module is visible to all.
- `AsCliFlag`'s write-back into the var's cache via `Action` introduces a small piece of mutable global state per spec. Reads after CLI parsing return the parsed value; reads before parsing return env-or-default. Documented; not problematic in single-binary CLI use, but worth noting if the package is ever used outside a CLI process.

### Neutral

- The package is process-global by design; this is captured under "Negative" only because of the visibility implication, not because it's avoidable.
- System vars (`HOME`, `GOPATH`, `GOWORK`) appear in the registry alongside boxer-owned vars. The `Category: CategorySystem` field makes the distinction explicit for documentation rendering and filtering.
- Sensitive vars (e.g. `GEMINI_API_KEY`) are redacted in dumps and generated docs but otherwise behave identically. Test helpers respect redaction.

## Status

Accepted 2026-05-13.

Status lifecycle: `Proposed → Accepted → (Deprecated | Superseded by ADR-XXXX)`.
ADRs are append-only; supersession is recorded, not deleted.

## Updates

- **2026-05-17 — M1/M2 shipped; scaffold signature refinements
  during implementation.** Implementation
  revealed five design gaps; this entry records them in one place
  rather than threading rationale through three more commit messages.

  1. **Per-type `WithXxxAction` options (added).** §3 specified
     `FlagOption` as a single type but did not anticipate
     Action-bearing flags whose cache write-back must run *after* a
     caller-supplied validator. Six flags in the boxer migration
     (`logLevel`, `logFormat`, `flightRecorder`,
     `flightRecorderOutputFile`, `waitForDebugger`, `markdownEcho`)
     carried such Actions. The scaffold gained `WithStringAction` /
     `WithBoolAction` / `WithInt64Action` / `WithDurationAction` /
     `WithPathAction`, each typed to the matching `cli.*Flag`
     signature. The chained Action runs the user function first; the
     cache is written only when the user function returns nil.

  2. **`IntVar` is 64-bit.** §3's signature
     `NewInt(s Spec) *IntVar` did not specify bit width. The boxer
     coding standard mandates sized integers on fields; the scaffold
     uses `int64` internally and emits `cli.Int64Flag`. Existing
     consumers reading via `ctx.Int(...)` migrated to
     `int(env.X.Get())`.

  3. **`Lookup()` shape uniform across typed vars.** §3 named the
     StringVar signature `Lookup() (val string, set bool)` and left
     the others implicit. All typed vars expose
     `Lookup() (raw string, set bool)` — the raw env value as a
     string, regardless of internal type. This keeps the diagnostic /
     introspection surface trivially shared between the future doc
     generator (§4) and call sites that want "is this set" vs.
     "relying on the default" (`BOXER_PLAY_SQL`'s
     persisted-session-vs-env-override branch in
     `play/app_register.go` is the canonical user).

  4. **Parse-failure semantics: env falls back, default panics.**
     §3 did not specify behaviour when `Bool` / `Int` / `Duration`
     fail to parse the env-supplied value, nor when the Spec's
     `Default` itself is malformed. The scaffold treats env-side
     parse failure as user error (silent fall-back to the parsed
     default) and default-side parse failure as programmer error
     (panic at first read). Both are documented on the
     `parseDefault` helpers.

  5. **`Category` is an open string.** §2 enumerated seven category
     constants. Consumers introduced five more by literal
     `env.Category("anchor")` / `"krypto"` / `"spinnaker-play"` /
     `"swisstopo"` / `"runinfo"` at declaration sites where the
     enumerated set didn't fit and adding a constant would have
     meant a boxer-side change for every new domain. The
     open-string design (`type Category string`) was already in §2
     — this entry confirms the pattern as deliberate. The boxer
     migration also reused the original `cli.Flag.Category` strings
     ("logging", "tracing", "doc") to avoid CLI-help UX churn.

  Two deviations from the §6 migration scope proved benign:

  - `CLICKHOUSE_PASSWORD` (boxer nanopass test, plus a downstream
    consumer's clickhouse env) and a downstream consumer's cipher-key
    var marked `Sensitive: true` even though §6 only named the
    Gemini key explicitly; all are credentials and the
    redaction policy is "redact in dumps and generated docs".
  - `flightRecorderOutputFile` module-level mirror in
    `public/observability/tracing/flightrecorder.go` dropped —
    `FlightRecorderOutputFile.Get()` is now the single source of
    truth. The mirror existed only because the original code lacked
    a typed handle.

  **Milestones shipped.**

  - **M1 scaffold** — boxer `77e89dd`. `public/config/env/` with
    `Spec`, `Origin` (auto-derived via `runtime.Caller`), registry,
    five typed vars, `AsCliFlag`, `SetForTest`, the AST-based lint
    test (initially `t.Skip`-ped), and `Snapshot` / `FormatValue`
    helpers for the doc generator.
  - **M2 boxer-internal migration** — boxer `5400809`. The 14
    `BOXER_*` flags and 11 direct `os.Getenv` reads folded;
    `BOXER_LOG_MODULE_INFO_IN_START` → `_ON_START` typo fixed;
    lowercase `clickhouse` → `BOXER_CLICKHOUSE_BINARY_PATH`;
    `TestNoStrayOsGetenv` un-skipped.

  **Still open.** The `boxer env list` runtime subcommand
  (§4 introspection) has not been built.

  The core decision (typed declarative globals + process-global
  registry, Configer untouched, day-one lint) is unchanged.

- **2026-05-17 — M4 shipped: cmd/envgen + Spec.Type.** The doc
  generator §4 landed at `internal/cmd/envgen/main.go` (boxer
  precedent for `cmd` placement: `internal/cmd/licensegate`). It
  side-effect imports every boxer-owned env declaration site, calls
  `env.Snapshot()`, and renders a Diátaxis-typed reference markdown
  (`doc/env-vars.md`) with one H2 per category, an Origins lookup
  table, and YAML front-matter marking the file generated. The
  `//go:generate` directive in `doc_gen.go` uses
  `sh -c "go run -tags=\"$(cat ../../../tags)\" ..."` so the boxer
  build tags travel through to envgen without hardcoding them.

  Two scaffold additions enable the generator:
  - `Spec.Type TypeE` — filled at registration time by every
    `NewXxx` constructor. The generator reads it as the "Type"
    column; without it the renderer would have to type-switch on
    the registered `VarI` concrete type. The field is documented
    as set-by-constructor, like `Spec.Origin`.
  - `Category` renamed to `CategoryE` per the boxer coding
    standard's enum-suffix convention. The pre-existing constants
    (`CategoryObservability`, …) keep their names. The ADR §4
    `ByCategory(c Category)` signature is corrected in passing.
    A downstream consumer's ten `env.Category("…")` sites migrate
    in a follow-up.

  Initial generated `doc/env-vars.md` covers 21 variables across 6
  categories (`dev`, `docgen`, `llm`, `observability`, `system`,
  `test-integration`). The nanopass `passes_test` ClickHouse vars
  are out of scope because they live in a `_test.go` file that
  envgen does not link in.

- **2026-05-17 — M5 shipped: `boxer env list` subcommand.** The
  runtime introspection surface §4 landed at
  `public/config/env/cli.go` and is mounted into the top-level CLI
  by `public/app/main.go`. Implements all three filters named in
  §4 (`--category`, `--origin`, `--prefix`); output is a
  `text/tabwriter` table with columns NAME / TYPE / CATEGORY /
  DEFAULT / CURRENT / SENSITIVE / DESCRIPTION. Sensitive vars
  render the live env value as `<redacted>`; the Default column
  shows the literal Spec.Default unchanged (defaults are
  source-code, not credentials).

  Two scaffold additions service the command:

  - `VarI.Lookup() (raw string, set bool)` lifted to the
    interface. Every typed var already exposed this method —
    making it part of the interface contract lets the CLI walk
    the registry without per-type assertions, and codifies the
    uniform Lookup shape that the earlier 2026-05-17 entry
    described.
  - `LookupVar(name) (VarI, ok)` exported. Pairs with
    `Snapshot()` so the CLI iterates sorted Specs and resolves
    each back to its typed var for the live value. Previously
    only `lookupForTest` existed (package-private).

  Coverage limitation, by design: `boxer env list` shows whatever
  the running boxer binary linked in (currently 21 vars, same as
  envgen output because `gov` transitively imports
  `llm/openaichat`, and `lw` imports the leeway/ddl/clickhouse
  testutils). Test-only declarations (e.g. the nanopass
  `passes_test` ClickHouse vars) still do not appear here; the
  complete catalogue lives in `doc/env-vars.md`, which is what
  the CLI's `Description` field points readers to.

  All ADR §4 surfaces (doc generator + runtime introspection)
  have shipped. The core decision is unchanged.

- **2026-05-17 — Closed: BOXER_LOG_FACTS gap.** The two
  `BOXER_LOG_FACTS` / `BOXER_LOG_FACTS_URL` specs previously declared
  in `package main` moved to a new
  `public/keelson/runtime/factsstore/chstore/envvars.go` file as
  `chstore.LogFactsEnabled` / `chstore.LogFactsURL`, which is the
  natural home — chstore consumes both (`LogFactsEnabled` decides
  whether the upper layer wires `chstore.New` at all; `LogFactsURL`
  overrides `chstore.Defaults().URL`). The thestack imzero2 main now
  reads through the moved package.

- **2026-05-18 — §5 enforcement migrated to codelint CS011.** The bespoke `public/config/env/lint_test.go` AST walker that had enforced the no-stray-env rule since M1 is removed. Its successor is **codelint rule CS011** (ADR-0011), which runs against `./public/...` from `scripts/ci/lint.sh` at error severity and additionally covers `os.Environ` (which the original test had not modelled). The core decision (single-read-path lint enforced from day one) is unchanged; only the enforcer's location moved from an in-package `_test.go` to the project-wide governance lint suite.

- **2026-05-22 — Sixth typed var: `CategorialStringVar`.** Adds `NewCategorialString(spec, allowed []string) *CategorialStringVar` for strings constrained to a declared value set (e.g. log levels, log formats). `TypeE` gains `TypeCategorialString`; `Spec` gains an `Allowed []string` field that is empty for the five existing typed vars and populated by `NewCategorialString` at registration (alongside `Origin` / `Type`). At registration, an empty `allowed` or a `Default` outside `allowed` panics; at read time, an env value outside the set silently falls back to `Default` per the §3 update-2026-05-17 env-parse-failure convention. `AsCliFlag` appends `(one of: a|b|c)` to the cli.Flag `Usage` and validates membership in the chained Action before invoking any `WithStringAction` callback. Renderer surfaces — `envdoc.formatRow` appends `<br>**Allowed:** …` to the Description cell when `len(Spec.Allowed) > 0`; `boxer env list` appends `(one of: a|b|c)` to its Description column (subject to the existing 70-char truncation). Migrated `LogLevel` / `LogFormat` (the two pre-existing categorical specs identified by their `default:` rejection branches in `public/observability/logging/flags.go`); their `default:` "unhandled X" branches drop (unreachable post-validation) and the `BOXER_LOG_LEVEL` action drops the prior `strings.ToLower(s)` coercion — env values are now case-sensitive, matching the convention every other typed var follows. Core decision stands; the addition is a sixth scaffold entry in the §2 type table.

- **2026-05-21 — §4 doc generator migrated to `boxer env gen-docs`.** The standalone `internal/cmd/envgen` main is removed. Its renderer call site moves to a new `envdoc.NewGenDocsCommand` registered under `boxer env` via the variadic `extraSubcommands` parameter newly added to `env.NewCliCommand`. The indirection breaks what would otherwise be an `env → envdoc → env` import cycle (envdoc imports env to read `Snapshot()`). The blank-import set that envgen owned moves to `public/app/main.go`: `dev`/`docgen`/`logging`/`tracing` were already in boxer's graph; `llm/openaichat` and `semistructured/leeway/ddl/clickhouse` are added explicitly. Side effect — `boxer env list` now sees those two packages' Specs at runtime, narrowing the "doc generator vs runtime list" gap noted in earlier entries. The `//go:generate` directive in `doc_gen.go` switches from `go run … internal/cmd/envgen` to `go run … public/app env gen-docs`; regenerated `doc/env-vars.md` differs only in the generator metadata header (21 variables × 6 categories, unchanged). Motivation is CODINGSTANDARDS.md "Entry Points" — the four legacy mains audit baseline becomes three after this migration. Core decision (single registry, declared-once Specs, single doc surface) stands.

- **2026-08-28 — Resolution tiers made explicit: empty means unset, in-process `Override`, empty categorial default.** The first downstream wrapper command (a downstream `gui`, which hosts boxer's carousel in-process and must seed its app's specs before its `Mount` reads them) exposed three gaps. (1) `AsCliFlag`'s chained Action cached whatever urfave/cli parsed, and urfave treats a set-but-empty variable — or a bare `--flag=` — as a set flag, so an exported empty value was cached as `""` and shadowed every later read, while `Get()` treated the same empty variable as unset; the two now agree, on every typed var: an empty parsed value leaves the cache alone and runs no user action, and `Spec` documents the rule (empty is never a distinct value). (2) Only `SetForTest` could write a var's cache, so the wrapper exported values with `os.Setenv` to reach an in-process reader. Every typed var gains `Override(v)` / `ClearOverride()` — highest precedence, process-local, never written to the environment — and `ValueSource()` reporting the tier in use (`ValueSourceE`: override > flag > env > default; the flag tier includes values urfave took from the bound variable). The per-var cache and mutex moved into one generic `resolved[T]` helper shared by the seven types. (3) `NewCategorialString` required a non-empty `Default`; a variable whose absence means "idle" therefore needed a sentinel member or a plain string with hand validation. An empty `Default` is now allowed and reads as unset (`Get()` returns `""` until a member is supplied); the empty string can never be a member. Core decision (single registry, declared-once specs, one read path) stands; §3's "the flag's Action writes the parsed value back" is refined, not replaced.

- **2026-09-25 — A downstream project no longer named.** Mentions of a downstream repository were replaced with a generic description. That repository is private, and this one is public. The decision is unchanged.

- **2026-11-05 — §4 gains a machine-readable snapshot: `doc/env-vars.json`.** `boxer env gen-docs --json` renders `env.Snapshot()` as JSON beside the markdown reference, and the `//go:generate` directive in `doc_gen.go` writes both. The document carries a `schema` marker (`boxer.env-vars/1`) and, per variable, the `Spec` fields — `name`, `type`, `default`, `description`, `category`, `sensitive`, `cliFlagName`, `allowed`, `origin` — with an empty `Default` omitted, since the registry reads empty as unset (update of 2026-08-28). Unlike the markdown it has no timestamp and is sorted by name, so two renders of one registry are byte-identical; that is what lets a test in the CLI binary's package (`public/app`, the one import graph that registers every spec) pin the committed file to the linked registry, so a spec added or changed without `go generate ./public/config/env/...` fails the default test lane. The markdown stays the human reference and keeps its `generated-at` header. Motivation: downstream modules that derive their own typed configuration catalogues from boxer's registry had to parse the Go declarations to reach fields the registry already holds. The core decision is unchanged.

- **2026-11-05 — The last reads outside the registry: extbin overrides and flag-only sources.** Two shapes §5's lint does not see had kept sixteen variables out of the registry and so out of the snapshot: `cli.EnvVars` as the source of a flag with no spec behind it (the kafka CLI's eleven `BOXER_KAFKA_*`, commitdigest's `LLM_API_KEY`), and `extbin.Program.OverrideEnv`, a variable named by string and read with a sanctioned `os.Getenv`. Both now declare: the flags derive from specs (`AsCliFlag`, with the required `--brokers` and its alias set on the derived flag), and every override variable is declared beside the program that honours it — boxer's four in `extbin/programs.go`, `IMZERO2_FFMPEG_BIN` moving there from `imzero2env`, which re-exports it. `extbin` resolves an override through `LookupVar` by name, honouring the override and flag tiers of a Path or String var, and panics on a name no package declared — the registry's own stance on a programmer error — so a downstream program's override must be declared too. The CLI blank-imports the kafka CLI so the snapshot carries its specs. The core decision is unchanged; what changes is that the snapshot now covers every variable a binary reads.
- **2026-11-17 — §4 gains a commented environment file: `boxer env gen-envfile`.** `envdoc.RenderEnvFile` renders the linked registry as a POSIX-shell environment file: one assignment per variable, grouped by category like the markdown reference. Each assignment is commented out and carries the variable's default, under comments giving its description, type, allowed values, CLI flag and declaring package. The file changes nothing until a line is uncommented. `--current` writes the variables set in the process environment as active assignments; a `Sensitive` variable's value is never written, and its line only notes that it is set. An empty value counts as unset (update of 2026-08-28), so an empty value is never written as an active assignment. The command takes the `env list` filters, which move into `env.SpecFilter` so both commands share them. It writes to stdout by default and refuses to overwrite an existing `--out` file without `--force`, because the file is meant to be edited after it is generated. No generated copy is committed: unlike `doc/env-vars.json` it duplicates the markdown reference and has no consumer that reads it from the tree. The core decision is unchanged.

- **2026-11-20 — Retired names are tombstoned, and a start warns about stale ones.** A variable that left the registry used to vanish: nothing reads `os.Environ` wholesale, so a renamed variable still set in a shell profile was silently ignored. `env.RetiredVars` is an append-only list of `{Name, ReplacedBy, Since}`, seeded from the history of `doc/env-vars.md` (an empty `ReplacedBy` where nothing took the role over, or the history does not say which). `gen-docs` emits it as a `Retired` section of the markdown and a `retired` array of the JSON; the schema marker stays `boxer.env-vars/1`, since the field is additive. `logging.Apply` — the `Before` hook every binary's root command runs — calls `env.CheckEnviron` once per process and warns for each set retired variable, naming its replacement, and for each set `BOXER_*` / `IMZERO2_*` variable that nothing declares. "Declares" means this binary's registry or `known_names.out.go`, a sorted name list `gen-docs --known` writes from the full registry, so a binary that links part of the repository does not report another binary's variable; `public/app` pins the list as it pins the JSON. **Choices for review:** the watched prefixes, and `BOXER_JACKSTAY_PLAN_DIR` → `BOXER_FS_APPDATA_DIR` and `IMZERO2_QUERYRUNS_CH_URL` → `CLICKHOUSE_URL`, which replace the role rather than the exact meaning. The core decision is unchanged.

- **2026-11-20 — A `Sensitive` variable can be read from a file: `NAME_FILE`.** `NewString` registers a companion `NAME_FILE` (a path, not itself sensitive, same category and origin) for every `Sensitive` spec, and `Get` reads the named file — one trailing newline dropped, at most 64 KiB — when `NAME` is unset or empty. The variable wins over the file, and an unreadable file is reported once on stderr and resolves as unset. `ValueSourceE` gains `ValueSourceFile`, appended so the existing values keep their numbers. This keeps a secret out of the process environment, which every child inherits and `/proc/<pid>/environ` shows; extbin now also removes `Sensitive` variables from a child's environment unless the program declares it keeps them (ADR-0118, update of the same date). It covers code that reads the secret through `Get`; a flag bound to the variable by `cli.EnvVars` alone does not see the file. The core decision is unchanged.

- **2026-11-20 — The markdown reference drops its `generated-at` header.** The timestamp changed on every `go generate`, so regenerating an unchanged registry dirtied the tree and the post-test drift check could not tell a stale page from a fresh one. Like the JSON snapshot, `doc/env-vars.md` is now a pure function of the linked registry. The core decision is unchanged.

- **2026-11-20 — The CLI and test helpers leave the core package; a duplicate declaration no longer panics.** `eh` reads `GOPATH`, `GOROOT` and `HOME` through this registry, so every package that returns an error linked whatever the registry linked — `testing`, `flag` and the CLI library among it. The flag derivation (`AsCliFlag`, the `With*Action` options, `NewCliCommand`) moves to `public/config/env/envcli` as `envcli.Flag(v, opts…)`, `envcli.With*Action`, `envcli.WithFlagName` and `envcli.NewCommand`; `SetForTest` moves to `public/config/env/envtest` as `envtest.Set(t, v, value)`. The core keeps declaration, resolution and the registry, and each typed handle gains the three seams those packages call: `RecordFlag`, `ClearCache` and (for the parsed types) `DefaultValue`. Declaring an identical `Spec` twice now returns the first handle; a conflicting declaration keeps the first, is reported by `env.RegistrationErrors()` (which `logging.Apply` logs once), and no longer panics in `init`. The single-registry decision is unchanged; [ADR-0394](./0394-library-packages-do-not-import-the-app-platform.md) records the layering rule this serves.

- **2026-11-21 — The `NAME_FILE` companion is reachable and can be declared explicitly.** A package that declared its own `NAME_FILE` beside a `Sensitive` `NAME` got a conflicting declaration once the companion appeared. An explicit `NewPath` declaration of `NAME_FILE` with no default that is not itself `Sensitive` now joins the companion, in either init order: one variable, the explicit declaration's description, category, flag name and origin standing. Any other declaration still conflicts, and the conflict message names the companion. `StringVar.FileVar` returns the companion, `PathVar.CompanionOf` names the variable it belongs to, and `StringVar.Resolve` returns the value with its `ValueSourceE`, so a program that forbids setting both `NAME` and `NAME_FILE` judges the environment (`Lookup`) rather than `Get`, which already includes the file. The generated reference states the companion rule once in its preamble. The core decision is unchanged.

- **2026-12-10 — `CheckValue`: the check `Get` applies, for a program that writes values for another.** `env.CheckValue(spec, raw)` reports whether a raw value parses as the variable's type the way `Get` parses it, and for a categorial variable whether it is one of `Allowed`; an empty value is unset and passes, a string or path always passes. `Get` silently falls back to the default on a value that fails (update of 2026-05-17, item 4), so a program that writes configuration for a later process — a deployment planner, a configuration store, a launcher — checks values here before it hands them on, rather than keeping a copy of the parsing rules. The error's text names the value and the expected type or set, and it matches `ErrInvalidValue`. The core decision is unchanged.

- **2026-12-28 — One name for the ClickHouse server, and a retired name that stops a start.** `CLICKHOUSE_URL` leaves the registry; `CLICKHOUSE_ENDPOINT` is the one variable, and `chclient.ConfigFromEnv` the one place that adds the default (`http://localhost:8123/`). Two spellings had two meanings in practice: most clients read the endpoint first, while the SQL applets, the notebook window and a scene's `requires` read only the URL, so one host could show two servers. A warning is not enough for this name: a process pointed at a scratch server by the old name alone would write to the default one. `env.Retired` therefore gains `Stops`, and `logging.Apply` fails when such a name is set and its replacement is not; with both set it warns as for any retired name. `CLICKHOUSE_ENDPOINT` declares no default, so that a live test can still tell a named server from none. A tab link names the endpoint by the same variable ([ADR-0391](./0391-what-a-tab-link-may-decide.md)); a link that carries the old name has it refused.

## References

- `public/config/config.go` — existing `Configer` interface, unchanged by this ADR.
- ADR-0006 — first-class pass with declared metadata; same "value carries its own metadata" pattern at a different layer.
- Tailscale `envknob` (`tailscale.com/envknob`) — closest prior art for the declarative-global + registry pattern.
- CockroachDB `pkg/util/envutil` — prior art for the lint-enforced single-read-path model.
- Kelsey Hightower `envconfig` (`github.com/kelseyhightower/envconfig`) — struct-tag option (O3) for reference.
