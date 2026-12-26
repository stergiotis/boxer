---
type: adr
status: accepted
date: 2026-11-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0400: Image operations — declared operators that stream a new image into a tiled store and record what they did

## Context

[ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) §SD9 set three rules for operations that compute new samples: each operation produces a new plane, ignores display recipes, and declares its parameters in one place. It deferred the execution pipeline itself (operators with declared input regions, scale behaviour, border rules, and output kinds) to a separate decision. This ADR specifies that pipeline for the image engine and its integration in `apps/imagescope`.

Existing lazy image-processing libraries illustrate both demand-driven execution and the hazards of evaluating operators on downsampled pyramids:

- **Pull by region.** libvips computes only requested output regions in horizontal strips through operators that declare which input region each output region needs ([how it works](https://www.libvips.org/API/current/how-it-works.html)).
- **Reduced-scale previews can diverge from full resolution.** Evaluating an operator on a reduced pyramid level matches reducing its full-resolution output only when the operator commutes with reduction. Thresholds, rank filters, connected-component counts, and other non-linear operators do not commute, so screen-resolution previews display pixels an export never produces.
- **Reproducibility requires self-contained operation records.** Scientific image-analysis publication guidelines call for preserving workflows, versions, parameters, and regions as files ([Schmied et al. 2024](https://www.nature.com/articles/s41592-023-01987-9)). Operations that consult ambient state (active image, global options, or display stretch) cannot emit a reproducible record ([ImageJ User Guide, Image › Type](https://imagej.net/ij/docs/guide/146-28.html)).

Two properties of this engine narrow the design. Every image is resident in memory under an explicit byte bound (ADR-0374 §SD9, [ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md) §SD3). The engine also already supports progressive display: decoders stream rows into a tiled store that computes every reduced level in one pass and serves each tile as soon as it finishes (ADR-0374 §SD7).

## Design space (QOC)

**Question.** When is an operation's output computed, and at what scale?

**Options.**

- **O1**: pull per tile at the requested pyramid level, exposing the result as a tile source with a tile cache.
- **O2**: stream once at full resolution into a tiled store, producing an image whose reduced levels derive directly from its own full-resolution samples.
- **O3**: compute all full-resolution planes in memory first, then build a tiled store from them.

**Criteria.**

- **C1**: guaranteeing that every reduced pyramid level equals the reduction of the full-resolution output for every operator.
- **C2**: time to first visible pixels and cost when inspecting a small viewport.
- **C3**: peak memory overhead beyond the stored result itself.
- **C4**: operator declaration complexity and failure modes.
- **C5**: reuse of existing engine components.
- **C6**: compatibility with future out-of-core images.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 |
|----|----|----|----|
| C1 | −− | ++ | ++ |
| C2 | ++ | +  | −− |
| C3 | ++ | +  | −  |
| C4 | −− | +  | ++ |
| C5 | −  | ++ | +  |
| C6 | ++ | −  | −− |

O1 is the more general architecture for out-of-core images, but it requires classifying how every operator behaves under reduction, testing every classification, and visually flagging non-exact previews. Because all images fit in memory, O2 guarantees exact agreement between display and export by construction while accepting the cost of computing unviewed regions.

## Decision

We adopt O2. An operation applies a declared operator to named inputs with explicit parameters. It runs once at full resolution as a cancellable task streaming bands of rows into a tiled store, yielding a standard image with pyramid levels, a digest, and a provenance record of the operation. Operators never run on reduced pyramid levels.

### Subsidiary design decisions

#### SD1 — Single operator declaration ✓

Each operator declares an identifier, a version, input arity, and a parameter list (name, type, optional unit, valid range or choices, and default). UI dialogs, app catalog arguments, help text, and saved operation records all derive from that declaration. An operator reads only its explicit inputs and parameters, never a display recipe, UI selection, or global option.

#### SD2 — Inputs share one pixel grid ✓

Inputs are images or stack-selected planes sharing identical dimensions. Inputs on mismatched grids are refused; resampling one grid onto another is a separate deferred operator. Operation records identify each input by its content digest and, for stack selections, its chosen axis positions.

#### SD3 — Planning before reading samples ✓

Before reading any pixel data, an operator inspects input descriptions and parameters to produce a plan stating:
- Output dimensions, sample kind, planes and plane labels, value transform, and invalid-sample policy.
- Required input neighbourhood halo around each output band.
- Or a refusal explaining why the operation cannot run.

#### SD4 — Value-domain arithmetic with floating-point output ✓

Arithmetic runs on physical values (stored samples passed through their value transform) and writes a floating-point plane with the identity transform: 32-bit float when every input code is exact in float32, and 64-bit float otherwise. Arithmetic never wraps or saturates.

Operators that can introduce invalid samples where inputs were valid (at image borders or beside invalid inputs) also output float, because integer input kinds may have no spare code. Allowing kind-preserving operators that never create invalid samples stays deferred; the runner rejects any non-float plan.

#### SD5 — Uniform invalid-sample propagation and opt-in omission ✓

All non-finite IEEE-754 floating-point samples (`NaN`, `+Inf`, `-Inf`) are invalid samples uniformly across `imaging`, `levels`, `stats`, `tiles`, `regions`, `display`, and `ops`, alongside any value a plane declares invalid. Invalid input samples (including `±Inf`) are read as canonical `NaN`, and any non-finite operator output (including from `min`, `max`, and `clamp`) maps to canonical `NaN`.

By default, any output sample depending on an invalid input sample becomes invalid. An operator may omit invalid samples only when its declaration says so:
- `axis-stat` always omits invalid samples across its input planes (yielding invalid when none remain, except under `count`).
- Neighbourhood operators (`gaussian` and `median-filter`) declare an `invalid` choice parameter defaulting to `propagate`. An explicit `ignore` mode excludes invalid samples inside each window (renormalising Gaussian weights or taking the lower-middle valid sample for median) and yields invalid when no valid sample remains.

#### SD6 — Explicit border handling parameter ✓

Neighbourhood operators have no implicit border rule. What substitutes for pixels outside the image (either `invalid`, making affected outputs invalid, or `nearest`, clamping to the edge pixel) is a declared parameter with no silent default that alters numeric values, and the chosen rule is written into the operation record.

#### SD7 — Deterministic global first passes ✓

An operator needing whole-image statistics (such as a mean, standard deviation, or data-derived threshold) computes them in one or more dedicated passes before streaming output rows, and records the computed quantities in the operation record. Reductions follow a fixed order so repeated runs on identical inputs yield identical values.

#### SD8 — Versioned provenance record ✓

Every output image records its full provenance: operator ID and version, raw and canonical parameters, each input's digest plus its value transforms and declared invalid value (both omitted from image digests, but needed to determine sample values), first-pass global quantities, and the output digest.

The record serialises to a versioned JSON document. When an input is itself an operation result, its record nests inside the new record so the full chain back to source files stays intact. A request identity (operator, version, canonical parameters, and fully identified inputs) is known before execution starts.

#### SD9 — Band streaming and cancellation ✓

Execution writes output rows top to bottom in horizontal bands into a tiled store that the viewer can display progressively. The runner checks context cancellation between bands, and any cancelled or failed run leaves no stored result behind.

#### SD10 — Initial set of five operators ✓

The engine ships five operators exercising each part of the contract:
- `expr`: per-pixel expressions over named inputs (arithmetic, comparisons, standard math functions, and conditionals) for band ratios, spectral indices, differences, and thresholds without embedding a general scripting runtime.
- `axis-stat`: per-pixel reductions (`mean`, `median`, `min`, `max`, `sd`, or valid-sample `count`) across a sequence of planes for exposure stacks and time composites.
- `gaussian`: separable Gaussian smoothing with `sigma`, `border`, and `invalid` parameters.
- `median-filter`: square-window median filter with `radius`, `border`, and `invalid` parameters.
- `standardize`: per-plane standardisation using the image's own mean and standard deviation, exercising multi-pass global statistics.

### Milestones

- **M1 — Operator engine, tiled-store runner, record format, and five initial operators.** ✓ Implemented declarations, planning, band-streaming execution into tiled stores, versioned JSON records, and all five SD10 operators (all producing float output) in [`public/science/imaging/ops`](../../public/science/imaging/ops/doc.go). The output store is created after global first passes finish, so tiles appear once output streaming begins. In an informal single-machine check (2026-11-21), each operator over a 4096 × 4096 16-bit image took 0.3 to 1.0 s including store and pyramid construction, of which building the store alone took 0.3 s.
- **M2 — Operation catalog, parameter panel, and result lifecycle in imagescope.** ✓ Wired `apps/imagescope` to run operations from its catalog and from a UI panel generated from operator declarations, opening each result as an image linked to its provenance record. Each window holds the opened source image plus generated results (displaying one at a time) under an explicit byte budget; runs exceeding that budget are refused with instructions to drop earlier results. One operation runs at a time per window, supports cancellation without leaving partial state, and tracks progress across both first passes and output bands. Results and records persist for the window's lifetime unless saved.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported Go API: `public/science/imaging/ops` | added operator declarations, planner, tiled-store runner, records, and five operators | package tests, package-properties table, [`doc/howto/image-engine.md`](../howto/image-engine.md) |
| Operation record (JSON) | added versioned provenance document | round-trip tests and golden file per operator |
| Expression grammar | added closed per-pixel expression language | grammar tests, app help book |
| App operations and UI: `apps/imagescope` | added declaration-driven operation panel and catalog operations (`list_operators`, `plan_operation`, `run_operation`, `cancel_operation`, `list_images`, `show_image`, `drop_image`, `get_record`) | app help book, scenes |

## Alternatives

- **O1: pull per tile at the viewed pyramid level.** Deferred on C1 and C4: requires declaring and testing reduction commutativity per operator and visibly marking approximate previews. It remains the path for out-of-core images, and SD3's region-halo plan lays the groundwork for it.
- **O3: compute full planes before building the tiled store.** Rejected on C2 and C3: delays first pixels until completion and holds the full output twice in memory (raw planes plus tiled store).
- **In-place mutating operators.** Rejected by ADR-0373 §SD2: planes are immutable.
- **General scripting language for expressions.** Rejected: embedding a full interpreter widens the host trust boundary for simple per-pixel formulas. A closed grammar keeps evaluation bounded, and multi-step workflows compose operators.
- **Keep integer input kinds with saturating arithmetic.** Rejected as the default: unsigned subtraction saturating at zero silently destroys negative differences.
- **Read display stretch limits as operator parameters (`"apply the stretch"`).** Rejected: violates ADR-0373's separation of samples from display presentation. Rescaling to explicit numeric limits is an `expr` operation whose limits live in the record.

## Consequences

### Positive

- Every zoom level displays an exact reduction of the full-resolution output, matching exported samples.
- Any derived image traces back through its nested JSON record to source file digests and exact parameters.
- Implementing a new operator requires only a declaration, a plan, and a band-processing kernel.
- The viewer displays streaming operation results without special-case rendering logic.

### Negative

- Every run processes the whole image even when only a small region is zoomed in, so interactive parameter dragging on large images is slower than screen-resolution preview tools.
- Every kept result and its pyramid levels stay resident in memory until dropped; long chains retain intermediate outputs unless released.
- Float output doubles memory over 16-bit inputs and quadruples memory over 8-bit inputs.

### Neutral

- Operators that could run identically on reduced levels (such as a mean of means) still follow the single full-resolution path.
- The expression grammar adds another small domain-specific language to maintain.

## Verification plan — Tier 1

- **Lane.** Default `go test`:
  - Each operator compared against a direct reference evaluation across all input kinds, declared invalid samples, non-finite floats (`NaN`, `+Inf`, `-Inf`), and every border and invalid-handling option.
  - Band-streamed results verified sample-for-sample identical to single-band execution.
  - JSON record round-trip tests and replay runs reproducing identical output digests.
  - Cancellation tests verifying cancelled runs leave no store behind.
  - Expression grammar tests covering accepted and rejected inputs.
- **What would fail.** An operator consulting display recipes or ambient state; output varying with band height; wrapping integer arithmetic; an invalid or `±Inf` input becoming finite; an unrecorded border rule; or non-deterministic digests across repeated runs of one record.
- **Gap.** Execution latency is not gated in CI. Bit-exact determinism is checked within one compiler build because fused multiply-add instructions can alter least-significant bits, so golden digests pin only operators without FMA-sensitive arithmetic.

## Deferred

- **Demand-driven per-tile and per-level evaluation (O1)** with per-operator reduction classification. Trigger: out-of-core images or measured interactive preview latency needs.
- **Kind-preserving operators** (SD4) that cannot introduce new invalid samples. Trigger: an operator whose float memory cost outweighs adding a kind-preservation rule.
- **Physical length units for operator parameters.** All length parameters use input-grid pixels; the record reserves a resolved-value field that stays empty until a unit-bearing operator needs it.
- **Grid resampling** and multi-image operations across differing placements.
- **Operators producing masks, labels, or regions** (threshold masks, connected components, object detection), waiting on label images.
- **Multi-band linear transforms** (decorrelation stretch, PCA), which fit SD7 once their numerical specification is chosen.
- **External or model-backed operators**, recorded with model identity and version in provenance.
- **Cross-call result caching by request identity** beyond caller-held results.

## Status

Accepted 2026-12-26. All subsidiary design decisions (SD1 through SD10) and both milestones (M1 and M2) are implemented and verified, including the 2026-12-17 uniform non-finite float invalidity policy.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) §SD2, §SD8, §SD9: immutable planes, sample-domain measurements, and operator rules.
- [ADR-0374](./0374-imageview-shows-a-tile-source-and-the-decoder-streams-into-one.md) §SD7, §SD9: single-pass tiled store and memory bounds.
- [ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md) §SD1–§SD3: sample kinds, uniform invalid samples, and stacks.
