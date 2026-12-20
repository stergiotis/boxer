---
type: adr
status: accepted
date: 2026-07-27
reviewed-by: "p@stergiotis"
reviewed-date: 2026-07-27
---

# ADR-0146: leeway marshall — the component read contract

## Context

leeway's wire carries, per entity, a multiset of attributes keyed by
`(section, membership)`. The ECS reading of that wire — the one
[ADR-0075](0075-leeway-typed-component-views.md) adopted — wants
`entity → set of components`, where a component is a named bundle of
attributes. Component identity is **not** on the wire. So wire → components is
a projection, not a function, and it can alias: two components that claim the
same `(section, membership)` slot are indistinguishable on read.

That much is deliberate and follows from the model. What is not deliberate is
that each read surface improvised its own response to it.

### The measured asymmetry

Write-side correctness is decided **statically and locally**: from a DTO's own
tags plus the target DML's method set. `PlanBuilder.Finish` runs seven
whole-DTO checks and the generic `Validate` preflights the method set before
the first row. Read-side correctness additionally depends on what *else* is in the
row, on the caller's membership `lookup`, and on which reader it goes through.

Stated as one invariant: **every non-tuple field writes at most one attribute
per `(section, membership)` per row, and the read path accepts any number.**
The dynamic-membership tuple ([ADR-0103](0103-leeway-marshall-dynamic-membership-tuples.md)
/ [ADR-0109](0109-leeway-marshall-multi-membership-ref-tuples.md)) is the
sanctioned N-attribute spelling and correctly owns its section exclusively. The
distinction between the two exists in the model and is unenforced on read.

Measured against a row carrying two attributes under one membership:

| reader shape | `marshallreflect` | marshallgen `ReadRow` | readback SQL |
|---|---|---|---|
| mandatory scalar | error | error | `countEqual(…) = 1` in `Validator`; `Projection` takes the first |
| `option.Option[T]` | **silently absent** | error | `countEqual(…) <= 1`; `Projection` takes the first |
| container `[]T` | **silently concatenated** | concatenated (documented) | `countEqual(…) = 1`; `Projection` takes the first |

Three surfaces, three behaviours, two of them silent. A wrong `lookup` id is
silent for `Option` and container fields on every Go path.

### The decision record already contains the answer, three times over

- [ADR-0066](0066-leeway-dql-clickhouse-readback-generator.md) defines the
  complete contract as three artefacts — **Presence** (cheap, necessary, not
  sufficient), **Validator** (the exact conformance check), **Projection** (the
  decode) — and builds it. For ClickHouse SQL only.
- [ADR-0075](0075-leeway-typed-component-views.md) specifies the ECS vocabulary
  — `Detect` returning `Absent | Approximate | Exact`, `RequiredSections`,
  `SectionSpec` — and the one-sided guarantee that Approximate is necessary for
  Exact and never the reverse. None of it was built; the shipped `RendererI` is
  `Kind() / Title() / Render()`, and the demo hard-codes which components a row
  carries. The ADR's Consequences claim a hand-written leeway-side Presence
  helper exists; it does not.
- [ADR-0073](0073-leeway-membership-role.md) E1 settles the selection rule: "on
  the read side only primary memberships are discriminative". The
  `membershiprole` classifier is consumed by `card`, `table2_emitter` and
  `membership` — never by `marshall/` or `recordstore/`. In the codec every
  membership discriminates, annotations included.

So this ADR adds little new model. It builds the read half that three accepted
ADRs specified and only one delivered, in one back-end.

## Design space (QOC)

**Question.** How should a component's read be made sound when component
identity is absent from the wire?

**Options.**

- **O1 — Put component identity on the wire.** A per-attribute component tag,
  so selection becomes a function.
- **O2 — Derive a read contract from the Plan and enforce it everywhere.**
  Lift ADR-0066's Presence / Validator / Projection to a back-end-neutral
  derivation; every reader consumes it.
