---
type: adr
status: accepted
date: 2026-11-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0396: The app contract a host promises: identity, registration, context capabilities, subjects

## Context

An app is a manifest and an `AppI` implementation registered during package initialisation ([ADR-0026](./0026-app-runtime-and-capability-subjects.md)). Several parts of that contract were implicit, and each failed quietly when an app in an external module relied on it:

- **Identity.** Persisted state subjects (`runtime.persist.{alias}.*`), workstatelet documents, and window-host catalog lookups key an app by an alias derived from the last path segment of its ID. Two apps whose IDs share a final directory name in different modules collide, and renaming an app's directory orphans every stored value belonging to its users.
- **Registration.** `app.Register` and `app.RegisterFactory` logged a warning and dropped the app on error. A failing operations catalog was withdrawn with a warning. Other registries panicked in `init`, returned an error the caller logged, or silently replaced an earlier entry. A mistake in a downstream module's manifest showed up only as an app missing from the launcher.
- **Context capabilities.** Window focus, close requests, operation gestures, lifetime scopes, and mount values were optional interfaces discovered by type assertion on the context. Every production host implemented all of them, so type assertions bought nothing, and any wrapper context (such as a host embedding a pane with its own storage) hid all of them.
- **Subjects.** Runtime services used about eighteen unrelated subject roots (`llm.`, `adhoc.`, `fs.`, `task.`, `watchbill.` beside `runtime.`). Wildcard constants did not match their own families, no root was reserved for external modules' services, and manifests declared capabilities with hand-written subject literals.
- **Scenes.** A scene host selected the ClickHouse persist backend like any interactive host, so scene runs wrote into the operator's personal state unless an app added its own guard.
- **Conformance.** The automated checks that verify in-tree apps (headless framing, help corpus validation, widget contracts, capslock) ran only over this repository.

## Decision

We make the host contract explicit, fail-fast, and shareable across modules through nine subsidiary decisions.

### SD1 — Explicit, validated app alias ✓

`Manifest.Alias` is optional. When empty, the alias is derived from the ID using `AppIdT.DerivedAlias` (the final `/` segment with bytes outside `[A-Za-z0-9_-]` replaced by `_`), so existing apps keep their aliases byte for byte and stored state stays intact.

When set, `Alias` must be a single subject token of `[A-Za-z0-9_-]`. Hosts resolve an app's alias via `Manifest.SubjectAlias()` or `app.AliasOf(id)` (falling back to `DerivedAlias` for unregistered IDs). Registration rejects a duplicate alias and names both conflicting app IDs. External modules can prefix aliases (for example `acme_play`) to prevent collisions, and an app whose directory is renamed sets `Alias` to its former alias so user state survives the rename.

### SD2 — Registration fails loudly ✓

Any failure during package-initialisation registration is recorded in [`public/keelson/runtime/registration`](../../public/keelson/runtime/registration/registration.go). Every host (`hostboot.Boot` and the browser tab host) refuses to start while any failure is recorded and lists every failure together.

This collector covers the app registry (invalid manifest, duplicate ID or alias, operations catalog failing validation, or operations declared on a singleton registration), launch-kind probes, HTTP egress destinations, host services, and notebook renderers. Registration never panics and never replaces an earlier entry. If a manifest declares operations whose constructed instance does not implement `OperationsAppI`, `Registry.Open` refuses to open it, since that is the first point where the instance exists.

### SD3 — Topics stay a closed vocabulary, extended by registration ✓

External modules add topics during package initialisation via `app.RegisterTopic`. A duplicate topic, a malformed token, or a topic exceeding the launcher's filter width is recorded as a registration failure. `app.Topics()` returns the vocabulary in display order: built-in topics first, followed by registered topics in registration order.

### SD4 — Context capabilities are methods ✓

`MountContextI` gains `Lifetime()` and `MountValue(key)`. `FrameContextI` gains `WindowFocused()`, `CloseWindow(reason)`, and `OperationGesture(op, args)`, and drops `EguiScope()`. Every method documents its absent result (nil scope, nil value, focused, not asked, or refusal).

