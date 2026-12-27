---
type: reference
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-10-08
---

# Go Coding Standard
LLM statement: Refined and reviewed using Gemini3 Pro.

## Motivation
This is a very specific, opinionated standard deviating from idiomatic go in some ways.
It is tailored towards the enablement of small teams of ambitious data scientists and data engineers developing high-throughput system.
In these roles go is not the only language to master and is important to lower the cognitive load by embracing universally applicable conventions.
The team works trunk-based, committing directly to `main`; see [Version Control](#version-control).

## Version Control

Development is **trunk-based**: `main` is the single long-lived branch and work is committed directly to it. There are no pull-request gates, no `CODEOWNERS`, and no branch-protection automation (see [§10 of ENGINEERING_PRACTICES.md](./doc/ENGINEERING_PRACTICES.md#10-notably-absent)). Short-lived local branches are fine for work in progress, but are expected to land on `main` quickly rather than accumulate divergence; long-lived feature branches are not part of the workflow.

This carries a few obligations:

*   **Keep `main` buildable.** No hosted CI runs on a push: the workflows run on a release tag, a few weekly schedules and manual dispatch, and the working gates are the local scripts — the gate before a push and the nightly run of `main` (see [§1 of ENGINEERING_PRACTICES.md](./doc/ENGINEERING_PRACTICES.md#1-ci-surface)). Each commit should still compile and pass the default test and lint gates under the active build tags, since nothing else stops a broken one. A change that spans several files lands as one self-contained commit rather than a sequence that leaves intermediate `HEAD`s broken.
*   **State lives in front-matter, not branches.** Draft and stable documents — and `proposed` vs. `accepted` ADRs — coexist on `main`, distinguished by their front-matter `status` (and a draft banner), never by branch. See [doc/DOCUMENTATION_STANDARD.md](./doc/DOCUMENTATION_STANDARD.md).
*   **Small, focused commits.** Review is continuous rather than gated at a merge boundary, so each commit stays scoped to one concern and carries its rationale in the message.
*   **Subjects carry a type.** A commit subject reads `type(scope): summary`, for example `feat(recordtable): group the rows`.
    *   The **type** is one of `feat` (adds behaviour), `fix` (corrects it), `refactor` (changes neither), `perf`, `test`, `docs`, `build`, `ci`, `style`, `chore` (maintenance with no change in behaviour or prose, such as a regeneration or a dependency bump), or `wip` (an unfinished step that a later commit completes; it still leaves `main` buildable). An ADR, a how-to or a skill is `docs`, and a new lint rule is a `feat` of its linter.
    *   The **scope** is the package, app or subsystem changed. Two that move together are comma-separated (`feat(chat,attention): …`); a change with no single home leaves the scope out (`docs: …`) and keeps the type.
    *   A change that breaks an interface, a wire or stored shape, or a variable someone sets carries **`!` before the colon** (`refactor(db)!: …`), whatever its type. The body says what breaks and what a caller does about it.
    *   A commit that seems to need two types is usually two commits. Where it cannot be split, it takes the type of its main effect rather than none.

    The [changelog](./doc/changelog/README.md) selects a window's features and breaking changes by these markers, so a subject without a type, or a break without `!`, drops out of that selection and has to be found by reading.

The "no PR branches" assumption is shared with the [documentation standard](./doc/DOCUMENTATION_STANDARD.md) and suits a small, AI-assisted team where review happens as work lands rather than at a merge gate.

## Design Before Code

For a **new package or a significant architectural change**, the first deliverable is a design, not an implementation. Sketch the package layout, the key interfaces, and the trade-offs; iterate over a few short rounds; and freeze the result as an ADR under `doc/adr/` before writing the code it describes.

This holds even when the request reads as "add a package that does X" or "integrate Y" — the response is a design to review, not a finished package. Trunk-based development has no merge gate to catch a wrong direction late (see [Version Control](#version-control)), so the alignment happens up front and is recorded where the next reader will look.

*   **Iterate, then freeze.** Present concrete options with their trade-offs and let the decision settle before implementing. Capture it with the ADR template at [`doc/templates/adr/0000-template.md`](./doc/templates/adr/0000-template.md); use a QOC matrix when there are ≥3 viable options against ≥3 criteria (see [§1 of DOCUMENTATION_STANDARD.md](./doc/DOCUMENTATION_STANDARD.md#1-artifact-types--where-they-belong)).
*   **Implement against the accepted decision.** Start coding once the ADR is `accepted`; the ADR is then the contract the code follows. A later change of direction is a new or superseding ADR, not a silent divergence in the implementation.
*   **Record the decision, not the tree.** An ADR carries the choice, the kill-reasons for what lost, and the consequences. The files touched, the order of edits, and the test output belong to the commits, and a description of how the code looks today is a copy the tree will contradict. [§4 of DOCUMENTATION_STANDARD.md — *What to leave out*](./doc/DOCUMENTATION_STANDARD.md#what-to-leave-out) lists what ages and what to anchor it to.
### What triggers an ADR

"Significant" is not checkable at the change site, so the trigger is enumerated instead. Two tiers, and they are answered in order.

**Tier 1 — core surfaces.** A contract whose consumers are *not visible from the file being edited*. Touching the shape of one of these needs an ADR before the code:

| Surface | Where it lives |
| --- | --- |
| Wire and on-disk encodings | leeway encodings, the FFFI2 frame boundary, `buscodec`, ClickHouse DDL, the facts schema |
| Generated-code inputs | the egui2 IDL under `public/thestack/imzero2/egui2/definition/`, the leeway codec generators — anything `go generate ./...` re-emits |
| Named registries | environment variables ([ADR-0009](./doc/adr/0009-environment-variable-registry.md)), keelson subjects and vocab, capability subjects ([ADR-0026](./doc/adr/0026-app-runtime-and-capability-subjects.md)), design-system tokens |
| Pipeline stage contracts | leeway's six stages, nanopass pass properties — a change in one stage usually moves a downstream pass with it |
| Exported Go API under `public/` | anything a downstream module compiles against |
| Build and toolchain gates | `./tags`, the entry-points baseline, the lint and license gates |

Adding a *member* to a registry is not a decision; changing what a registry means, how it is keyed, or how it is encoded is.

**Tier 2 — leaf surfaces.** Apps under `apps/`, individual widgets, and package-internal work, where the blast radius stops at the leaf. These need an ADR only when the *shape* is new — a new app, a new widget contract, a new genre of panel — not when an established shape gains another instance. A `play` panel that follows the existing panel contract is code; a new *kind* of panel is a decision.

**Neither.** Bug fixes, local refactors, and additions that fit an existing package's established shape do not need an ADR first.

When a change spans both tiers, it is a Tier 1 change: the core surface sets the bar.

## Go Version
Target the most recent stable go version available. The `go` directive in
[`go.mod`](./go.mod) is the floor; raising it raises every build site at once,
since [`scripts/dev/go-build-env.sh`](./scripts/dev/go-build-env.sh) pins
`GOTOOLCHAIN` to it.

### Write the modern language

Nothing here is pinned to an older Go: Windows is not a target, trunk-based
development leaves no branch to stay source-compatible with, and the tree
already leans on generics, `iter`, `slices` / `maps` and the typed atomics. The
argument from consistency therefore runs *towards* the new spelling, not back to
the old one. A feature is in scope the moment the targeted toolchain has it,
with no transition period in which the pre-generics or pre-`iter` form is still
an alternative. The rows below are what that rule currently yields, not its
boundary: a newer form the toolchain offers belongs here whether or not a row
names it.

| Reach for | Rather than |
| --- | --- |
| Type parameters with a named constraint | `interface{}` + type switch, or one copy per concrete type |
| `any` | `interface{}` |
| `iter.Seq` / `iter.Seq2`, range-over-func ([Iteration](#iteration)) | Materialised slices, exposed slice fields, callback-taking `ForEach` |
| `slices` / `maps` / `cmp` | Hand-rolled sort, search, contains, clone, reverse |
| `min`, `max`, `clear` builtins | Local `minInt` helpers; a loop deleting every map key |
| `for i := range n` | `for i := 0; i < n; i++` |
| Per-iteration loop variables | `x := x` shadow copies |
| `errors.Join`, `errors.Is` / `As` | Manual `[]error` accumulation; `err.Error()` comparison |
| `sync.OnceFunc` / `OnceValue` | `sync.Once` + package-level result var |
| Typed `atomic.Int64` / `atomic.Pointer[T]` ([Concurrency](#concurrency-patterns)) | `atomic.LoadInt64(&v)` |
| The `/vN` package where stdlib ships one (`math/rand/v2`, `encoding/json/v2`) | The superseded original |
| `testing/synctest` | Sleep-calibrated timing |

*   **Adopting is welcome work, not churn.** A release that deletes a helper, a
    shadow copy or a hand-rolled loop is worth the small commit. Fix an older
    form as you touch the file; modernising a whole subsystem has a blast radius
    and follows [Design Before Code](#design-before-code).
*   **Generics where the shape is known, reflection where it is not.** Prefer a
    constraint naming the operations required (`cmp.Ordered`) over `any` plus a
    runtime assertion; decoding into an unknown type stays reflective.
*   **Two limits, neither a reason to reach backwards.** Type aliases stay
    prohibited, generic ones included (see [Nominal Typing](#nominal-typing));
    and a type parameter with one instantiation and no second caller is still
    better written concretely.
*   **No compatibility shims.** No build-tag-gated fallbacks, hand-written
    copies of stdlib functions, no vendored polyfills. A shape a dependency's
    interface forces is fixed, not chosen, and is exempt. Two exceptions. The
    deprecation window of a Stable package ([VERSIONING.md](./VERSIONING.md),
    ADR-0389): a forwarding wrapper marked `// Deprecated:` keeps the old
    form working for exactly one MINOR version. And tamper-evidence
    verification: a retired evidence scheme stays as verify-only code
    (`evidence.Retired`) for as long as rows recorded under it may exist,
    because removing it turns every such row into a reported tamper.

## Packages to Use
* Use `crypto/sha3` (`sha3.NewCSHAKE256` for domain-separated digests, keyed MACs, and commitments; `sha3.New256` / `sha3.New512` for plain digests) for long-lived cryptographic integrity, tamper-evidence, commitments, and MACs. Where ClickHouse SQL parity is required on a security-relevant digest, use `crypto/sha512` (`SHA-512/256`).
* Use `lukechampine.com/blake3` for high-throughput non-adversarial deduplication, content addressing paired with ClickHouse `BLAKE3()`, and correlation fingerprints.
* Use `encoding/json/v2` as json package.
* Use `github.com/RoaringBitmap/roaring` for serializable uint32 and uint64 compressed bitsets.
* Use `github.com/matoous/go-nanoid/v2` in place of uuids.
* Use `github.com/rs/zerolog` for structured logging.
* Use `github.com/stretchr/testify` for unittest assertions.
* Use `pgregory.net/rapid` for property-based testing.
* Use `github.com/zeebo/xxh3` as 64-bit non-cryptographic hash function.
* Use `github.com/stergiotis/boxer/public/config/env` for environment-variable access (see [Configuration](#configuration)).
* Use `github.com/stergiotis/boxer/public/observability/eh` for error construction and wrapping.
* Use `github.com/stergiotis/boxer/public/observability/eh/eb` for structural error construction and wrapping.
* Use `github.com/stergiotis/boxer/semistructured/leeway/canonicaltypes` for defining RPC or FFI interface descriptions.
* Use `github.com/stergiotis/boxer/semistructured/leeway/naming` for conversions between naming schemes (e.g. snake_case to camelCase).
* Use `github.com/urfave/cli/v3` for cli commands and flags handling (see [Entry Points](#entry-points)).
* Use `github.com/stergiotis/boxer/public/keelson/designsystem/styletokens` (`styletokens.Sequential`, `styletokens.Diverging`, `styletokens.Qualitative`) for scientific color maps (Batlow, Viridis, Magma, Plasma, Inferno, Okabe-Ito).
* Copy to the clipboard by requesting `runtime.clipboard.write` on the bus (`public/keelson/runtime/clipboardbroker`), never by building the egui2 `CopyTextToClipboard` opcode: the broker's request leg is what the audit records, and the host's drain is the opcode's one builder (codelint CS014, [ADR-0026](./doc/adr/0026-app-runtime-and-capability-subjects.md)). A widget takes the host's route as a function and withholds its button without one.
* Copy with a label: `clipboardbroker.Write` with a `Payload` carrying the text's label and source, and show the record it returns. Never a raw `Request` on `clipboardbroker.SubjectWrite` with the text as bytes, and never `clipboardbroker.WriteText`, the unlabelled path: both leave a copy whose agentic tier the journal cannot tell (codelint CS015, warn; [ADR-0317](./doc/adr/0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md)).
* Build an app's task API with `task.ForApp(ctx)` from the mount context, never `task.NewBusApi` from a bus alone: the context supplies the instance key, run id, logger and mount cancel, so a task is listed under the app and cancelled with its window. The runtime tree (`public/keelson/runtime/...`) is exempt, since it builds its own where there is no mount context (codelint CS016, warn; [ADR-0038](./doc/adr/0038-keelson-background-task-primitive.md)).
* Bind a network listener with `loopback.Gate{Name}.Listen` (`public/net/loopback`), never `net.Listen`, `net.ListenTCP`, `net.ListenConfig.Listen` or `http.ListenAndServe*`. The gate binds the address it is given, returns a failed bind rather than letting it be logged and dropped, and lists the listener while it is open; set `LoopbackOnly` on a listener that serves this machine only, and it refuses any other address. An optional diagnostic listener the process does not depend on (`pprofhttp`) may log a failed bind and run on without it. Tests are exempt; a direct bind elsewhere carries a `//boxer:lint disable=CS018 reason="…"` directive (codelint CS018, [ADR-0082](./doc/adr/0082-imzero2-remote-session-auth-tls.md) derived practices).
* Insert into ClickHouse through a record-store executor — `storeexec.New(client, alloc)` over HTTP, `chexec.NewLocalExecutor` over clickhouse-local — never through `chclient.Client.InsertArrow`, `InsertArrowSettings` or `InsertStream`. The executors apply the insert transform a deployment registered for the table (`recordstore.RegisterInsertTransform`); an insert handed to the client writes the untransformed shape under the table's own name. Tests are exempt; a writer that copies a table's stored shape as it is carries a `//boxer:lint disable=CS021 reason="…"` directive (codelint CS021, [ADR-0402](./doc/adr/0402-facts-stored-in-a-deployments-own-table-a-write-transform-at-the-insert-seam-and-one-read-table-setting.md) §SD2).
* Start an app's goroutine inside its instance's lifetime scope: `ctx.Lifetime().Go`, a task on `task.ForApp` (`task.Run` or `task.RunToCompletion` as the goroutine's body), work entered with `scope.Enter`, or a child `lifetime.New(parent)`. A bare `go` is invisible to the host's drain and to the Running tab. The rule covers packages under `apps/` and passes a fallback that runs only when the scope is nil, a helper whose stop its spawner defers, a command (`package main`), and a function whose doc comment says `// lifetime: <reason>` for a goroutine that belongs to the process (codelint CS017, warn; [ADR-0322](./doc/adr/0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md)).

## Error Handling

### Error Construction
*   **Simple Wrapping:** Use `eh.Errorf` with `%w` only.
*   **Structural Context:** Use the `eb` builder pattern for adding metadata (similar to `zerolog`).

```go
if err != nil {
      err = eb.Build().
            Str("path", path).
            Int("len", length).
            Errorf("unable to capture context: %w", err)
      return err
}
```

### Sentinel Errors
*   **A package-level error is `errors.New`.** `eh.Errorf`, `eh.New` and `eb.Build` record the stack where they run, and a package-level `var ErrX = eh.Errorf("…")` runs during initialisation, so every error wrapping it reports `runtime.doInit` instead of the failing path. `errors.Is` matches the sentinel by identity either way; the code that returns it wraps it with `eh.Errorf("…: %w", ErrX)` or `eb.Build()…Errorf` where the stack and the facts are worth recording. Codelint `CS019` reports the init-time form.
*   **A sentinel that refines another is `fmt.Errorf` with `%w`.** `var ErrX = fmt.Errorf("…: %w", ErrBase)` records no stack and keeps `errors.Is(err, ErrBase)` true for everything that matches `ErrX`, which `errors.New` would lose. It is the one place `fmt.Errorf` is used outside `eh`: codelint `CS001` accepts it when the call is the whole value of a package-level variable, the format is a literal holding `%w`, and every other argument is a package-level error variable.
*   **Read a fact back with `eh.LookupFact[T](err, key)`** rather than matching on the message text.

### Message Text
*   **No package or function-name prefixes.** `eh.Errorf` and `eb.Build()` capture a stack trace at the call site (via `runtime.Callers` in `eh`), so the originating package and function are already attached to the error. Do **not** prefix the message with the package/function name (e.g. `"mypkg: ..."` or `"LoadConfig: ..."`) — it duplicates what the stack records and drifts out of sync when code is moved or renamed.
*   Write the bare semantic message; let `Str`/`Int`/… carry structured context and the stack carry location.

```go
// Good — the stack already records package + function.
err = eb.Build().Str("path", path).Errorf("open config: %w", err)

// Avoid — "config:" / "LoadConfig:" repeat what the stack already has.
err = eb.Build().Str("path", path).Errorf("config: open config: %w", err)
```

### When a value has to stay in the message

Codelint `CS013` enforces the `%w`-only rule at error severity: a format
directive other than `%w` in an `eh` / `eb` message fails the build. Four shapes
legitimately keep theirs, and each carries a per-line
`//boxer:lint disable=CS013 reason="…"` naming which one it is:

*   **The message crosses a text-only boundary.** An HTTP response body, a wire
    reply's error string, a GUI panel that renders `err.Error()`. The far side
    reads a string and cannot reach the payload, so a value that moves to a
    field is a value it no longer sees.
*   **The directive fills a grammatical slot, not a data slot.** A `%s` holding
    "tuple element" or "nested" so one message serves two callers. Removing it
    leaves a sentence with no subject.
*   **The message carries a remedy the reader copies.** A refusal ending
    `wrap it: toDateTime64(ts, 3)` is only useful with the real column name in
    it; a placeholder there is not valid SQL.
*   **Another component matches on the message.** Search before rewording:
    `strings.Contains(err.Error(), …)` over an error from elsewhere in the tree
    is invisible from the call site, and the test that covers the producer keeps
    passing when the consumer breaks.

Everything else moves. Where a test asserted the value inside `Error()`, read
the field instead — `ebtest.Fields` pins one value under a named key, and
`ebtest.Text` renders message-plus-fields for a case table that only needs the
error to *mention* something.

## Control Flow
*   **Conditionals:** Use `if val { ... } else { ... }` for binary conditions.
*   **Guard Clauses:** Prefer early exits/returns to reduce nesting depth.

## Memory Management

### Allocations & Layout
*   **Data-Oriented Design:** Prefer `struct-of-arrays` (SoA) over `array-of-structs` (AoS) to improve cache locality.
*   **Avoid Small Objects:** Minimize pointer chasing; embed structs where possible.
*   **Pre-allocation:** Always pre-allocate slices and maps with `make(..., capacity)` using best-effort guesses.

### Reuse
*   **Resetting:** Reuse slices by setting length to 0 (reslicing) rather than re-allocating. Make use of `clear` where appropriate.
*   **Growing:** Use `slices.Grow()` before appending if the exact size isn't known at creation but becomes known later.
*   **Scratch Buffers:** Use pre-allocated scratch buffers as struct fields to avoid stack-to-heap escapes on small writes.
*   **Sync.Pool:** Avoid `sync.Pool` unless memory profiling proves it is necessary (prefer struct-field buffers).

*Note: These rules may be relaxed in unit test code.*

## Typing

### Integers
*   **Fields:** Use sized integers (`int32`, `uint64`, etc.).
*   **Sizes:** Use `int64` for file sizes or counts that might exceed 2 billion.
*   **Indexes:** Use `int` for slice indexing.

### Nominal Typing
*   **Strict Types:** Introduce strictly typed scalars.
    ```go
    type MyEnumE uint8
    ```
*   **No Aliases:** Do not use type aliases (`type X = Y`). One exception: in
    a Stable package's deprecation window ([VERSIONING.md](./VERSIONING.md),
    ADR-0389), a forwarding alias marked `// Deprecated:` may keep a moved or
    renamed type reachable for exactly one MINOR version, and is deleted in
    the next.
*   **Interface Compliance:** Add compile-time checks for non-standard interfaces.
    ```go
    var _ InterfaceName = (*Type)(nil)
    ```
## Naming & Style

### Subsystem Names
A subsystem large enough to carry a name of its own gets a nautical one (`keelson`, `leeway`, `lading`, `tally`, `portolan`); a package named for a well-known technical term (`fec`, `dsl`) keeps that term instead. Record a new house name in the table in [README § House names](./README.md#house-names) — that table is the register, and [ADR-0035](./doc/adr/0035-keelson-namespace-introduction.md) the convention.

### Interface Naming
Interface names must end with a capital `I`.
```go
type ReaderI interface { ... }
```

### Enum Naming
Enum types must end with a capital `E`. Values must be prefixed with the Type name (minus the E).
```go
type WeekdayE uint8
const (
    WeekdayMonday    WeekdayE = 1<<0
    WeekdayTuesday   WeekdayE = 1<<1
    WeekdayWednesday WeekdayE = 1<<2
    ...
)
var AllWeekdays = []WeekdayE{WeekdayMonday,WeekdayTuesday,WeekdayWednesday,...}
```

When the full type-name prefix is awkwardly long (e.g. `StaticPolySubtype*` from `StaticPolySubtypeE`), a per-enum override may be declared once on the type:
```go
//codelint:enum-prefix=Subtype
type StaticPolySubtypeE uint8
const (
    SubtypeNone  StaticPolySubtypeE = iota
    SubtypeBasic
    ...
)
```
The override only affects the value-prefix rule; the type itself must still end with `E`.

### Function & Method Naming

**No error suffix.** A function returning an error is named like any other; the `error` in its signature says so. A trailing `E` belongs to enum types alone ([ADR-0293](./doc/adr/0293-retire-the-e-suffix-on-error-returning-functions.md)).

**Receivers.** There is no house rule for receiver names. `inst` is a legacy convention found throughout the tree; it is neither required for new code nor a reason to rename old code.

**Prefixes.**
*   `Set` — only idempotent setters may use this prefix.
*   `Get` — getters.
*   `Is` — predicates (functions or methods returning a single `bool`).

### Opposite Pairs

Use these canonical verb pairs rather than invented synonyms, so that symmetrical operations are immediately legible:

*   Begin/End
*   Prepare/Apply
*   Start/Stop
*   Incl/Excl, Inclusive/Exclusive
*   Add/Remove
*   Create/Delete/Prune, Create/Destroy
*   Commit/Rollback
*   Src/Dest, Source/Destination
*   First/Last
*   Incr/Decr, Increment/Decrement
*   Lock/Unlock
*   Next/Prev
*   Old/New
*   Open/Close
*   Set/Get, Set/Clear, Set/Unset
*   Show/Hide
*   Up/Down
*   Attach/Detach
*   Compress/Decompress
*   Connect/Disconnect
*   Enable/Disable
*   Encode/Decode
*   Serialize/Deserialize
*   Marshal/Unmarshal
*   Inflate/Deflate
*   Enter/Leave
*   Freeze/Unfreeze
*   Head/Tail
*   Increase/Decrease
*   Input/Output
*   Ingress/Egress
*   Prolog/Epilog
*   Inbound/Outbound
*   Link/Unlink
*   Push/Pop, Push/Pull
*   Read/Write
*   Register/Deregister
*   Resume/Suspend
*   Select/Deselect
*   Send/Receive
*   Setup/Teardown

## Testing

*   **Assertions:** use `github.com/stretchr/testify` (see [Packages to Use](#packages-to-use)).
*   **Property-based testing:** use `pgregory.net/rapid` (see [Packages to Use](#packages-to-use)) for invariant and round-trip properties, and its `rapid.StateMachine` / `t.Repeat` support for stateful command sequences. Go's native fuzzing (`testing.F`) stays appropriate for byte- and string-shaped inputs and composes with rapid via `rapid.MakeFuzz`.
*   **Heavy test-only dependencies must be build-tag-gated.** If a test
    introduces a non-trivial dependency chain — containers (testcontainers-go),
    browser drivers, network harnesses, large fixture or model loaders — the
    test file must carry a custom build tag (e.g. `//go:build integration`)
    and the default `go test ./...` run must not pull those modules in. The
    [`./tags`](./tags) file lists which tags CI activates by default;
    `integration` is opt-in and only set by integration CI jobs. Rationale:
    keeps `go.sum`, the module cache, and developer build times bounded by
    what production code actually needs. See
    [§4 of ENGINEERING_PRACTICES.md](./doc/ENGINEERING_PRACTICES.md#4-tests)
    for the kafka/Redpanda case study.
*   **Test helpers shared across packages** live in regular (non-`_test.go`)
    files because Go does not export `_test.go` symbols across package
    boundaries. Name such files `*_testutils.go` or place them under a
    `…/testcmd/` subpackage so their intent is obvious despite the file
    extension. Be aware that they count as production code for `go list`
    purposes and pull their imports into the production dependency graph.

## Adversarial Code Review

> **Decided in [ADR-0131](./doc/adr/0131-systematic-adversarial-code-review.md).** The practice below — review adversarially, scaled to blast radius, with a disposition for every finding — applies now. The recording mechanics are not built: `packageprops.Review` and the review-aware `props verify` do not exist yet.

Review-critical code is reviewed **adversarially** — the reviewer's job is to refute the change, not to bless it — and the review is recorded where the next reader, human or agent, will look. Trunk-based development has no merge gate (see [Version Control](#version-control)), so the recorded review, not a pull request, is what attests that a subsystem was examined and marks when that examination has gone stale. The decision and its rejected alternatives are [ADR-0131](./doc/adr/0131-systematic-adversarial-code-review.md); the marker mechanics extend `packageprops` ([ADR-0080](./doc/adr/0080-packageprops-per-package-declarations.md)).

*   **Scope is opt-in.** A package will acquire a review obligation once it declares a `packageprops.Review` marker or is designated review-critical; the zero value asserts nothing, exactly as `Kind` does. Start with the subsystems where a latent defect is expensive — leeway's pipeline stages, the nanopass passes, the FFI boundary, identity and marshalling — not every leaf package.
*   **Review adversarially, scaled to blast radius.** Run `/code-review` at a tier matched to the change (low/medium for leaf code, high/max for the review-critical core), or `ultra` for the highest-blast-radius subsystems. Every finding must carry a concrete failure scenario (inputs → wrong output); a finding without a repro is not yet actionable. Verify a finding — attempt to refute it — before acting on it.
*   **Record the review in the package's marker** (once built). Set `packageprops.Review` in `package_props.go`: the gofmt-normalized source digest the review covered, the reviewer (`code-review@<tier>` or `ultra`), the commit, the date, and a reference to the findings sidecar. The marker is the summary; the findings themselves — repros, dispositions — live in the sidecar, keeping `Props` a clean vocabulary ([ADR-0080](./doc/adr/0080-packageprops-per-package-declarations.md) §SD5).
*   **Re-review is triggered by drift** (once built). A review-aware `props verify` will recompute each marked package's normalized digest and flag the packages that have changed since their recorded review — that mismatch is the re-review signal. It is to be advisory while its false-positive rate is being bounded, and to graduate to a CI gate per the calibration lifecycle in ADR-0131. Whitespace-only churn will not trigger it; whether comment-only churn does depends on the normalization, one of the ADR's open questions.
*   **Every finding gets a disposition.** Close each finding as fixed, accepted-risk (with the reason), or wontfix (with the reason); an open finding is tracked debt, not a silent omission. A re-review confirms the fix landed — the marker's digest advances only when the reviewed source does.

## Documentation
*   **Self-documenting code:** Do not document obvious methods or fields.
*   **No Tautologies:** Do not repeat literal values in comments.
*   **Numeric Literals:** Use the most readable syntax (Hex, bitshifts, `_` separators).

```go
var OneMillion = 1_000_000
var MagicHeader = 0xdeadbeef
var OnePiB = 1*1024*1024*1024*1024*1024
var Mask = (uint32(1)<<4)-1
```
*   **Invariants:** Explicitly document assumptions about the runtime environment (e.g., "Assumes Little Endian").
*   **No change narration:** a comment describes the code as it is, not how it got there. *Previously*, *now*, *was changed to*, *added for* — and any mention of the session or request that produced the change — belong in the commit message, where they stay true.

## ADR References

When code implements, enforces, or is shaped by an Architecture Decision Record
([doc/adr](./doc/adr/)), it **must** cite that ADR by its `ADR-NNNN` marker in a doc comment on the package, type, or
function the decision governs. Where the decision is decomposed — phases, cuts,
milestones, sub-decisions — pin the specific part with the `§` qualifier the ADR
uses (`§SD3`, `§M2`, `§4`), so the reference states *which* part of the decision
the code realises, not merely that the ADR exists.

```go
// Package capslock is the CLI wiring for the ADR-0026 §SD10 capslock
// cap-vs-manifest cross-checker.
```

The bare `ADR-NNNN` form (zero-padded, four digits) is canonical; a prose link to
`doc/adr/NNNN-…` also counts. Cite wherever a reader needs the decision to follow
the code — typically the package doc comment and the central types/functions —
not on every line that touches the area.

Rationale: these markers are the evidence [`boxer adr`](./doc/howto/adr-overview.md)
reads to gauge each ADR's *implementation degree* — how many files cite it, across
how many packages, pinned to which sections — and crosses it against the
front-matter `status`. A decision built without a marker reads as un-built; a
marker without its `§` qualifier loses per-section fidelity. The citation is what
makes the decision↔code mapping queryable instead of tribal knowledge.

## Portability
Microsoft Windows is not a target runtime.
Nevertheless, use stdlib functions aiming at writing portable code where it helps to capture intent and semantics. For example: Use `filepath` to manipulate paths.

## Entry Points

Do not add ad-hoc `main()` functions for new utilities, linters, or compile-time code generators. Register them as subcommands under an existing entry point — in boxer this is `./public/app/main.go`, invoked via `./boxer.sh` — so that build tags, flags, the environment-variable registry, and observability wiring are shared.

`github.com/urfave/cli/v3` ([ADR-0294](./doc/adr/0294-urfave-cli-v3-for-every-cli-surface.md)) is mandatory for every CLI surface, including small internal tools: utilities, linters, compile-time code generators. Even one-off commands expose their flags as `cli.Command` definitions; this keeps `--help` output, flag parsing, and registry-derived flags (`envcli.Flag`) uniform.

## Configuration

### Environment Variables
Use of the `public/config/env` registry is **mandatory** for every environment variable consumed by the codebase. Direct access via `os.Getenv`, `os.LookupEnv`, `os.Environ`, or `syscall.Getenv` is prohibited (a lint test enforces this).

Each variable is declared once as a package-level value, which registers a `Spec` process-globally and returns a typed handle:

```go
var LogLevel = env.NewString(env.Spec{
    Name:     "BOXER_LOG_LEVEL",
    Category: env.CategoryObservability,
    Default:  "info",
    Usage:    "zerolog level (trace|debug|info|warn|error)",
})
```

Read the value through the handle (`LogLevel.Get(ctx)` / `LogLevel.Lookup(ctx)`); derive CLI flags with `envcli.Flag(LogLevel)` (`public/config/env/envcli`); set one in a test with `envtest.Set(t, LogLevel, v)` (`public/config/env/envtest`). The core package links neither the CLI library nor `testing`, so a library that only reads variables does not either ([ADR-0394](./doc/adr/0394-library-packages-do-not-import-the-app-platform.md)). Rationale: a single registry yields discoverability, typed parsing, doc generation (`boxer env gen-docs`), a commented environment file to fill in (`boxer env gen-envfile`), and prevents the lowercase-name and typo defects that motivated ADR-0009.

## Concurrency Patterns
*  **Context:** usage is mandatory for all I/O bound or long-running functions. `ctx` must be the first argument. Thread the caller's ctx down; do not root a new one with `context.Background()` inside a library to make a call compile. Where no call carries one, the owner of a lifetime hands it in at construction (an app's `app.ContextOf(mountCtx)`, a host's boot ctx), and a site that genuinely is a root says so with `//boxer:lint disable=CS020 reason="…"`. Codelint `CS020` reports an exported function under `public/` that roots a context or calls an I/O verb without taking a ctx; its baseline only shrinks ([ADR-0395](./doc/adr/0395-io-takes-a-context.md)).
*  **Mutexes:** `sync.Mutex` must be a value type in the struct (not a pointer to a mutex) and zero-valued usage must be valid.
*  **Atomics:** Prefer `sync/atomic` types (e.g., `atomic.Int64`) over `atomic.LoadInt64(&val)` for type safety (Go 1.19+).

## Zero Values
Structs should be usable with their zero value (`var x MyStruct`) whenever possible.
If initialization is complex, a `New()` constructor is mandatory and the struct fields should be unexported to prevent invalid states.

## Iteration
Use the `iter` package to expose collections of data. This is preferred over returning slices (which forces allocation) or exposing internal slice fields (which breaks encapsulation).

This is particularly mandatory when traversing **Struct-of-Arrays (SoA)** storage to assemble "views" of the data on the fly.

### Naming
When a type exposes a single iterator, use one of the canonical method names:
*   `All()`: Iterates over all items.
*   `Values()`: Iterates over values (if distinct from `All`).
*   `Keys()`: Iterates over keys/indices.
*   `Backward()`: Iterates in reverse order.

Types that legitimately expose multiple distinct iterators (e.g. a graph store with `LiveChildren`, `ForwardEdges`, `BackwardEdges`, `DeletedPartitionMembers`) should use domain-describing method names instead — the canonical quartet is for single-collection-per-receiver cases. A name an interface fixes (`recordstore.ExecutorI`'s `QueryArrow`) is exempt: the implementer did not choose it (codelint CS010 recognises an implemented interface declared in the package or a direct import).

### Error Handling in Iterators
If an iteration can fail (e.g., I/O during traversal), use `iter.Seq2[V, error]`.
```go
for item, err := range inst.StreamItems() {
    if err != nil {
        // Handle error
        return
    }
    // Process item
}
```
### Implementation
Implement iterators as methods returning the sequence function. Ensure the `yield` function is called correctly to support early breaks (break in the caller's loop returns false to yield).

### Example
```go
type UserStore struct {
    ids   []uint64
    names []string
    ages  []uint8
}

// All allows iterating the SoA storage as a unified view.
func (inst *UserStore) All() iter.Seq2[uint64, UserView] {
    return func(yield func(uint64, UserView) bool) {
        for i, id := range inst.ids {
            // Construct the view on the stack
            v := UserView{
                Name: inst.names[i],
                Age:  inst.ages[i],
            }
            if !yield(id, v) {
                return
            }
        }
    }
}
```