- **O3 — Per-field tolerance vocabulary.** A `,shared` tag flag by which a
  field declares that it expects to coexist, plus a fold (first / last /
  concat).
- **O4 — Leave the codec; document that callers must run the SQL validator.**

**Criteria.**

- **C1 — Realizes decisions already accepted** rather than adding model.
- **C2 — Uniformity** across the four read surfaces.
- **C3 — Wire compatibility** — no format change, no migration.
- **C4 — ECS legibility** — does the archetype become inspectable per entity?
- **C5 — Blast radius** on existing DTOs and generated code.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | −− | ++ | −  | +  |
| C2 | +  | ++ | −  | −− |
| C3 | −− | ++ | ++ | ++ |
| C4 | ++ | ++ | +  | −− |
| C5 | −− | −  | −  | ++ |

O2 wins on every criterion except blast radius, and its blast radius is bounded
by the phasing in §Scope. O3 was the first sketch in design dialogue and was
dropped once ADR-0073 E1 surfaced: role already distinguishes identity-bearing
from annotating memberships, so a new tag flag would be a second, parallel
vocabulary for a distinction the model has.

## Decision

**D1 — The read contract is a derivation from the Plan, computed once.** A
`ReadContract` names, for each `(section, membership)` slot a kind claims, the
membership channel and the **arity** the writer guarantees: exactly one
attribute for a mandatory scalar or a container (a container attribute carries
N *values*, not N attributes), zero-or-one for `option.Option[T]`, and
unbounded for a tuple-owned section. Every back-end derives Presence /
Validator / Projection from it instead of re-deriving from Go shape. The
readback generator's `presenceSet` / `countEqual` logic is the reference
implementation and moves up; `ReadContract` lives in `mappingplan`, which is
already the neutral foundation every target imports
([ADR-0074](0074-leeway-marshall-package-layout.md)).

**D2 — `PresenceE` and `Detect` are built, as ADR-0075 specified.**
`Detect[T](readers, i) PresenceE` returns `Absent` when no claimed slot is
populated, `Approximate` when Presence holds, and `Exact` when Presence and
Validator both hold. One refinement to ADR-0075: `Exact` is decided **without
decoding values** — conformance is an arity question, and conflating it with a
successful unmarshal made the check more expensive than it needs to be and hid
decode failures inside a detection result. `ReadComponent[T]` is Detect
followed by Projection; `Unmarshal` becomes the batch form, requiring Presence
on every row through the arity gate's minimum bounds. For an all-optional kind
those bounds are vacuous — a row populating nothing decodes to the zero value,
where `Detect` reports `Absent` — so distinguishing absence is
`ReadComponent`'s job, not `Unmarshal`'s.

**D3 — Selection is role-filtered, realizing ADR-0073 E1.** Only primary
memberships discriminate; secondary memberships annotate the attribute a
primary one located, and must not pull a value into a field. The codec takes a
`membershiprole.ClassifierI` the way it already takes a `LookupI`.

*A caveat that must not be lost:* the shipped `DefaultClassifier` marks primary
by a path prefix (default `/`), under which ordinary DTO memberships —
`health`, `battery` — classify as **secondary**. It is therefore not a safe
default here. The codec's default is a nil classifier meaning *all
memberships primary*, which is exactly today's behaviour; the section
use-aspects `AspectSectionMembershipsAllPrimary` / `…AllSecondary` short-circuit
it as ADR-0073 F intends. Role filtering is inert until an application supplies
a policy.

**D4 — Arity is enforced uniformly on read.** A surplus attribute on a claimed
primary slot is an error on every read path. This closes the silent
concatenation, the silent `Option` absence, and the SQL projection's
first-match — the three rows of the table above become one behaviour.

**D5 — Overlap is expected; the registry catalogues, it does not police.** A
fact is not written once by one owner. Later stages fuse, enrich and aggregate
entities — event-sourcing rules and similar — and those stages are not aware of
every component in the system. No process holds the global component
vocabulary, so nothing can decide that two kinds claiming one
`(section, membership)` slot is a mistake, and refusing it at declaration time
would forbid exactly the composition the pipeline exists to perform. **Detecting
overwriting components is a non-goal.**