The optional interfaces (`LifetimeI`, `MountValuesI`, `WindowFocusI`, `WindowCloseI`, `OperationsGestureI`) and helpers (`LifetimeOf`, `MountValueOf`) are removed. A wrapper context embeds `MountContextI` or `FrameContextI` so it forwards methods added later, such as `RenderStage` and `StageResult` from [ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md). Test fakes embed `*app.StaticMountContext` or `*app.StaticFrameContext`.

`app.ContextOf` remains a free function over `Lifetime()` because its result is derived; making it a method would force every implementer to re-derive it. The column-width store reaches an app through `MountValue` under a key owned by `colwidth`, because `colwidth` imports `app`. Type assertions remain only for optional interfaces an app implements (`PausableAppI`, `OperationsAppI`, `OperationsAsyncI`, `WorkingsetComposerI`, and `MenuBarAppI` from [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)) and for host-side bus capabilities.

`app.OperationCall.Context()` propagates the appropriate execution context to operation handlers:
- A query or external read runs under the request's own context.
- A command queued by an agent runs under the window's lifetime with the request's values (its call identity), because the request already completed before the command ran.
- A user gesture runs under the window's lifetime.

### SD5 — Dead members removed ✓

`FrameContextI.EguiScope`, `Manifest.BackgroundTickHz` (along with its `keelson('apps')` column and carousel list column), and `SurfaceHints.ScreenshotStage`, `ScreenshotFlags`, and `ScreenshotFlagsE` are removed. Documentation in [`public/keelson/runtime/app`](../../public/keelson/runtime/app/app.go) states the active contract directly without milestone history.

### SD6 — Unified subject grammar, validated at registration ✓

Every capability pattern declared in a manifest begins with one of three roots:
- `runtime`: services defined by this module (`runtime.<service>.…`), keeping each service's existing sub-name (for example `llm.complete` becomes `runtime.llm.complete`) so migrating modules rename mechanically.
- `app`: subjects owned by an app (`app.<alias>.…`, including operation subjects `app.<alias>.<instance>.op.<name>`).
- `ext`: reserved for services defined by external modules (`ext.<module-token>.<service>.…`).

`_INBOX` belongs to the transport and is rejected in manifests. `ValidateCapPattern` requires at least three tokens, forbids wildcards (`*` or `>`) in the first or second token, and rejects empty tokens, misplaced `>`, or bytes outside `[A-Za-z0-9_-]`.

[ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md) tightened manifest validation further in `Manifest.Validate` and `persist.CapsFor`:
- `Manifest.Validate` rejects patterns that reach operation subjects (`CapReachesOperationSubjects`), restricts `app.` patterns to the app's own alias, restricts `runtime.audit.` patterns to the app's own audit subject, and forbids wildcards or malformed tokens in `PersistedKeys`.
- `persist.CapsFor` injects per-key capabilities (`runtime.persist.<alias>.<key>.*`, plus `runtime.persist.<alias>.*.*` when prefix keys are declared) instead of `runtime.persist.<alias>.>`.

Every runtime service package moves under `runtime.` and exports one `…Cap(reason)` helper per capability taking the app's reason text (for example `fsbroker.DialogReadCap(reason)`), following the pattern set by `windowopen.OpenCap`. A wildcard constant covers only the family it names: `*` matches single-token verbs below its prefix (so `runtime.llm.*` never reaches `runtime.llm.ration.set`), and `>` appears only where everything beneath the prefix shares the same privilege.

### SD7 — Scenes never touch live app state ✓

A host launched by a scene (matching the `sceneLaunched` predicate: headless with a `scene-` component mark) always selects the in-memory persist backend. Apps need no scene guard of their own.

### SD8 — Shared conformance kit ✓

The headless frame harness moves to [`public/thestack/imzero2/egui2/egui2test`](../../public/thestack/imzero2/egui2/egui2test/egui2test.go). The app conformance kit lives in [`public/keelson/runtime/apptest`](../../public/keelson/runtime/apptest/apptest.go) and exports `MountContext`, `FrameContext`, `ManifestOK`, `HelpCorpus`, `HelpNamesCatalog`, `CatalogNotWithdrawn`, `FrameHeadless`, and `FrameAll`.