A component registry therefore holds contracts and answers questions —
which kinds are known, which sections and slots they touch, and (via
`ArchetypePresence` over per-kind `Detect` verdicts) which of them a row
carries. That last question is the one that matters under fusion, because it is
answerable by a stage that knows only its own components and ignores every
attribute it does not claim. An archetype is a set of registered kinds.

*An earlier cut of this decision made slot disjointness a registration law. It
was wrong on the premise above and is retracted; the registry keeps only the
reporting surface (`Sections`, `SlotClaims`).*

The per-DTO uniqueness guard is a different thing and stays, because it is
decidable: within ONE DTO, two fields claiming one slot is unambiguously an
authoring error. It was keyed on `membership + "\x00" + column`, **not** scoped
by section, so it rejected a DTO declaring `tag,symbol` alongside
`tag,u64Array` — unambiguous on read, because the two sections have separate
readers. The key becomes section-scoped.

**D6 — One section FRAME per entity, shared by every contributor; ADR-0070 D3
is retracted.** ADR-0070 D3 states that sections may repeat across DTOs in one
entity, producing two `BeginSectionFoo`…`EndSection` cycles. No generated DML
supports this: `BeginEntity` calls `beginSections()` once, `EndSection` returns
the section to `Initial`, and nothing reopens it, so a second visit fails with a
bare `invalid state transition`. It was only ever exercised against a recording
mock with no state machine.

Since D5 makes overlap normal rather than exceptional, the write path has to be
able to express it. `RowComposer` buffers each DTO's per-section attributes and
writes them at `CommitRow`, one frame per section carrying every contribution in
call order. Making sections re-enterable in the DML would also work and is
rejected as far more invasive — it changes every generated DML's state machine
and per-section attribute counter to reach the same wire.

The cost is error timing: a failure inside the attribute emit surfaces from
`CommitRow` rather than from the `AddSections` call that supplied it, and names
the section. Everything decidable from the DTO alone — an unresolvable plan, a
non-struct row — is still reported by the call that passed it.

`RowComposer.AddSingleValueAttributes` / `AddMultiValueAttributes` are removed.
They ordered a section's attributes by RUNTIME cardinality across two passes,
which requires visiting a section twice; any section holding fields of both
classes broke them. The ordering they produced was never an accepted decision —
[ADR-0071](0071-leeway-value-and-emission.md) C1 asks only for a STATIC
scalar-before-container partition, which is untouched — and reinstating it loses
either way: sorting at runtime in the reflect front-end alone breaks the
byte-parity invariant with marshallgen's `BuildEntities`, and matching it in
codegen changes the wire for existing data to satisfy no consumer.
[ADR-0101](0101-leeway-marshall-mixed-shape-sections.md)
D7, which named the two passes, is superseded there.

### Scope and phasing

- **M1 — `ReadContract` derivation + `PresenceE` / `Detect`.** ✓
- **M2 — arity enforcement** in `marshallreflect.Unmarshal` and marshallgen's
  `FillFromArrow` / `ReadRow`. ✓ Landed in two parts, because the codegen half
  regenerates 44 artefacts and its diff had to stay separable from the runtime
  half: **M2a** the reflect decode, **M2b** the two emitters.
- **M3 — the registry + the section-scoped uniqueness key.** ✓ Re-cut once D5
  changed: the disjointness law it originally shipped is gone.
- **M4 — role filtering**, inert by default. ✓ Reflect front-end only:
  generated codecs resolve memberships to package-level `kindXxx` vars at init
  and take no per-read policy, so giving them a classifier means a signature
  change across every generated codec. With the default the two front-ends
  agree exactly, so the asymmetry only exists for a caller that opts in; taking
  it to codegen waits for a consumer.
- **M5 — the shared section frame** and the two-pass removal. ✓ One
  correction to D6 as first written: the runtime-cardinality ordering is
  **dropped**, not folded into the section frame. D6 records the two-horned
  reason (byte parity, wire stability) and the ADR-0101 D7 supersession.