`FrameAll` mounts every windowed app and runs two frames under the discard harness, failing on duplicate widget IDs or unbalanced pops. The harness binds frames to the test goroutine, and scene hosts run with the render-goroutine check enabled. Codelint's app and context rules cover whichever module invokes the gate via `--app-prefix`, `--ctx-prefix`, and `--ctx-baseline`.

### SD9 — Bus clients as free functions plus capability helpers

A request/reply service package exports its subject constants, one `…Cap(reason)` helper per capability, and free functions taking `ctx` and `app.BusI` first. Keep a client struct only when it implements a runtime interface (`persist.Client` implements `app.StorageI`) or holds per-instance state (`task.ForApp`).

### Deferred

- **SD9 adoption across existing request/reply services.** Eight existing service packages (`headstore`, `watchbill`, `appstate`, `keelsonquery`, `llm`, `httpegress`, `agent`, `agentrun`) keep their `Client` structs until tiered `Stable`. Newer and refactored services follow SD9's free-function and `…Cap(reason)` pattern.
- **Additional gate flags and widget rules.** Gate steps for capslock with an app prefix, designlint, widget conformance with a root, and automated checks for W18 and W19 of the widget contract. Trigger: the first downstream module that requests them from its gate.
- **Wrapper detection in `CS020`.** `CS020`'s generated-store check matches by filename, so a hand-written wrapper hiding `Begin` or `Flush` behind context-free methods goes undetected; recognising it requires call-graph analysis.
- **Boot-time host slots for log and trail viewer sources.** Log and trail viewer sources keep `atomic.Pointer.Store` replacement on repeated `Register` calls: they are boot-time slots filled each time a host boots (including repeated boots inside tests), not package-initialisation registries.
- **Panic crash-loop recovery.** Breaking the crash loop described in [ADR-0386](./0386-panic-boundaries-at-runtime-owned-entry-points-and-what-the-in-process-bus-promises-a-requester.md), where a workingset saved during a panic reopens the window that panicked, is out of scope here.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported Go API: `public/keelson/runtime/app` | `Manifest.Alias`, `SubjectAlias`, `AliasOf`, `RegisterTopic`, `Topics`, `ValidateCapPattern`, `MountContextI`/`FrameContextI` capability methods, `OperationCall.Context()`, dead fields removed | `hostboot`, `tabhost`, all app manifests and test fakes, [doc/migration/2026-11-app-contract.md](../migration/2026-11-app-contract.md) |
| Exported Go API: `public/keelson/runtime/registration` | added init-time failure collector checked before host startup | `app`, launch-kind probes, `httpegress`, `hostboot`, `notebookview`, `tabhost` |
| Bus subject namespace (`runtime.*`, `app.*`, `ext.*`) | unified three-root grammar, `…Cap(reason)` helpers per service, per-key `persist.CapsFor` (tightened by ADR-0438) | runtime services, app manifests, audit queries |
| Testing API: `public/keelson/runtime/apptest`, `public/thestack/imzero2/egui2/egui2test` | shared headless frame harness and app conformance suite (`MountContext`, `FrameContext`, `FrameAll`, help and catalog checks) | in-tree and downstream app conformance tests |
| Scene host launch: `public/thestack/imzero2/scene` | `sceneLaunched` forces in-memory persist backend | scene runner and scene tests |

## Alternatives

- **Required `Manifest.Alias`.** Rejected: every manifest in every module would need an immediate edit for a value `DerivedAlias` already computes cleanly in nearly all cases, and a typo in the new field would orphan user state just like a directory rename.
- **Namespacing launch kinds at registration.** Rejected: a kind name is written into stored workingset records and launch configs as the facts vocabulary kind claimed by those bytes, so renaming orphans existing records. Two apps declaring one kind is intentional ([ADR-0361](./0361-the-playground-is-a-launch-kind-the-runtime-owns-and-the-host-resolves.md)). The harmful collision (two codecs for one kind) is rejected by the launch-kind probe registry as a registration failure.
- **Panicking in `init` on a bad registration.** Rejected: an `init` panic reports only the first failure and aborts every binary linking the package, including test binaries. Collecting failures lets a host print all of them at once and lets tests inspect a registry directly.
- **Separate `MountContextBase` and `FrameContextBase` types beside the static contexts.** Rejected: `StaticMountContext` and `StaticFrameContext` are the only concrete implementations and are already embeddable, so a second pair would differ in name only.
- **One `ClientCaps()` per service returning every capability.** Rejected: most apps need a subset of a service's capabilities, and each app supplies its own reason text.
- **One client struct per request/reply service.** Rejected for stateless request/reply services: a struct wrapping only a bus adds a constructor and a nil check without holding state, and capability declarations belong in the manifest.
- **A disposable namespace for scenes on the live persist store.** Rejected: it still writes to the operator's server and requires cleanup that a crashed scene never runs.