- **M2c — the ClickHouse artefacts take their arity from `ReadContract`.** ✓
  Pulled forward out of Deferred once M1 showed the divergence was a defect,
  not just an inconsistency.
- **Deferred** — verifying resolved `lookup` ids against the wire; archetype
  APIs beyond `ArchetypePresence`; a generated Presence prefilter, which
  ADR-0075 already deferred to ADR-0066's codegen.

M1 corrected one premise of that first deferral. It was written believing the
ClickHouse back-end already enforced the contract correctly, so moving it would
be consolidation rather than a fix. Measuring the write path showed otherwise
for **non-Option container fields**: a `[]T` or `*roaring.Bitmap` field emits
**zero** attributes when empty — `marshalContainer` splices it — so its arity is
`[0..1]`, but the generator treats every non-Option field as mandatory and emits
a presence literal plus `countEqual(…) = 1`, i.e. `[1..1]`. A row whose
container field is legitimately empty therefore fails the Presence and Validator
its own kind generates. The Go read paths accept it, so the two back-ends
disagree about the same row.

M2c fixed it: `Generate` derives the contract and reads each slot's arity from
it. Landing that surfaced a second problem the ADR had not anticipated —
dropping the container's presence literal left an all-optional kind with **no**
presence terms, so its `Filter` matched every row and the store's
`Scan<Component>` would have returned everything. `ReadContract.Verdict` does
not have that hole: it reports a row populating nothing as `Absent`. So Presence
now falls back to the **disjunction** of the kind's slots when none is required,
which is the SQL reading of `Verdict`'s `populated`. Recorded on
[ADR-0066](0066-leeway-dql-clickhouse-readback-generator.md), whose Presence
this narrows from "necessary for conformance" to "necessary for carrying the
kind" — the two differ only for all-optional kinds.

M2 turned up a second thing worth recording, about the artefacts rather than
the design. The committed `.out.go` codecs had fallen behind marshallgen:
regenerating with an unchanged emitter produced a 24-file diff (`KindVar`
naming, an ADR-0100 SD6 doc comment, the `AddSections` surface). Proving the
generators reproduce their own output *before* changing them is what kept M2b's
diff readable, and is worth doing again for M5. At the time
`scripts/dev/generate.sh` drove only the keelson codecs — the `--target=anchor`
codecdemo set and the test-driven recordstore / ecsdemo regenerations lived
outside it, which is how the drift went unnoticed. Closed the same day: every
codec family now regenerates from that one script, the formerly out-of-band
families via package-local `//go:generate` directives its final sweep picks up.

## Alternatives

Beyond the QOC matrix:

- **Make sections re-enterable** rather than retracting ADR-0070 D3. Rejected
  for now: it changes the generated DML's state machine and every DML's
  per-section attribute counter, to serve an API with no consumers. If a
  consumer appears, this is the ADR to supersede.
- **Compute role statically into the Plan** instead of taking a classifier.
  Rejected: ADR-0073 F places role at the value level deliberately, because one
  membership kind-slot may hold both roles by name, and a schema-level role
  field cannot express that.
- **Make `Detect` decode** (ADR-0075's literal "exact = a typed unmarshal
  succeeds"). Rejected per D2: it makes detection cost a decode and folds
  decode errors into a presence verdict.

## Consequences

### Positive

- One definition of the read contract, consumed by every back-end, instead of
  four independently drifting ones.
- The three silent-corruption modes measured above become errors.
- The archetype becomes inspectable per entity: a catalogue of contracts and a
  `Detect` per kind, answerable by a stage that knows only its own components.
- The over-broad per-DTO uniqueness key stops rejecting valid DTOs.

### Negative

- D4 is a behaviour break for any reader that relies on today's container
  concatenation. The parity corpus and the round-trip suites are the detector;
  no in-tree consumer is known to depend on it, and a third-party producer that
  legitimately emits several attributes under one membership must move to a
  tuple section.
- Removing the two-pass `RowComposer` methods is an exported-API removal, even
  though nothing outside tests calls them. `RowComposer` also buffers its
  sections now, so an emit error surfaces from `CommitRow` rather than from the
  `AddSections` call that supplied it.
- Role filtering adds a second optional policy object alongside `LookupI`, and
  ADR-0073's own consequence applies: two consumers with different classifiers
  key differently.

### Neutral

- No wire format change; `ReadContract` is derived from what the Plan already
  carries.
- ADR-0075's renderer registry is unaffected — it consumes decoded values and
  gains a detection source it currently lacks.

## Status

Accepted on 2026-07-27.

Implementation status (2026-07-27): **M1–M5 built**, and the first consumer is
wired — `componentview` detects a row's components off the wire through `Bind` /
`Binder`, live-verified in the widget tour
([ADR-0075](0075-leeway-typed-component-views.md)'s dated update). Two decisions
were re-cut during implementation and their earlier form is recorded where it
was wrong rather than removed: **D5** dropped a slot-disjointness registration
law once it was clear no process holds the global component vocabulary — facts
are fused and enriched by stages unaware of every component, so detecting
overwriting components is a non-goal — and **D6** turned from refusing
overlapping section writes into supporting them through a shared, buffered
section frame.

Deliberately not done, and not gating acceptance: role filtering (D3) reaches
the reflect front-end only, since generated codecs resolve memberships to
package-level `kindXxx` vars at init and take no per-read policy; the
ClickHouse artefacts are re-derived from the contract (M2c) but the remaining
deferred items in §Scope stand, notably verifying resolved `lookup` ids against
the wire.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way)
for the edit-policy tiers.

## Updates

### 2026-12-20 — a partial row is an error in `ReadRow` and reaches `Scan`

`PresenceAbsent` above folds two observations together: a row carrying none
of a kind's slots, and a row carrying some of them but lacking a required
one. `Detect` keeps that verdict. The generated `<Kind>ReadRow` no longer
does: a row with none of the kind's slots is `(zero, false, nil)`, and a row
with some but not every required slot is an error that names the absent
slots as `section@membership`. Required means `Slot.Required()`, except a
dynamic-membership tuple, whose absence no literal identifies. A const slot
counts like any other: a carried const marks the component present, and a
missing one is an absent slot rather than "not this kind", as D4's ReadRow
tail had it.

The ClickHouse lane gains a fifth artefact, `Partial`: the row carries one of
the kind's slots (the disjunction `Verdict` calls `populated`) and not every
required membership. It uses built-ins only and is empty when no row can be
partial. `Filter` keeps its meaning — the exact check a SQL author embeds —
and a generated store's `Scan<Kind>` and `ScanLive<Kind>` read
`Filter OR Partial`, so a partial row reaches the decode and ends the scan
with the error instead of being dropped by the WHERE
([ADR-0100](0100-recordstore-generated-leeway-clickhouse-store.md), update of
the same day). Rows that carry every required membership but fail the
Validator (surplus, a const of another value) are still not selected.

Two components claiming one slot (D5) now meet this rule: a row of one kind
that carries only the slot it shares with another reads, for the other kind,
as a partial row. Under a generated store's disjoint-sections precondition
that cannot happen; elsewhere it is an error to fix in the model, not a row
to skip.

### 2026-10-12 — a tuple slot on a shared section counts what it claims

D1's "unbounded for a tuple-owned section" assumed the tuple's section held
nothing else. ADR-0326 §SD4 lets kinds share a tuple's section, so `Detect`,
`DetectContract` and `ReadComponent` now count and decode only the attributes
a tuple slot claims: a dynamic tuple those carrying a membership on one of
its channels (`Slot.TupleChannels`), a static nested section those carrying
its membership. On a section the tuple has to itself the count is unchanged.
`Unmarshal` keeps ADR-0103's rule that a tuple owns its section.

### 2026-08-15 — the Context's collision table is a pre-D4 measurement

The three-row table in the Context ("Measured against a row carrying two
attributes under one membership") records what the three surfaces did *before*
this ADR: scalars errored, `Option` went silently absent, containers silently
concatenated. D4 is the decision that ended that split, so the table has
described history since the day this ADR was accepted — and reads as current
behaviour to anyone who finds it without also finding D4.

Current behaviour, for a reader arriving here: arity is uniform on every path.
A surplus attribute on a claimed slot is an error in `marshallreflect`, in the
generated `ReadRow`, and in the readback `Validator`; the `Projection` alone
still takes the first match, which is why a projection is only as trustworthy
as the Filter beside it. Since ADR-0183 D5 the same uniformity covers the
value-count rung: an attribute carrying more than one value under a `,unit`
field is refused on all three.

The executable statement of the contract is
`marshallreflect_test/failure_modes_test.go` and its neighbours; the ADR
remains the record of why (ADR-0183 D7).

### 2026-07-27 — the lookup-vs-wire deferral resolves to a diagnosis, not a check

§Scope deferred "verifying resolved `lookup` ids against the wire". Attempting
it showed why it had been easy to defer: **it cannot be a check.**

A ref-channel membership rides the wire as a bare `uint64`; the name lives in
the registry the `LookupI` wraps. A reader whose lookup maps a name to a
different id than the writer used therefore asks for an id that is not present,
and observes exactly what an absent component observes. For a mandatory scalar
D4's arity gate already catches it. For an `Option` or a container, zero
attributes is a legal state — so the field reads empty and the contract has
nothing to object to. Under D5's fusion model a component genuinely may be
absent from every row, so the two cases are not merely hard to separate, they
are identical observations. Verifying against the registry instead would compare
the thing already assumed correct.

What ships is the honest form:

- **`InspectLookup[T]`** reports, per slot, the id the lookup resolved and how
  many attributes it matched, alongside the distinct memberships each claimed
  section actually carries — including ones the kind does not claim. A slot
  resolving to 92 while its section carries only 2 is then visible in one call.
  `LookupReport.Suspect()` narrows to slots that resolved, matched nothing, and
  sit in a populated section, and is documented as a heuristic with a test
  pinning the false positive it admits: honest absence in a section other
  components populate looks the same.
- **The arity gate's under-population error now names what the section held**,
  so the most common symptom explains itself without a second run. Collected on
  the error path only.

This closes the deferral by resolving it rather than by building it: the
remaining silence for `Option` and container slots is a property of the wire
format, not a gap in the contract, and is now documented as such at
`lookupinspect.go`.

## References

- [ADR-0066](0066-leeway-dql-clickhouse-readback-generator.md) — Presence /
  Validator / Projection, the reference implementation this generalises.
- [ADR-0070](0070-leeway-entity-assembly.md) — entity assembly; D3 retracted by
  D6 here.
- [ADR-0073](0073-leeway-membership-role.md) — membership role; E1's read-side
  rule realized by D3 here.
- [ADR-0074](0074-leeway-marshall-package-layout.md) — where `mappingplan`,
  `goplan` and the two front-ends sit.
- [ADR-0075](0075-leeway-typed-component-views.md) — the ECS component
  vocabulary; its detection half built by D2 here.
- [ADR-0100](0100-recordstore-generated-leeway-clickhouse-store.md) — the
  presence-gated `ReadRow` component read this consolidates with.
- [ADR-0103](0103-leeway-marshall-dynamic-membership-tuples.md) /
  [ADR-0109](0109-leeway-marshall-multi-membership-ref-tuples.md) — the
  sanctioned N-attributes-per-membership spelling.
- [`../../public/semistructured/leeway/marshall/clickhouse/readback/`](../../public/semistructured/leeway/marshall/clickhouse/readback/)
  — the artefact generator.
- [`../../public/semistructured/leeway/membershiprole/`](../../public/semistructured/leeway/membershiprole/)
  — the classifier D3 consumes.