## Consequences

### Positive

- External modules discover alias collisions, invalid manifests, and invalid catalogs on first start, reported in a single complete list.
- Wrapper and fake contexts automatically inherit methods added later to `MountContextI` and `FrameContextI`.
- The first token of any capability pattern immediately identifies whether it targets a runtime service, an app, or an external module.

### Negative

- Consumers of renamed subjects, removed context interfaces, or removed manifest fields must migrate in step. Historical audit rows keep the old subject names, so queries spanning the migration match both names.
- A registration mistake stops the host at startup instead of silently omitting a single app.

### Neutral

- Changing an app's effective alias still orphans stored state. `Manifest.Alias` lets a directory rename preserve the old alias; it does not migrate state across alias changes.

## Migration — Tier 1

- **Breaks.** `AppIdT.SubjectAlias` becomes `DerivedAlias` (hosts call `Manifest.SubjectAlias` or `app.AliasOf`); `persist.NewClient(bus, id)` becomes `persist.NewClient(bus, alias)`; optional context interfaces and `LifetimeOf`/`MountValueOf` become methods on `MountContextI` and `FrameContextI`; `NewStaticFrameContext(mc, scope)` becomes `NewStaticFrameContext(mc)`; removed manifest and surface-hint fields; `app.AllTopics` becomes `app.Topics()`; renamed runtime subjects.
- **Path.** [doc/migration/2026-11-app-contract.md](../migration/2026-11-app-contract.md) lists the old-to-new mappings and an app author's migration checklist.
- **Regeneration.** Update the package-properties table and [`doc/SURFACE.md`](../SURFACE.md) for the new packages. Nothing crosses the FFI boundary.
- **Old API.** Removed outright without compatibility shims.

## Verification plan — Tier 1

- **Lane.** Default `go test`: registry tests, manifest validation tests (alias and subject grammar), `apptest.FrameAll` across this repository's registry, and the carousel test confirming `registration` records zero failures.
- **What would fail.** A duplicate alias, a capability pattern outside the grammar, a withdrawn catalog, or an app whose two headless frames push a duplicate widget ID fails its test; a host started with a recorded registration failure exits printing the full list.
- **Gap.** Alias collisions between modules that never link into the same binary are not detectable and need not be, because aliases are scoped per process.

## Status

Accepted 2026-12-26. SD1 through SD8 are implemented and verified. SD9 is partially adopted, with eight existing request/reply services keeping `Client` structs until tiered `Stable`. Manifest validation under SD6 was tightened further by [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md).

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0026](./0026-app-runtime-and-capability-subjects.md): the app runtime and capability subjects.
- [ADR-0158](./0158-app-classification-topics-keywords-kind.md): topics.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): the operations catalog.
- [ADR-0322](./0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md): the lifetime scope (its retention of `BackgroundTickHz` is reversed in SD5).
- [ADR-0386](./0386-panic-boundaries-at-runtime-owned-entry-points-and-what-the-in-process-bus-promises-a-requester.md): panic boundaries at runtime-owned entry points.
- [ADR-0394](./0394-library-packages-do-not-import-the-app-platform.md): library packages do not import the app platform.
- [ADR-0395](./0395-io-takes-a-context.md): I/O takes a context.
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md): `MenuBarAppI` window menu bar contract.
- [ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md): `RenderStage` and `StageResult` on `FrameContextI`.
- [ADR-0438](./0438-capability-system-unification-algebraic-bus-monotonic-authority-and-dual-lattice-exits.md): tightened manifest capability validation and per-key `persist.CapsFor`.
