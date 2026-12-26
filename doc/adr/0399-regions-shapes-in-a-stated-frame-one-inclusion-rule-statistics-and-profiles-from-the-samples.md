---
type: adr
status: accepted
date: 2026-11-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0399: Regions — shapes in a stated frame, one inclusion rule, statistics and profiles from the samples

## Context

[ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) measures only one kind of region, a rectangle of whole pixels, and defers regions beyond a rectangle and line profiles. A person marking a star, field, cell, or transect needs points, lines, ellipses, and polygons. Programs and agents working alongside them need the same regions as values they can name, store, and return. Under [ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md), an image also has a placement and may represent one selection from a stack, so a region must state both its coordinate frame and which stack positions it belongs to.

Existing image-analysis tools show what goes wrong when these rules stay implicit:

- **Implicit coordinate frames.** A DS9 region file can omit its coordinate system (leaving interpretation ambiguous), mix units inside one shape, and lose information when converted to other formats ([DS9 regions](https://ds9.si.edu/doc/ref/region.html)).
- **Silent shape degradation.** GeoJSON has no curve primitive, so exporting an ellipse and reading it back turns it into a polygon ([RFC 7946](https://www.rfc-editor.org/rfc/rfc7946) §3.1).
- **Undocumented inclusion rules.** ImageJ documented how area and line coordinates align to pixels only in 1.52u, and several measurements shifted across versions ([release notes](https://imagej.net/ij/notes.html)). Boundary pixel rules decide every count and sum, and a small aperture measured by pixel centres differs from one measured by covered area by several percent ([photutils, aperture methods](https://photutils.readthedocs.io/en/stable/user_guide/aperture.html)).
- **Interpolated line profiles.** Sampling a line profile at arbitrary intervals between pixel centres reports values the detector never recorded.

## Decision

We add regions to the image engine as plain values combining a parametric shape, an explicit coordinate frame, a stack anchor, and metadata separate from visual style. One documented inclusion rule determines pixel membership; exact fractional-area coverage is offered separately under its own name. Statistics and profiles always use full-resolution samples under the engine's existing definitions, and every result records the exact rules that produced it.

### Subsidiary design decisions

#### SD1 — Five parametric shapes, preserved verbatim ✓

The engine supports five shapes: point, line segment, rotated rectangle, rotated ellipse (which covers circles), and single-ring polygon (with interior defined by the even-odd rule). Every shape is stored by its own parameters and is never replaced by an approximation: an ellipse read back remains an ellipse.

#### SD2 — One explicit coordinate frame per region ✓

Every region states exactly one coordinate frame: either the continuous pixel coordinates of ADR-0373 §SD3, or a placement frame named identically to the placement. There is no default frame and no mixed coordinates inside a shape.

Mapping a placement-frame region onto an image's pixel grid uses that image's placement:
- When the shape family is closed under the map, the transform is exact (an ellipse stays an ellipse under an affine map; a rectangle stays a rectangle when right angles are preserved and becomes a polygon otherwise).
- When the map is not closed for the shape, the outline is approximated as a polygon staying within a stated fraction of a pixel of the true boundary.
- On the sky, line segments and polygon edges are great-circle arcs, while rectangles and ellipses are laid out in the plane tangent at their centre (east and north). Under a gnomonic placement, every shape except an ellipse maps exactly.

Every measurement reports whether mapping was exact or approximated. A region never applies to an image whose placement names a different frame. Frames match by kind and non-empty code (or non-empty unit for physical frames); an empty code or unit is unknown and matches nothing. Because a physical frame has no origin, matching units confirms compatible scale without implying two images share a physical location.

#### SD3 — Deterministic pixel-centre inclusion rule ✓

An area shape covers every pixel whose centre lies inside it. When a pixel centre lies directly on the boundary, tie-breaking runs along the row's centre line:
- The shape intersects the row's centre line in half-open intervals `[left, right)` that include the left endpoint and exclude the right endpoint.
- An edge participates on a row only when one endpoint lies at or above the row's centre line and the other lies strictly below it.

Consequently, a pixel centre on a left or top edge is inside, one on a right or bottom edge is outside, and an isolated vertex or tangent point on the centre line covers nothing. Two shapes sharing an edge cover every boundary pixel once, and a rectangle on integer coordinates matches ADR-0373's rectangle exactly. Boundary ties are decided with exact arithmetic instead of floating-point rounding. A point covers the single pixel containing it; a line covers every pixel it traverses. Counts, ranges, percentiles, and rendered outlines all follow this rule.

#### SD4 — Exact area-weighted coverage ✓

For sums and means over small apertures, the engine also computes the exact fraction of each pixel's area covered by an area shape, using analytic circle-polygon intersection for ellipses with no supersampling. From these weights it computes an area-weighted sum, mean, and covered area. Percentiles and extrema have no area-weighted form and always follow SD3. Every measurement result labels which rule produced each figure.

#### SD5 — Stack anchor ✓

A region applies either to all positions of a stack or to explicitly named positions on named selector axes. Measurements run independently on each plane, matching ADR-0373's rectangle behaviour. Anchors reference axes by name so they survive re-reading a stack.

#### SD6 — Identity and metadata separate from style ✓

Each region stores an ID, label, free-text note, and origin (who or what created it). Visual attributes such as colour and stroke width are excluded. Individual regions and region collections serialise to a versioned JSON document containing these fields and nothing else; this document is the canonical interchange format.

#### SD7 — Full-resolution per-plane statistics ✓

Per-plane region statistics match ADR-0373: valid and invalid sample counts, minimum, maximum, mean, population standard deviation (divisor `n`), and nearest-rank percentiles. All statistics come from full-resolution covered samples and never from reduced pyramid levels.

#### SD8 — Uninterpolated line profiles ✓

A line profile lists every pixel the segment traverses, in order, each appearing once. Each entry gives the pixel coordinates, path length inside that pixel, distance along the line to the midpoint of that segment, and the sample value from every plane. Nothing is interpolated and no step size is chosen.

A segment running along a pixel edge belongs to the pixel below or to the right, and a line passing directly through a corner steps between the two diagonal pixels. When the image has a physical or reference-system placement with one shared unit on both axes, the profile also reports distance in that unit as a length in frame coordinates (for a geographic system in degrees, this is angular coordinate length, not ground distance).

#### SD9 — Versioned method identifier ✓

Every measurement and profile includes the identifier of the rule set that produced it. Any change to SD3, SD4, SD7, or SD8 increments that identifier.

### Milestones

- **M1 — Region model, coverage rules, statistics, and profiles.** ✓ Implemented the five shapes, frame mapping, anchors, versioned JSON document, centre and exact-area coverage, statistics, and line profiles over in-memory images and tiled stores in [`public/science/imaging/regions`](../../public/science/imaging/regions/doc.go). Measurements stay independent of stack anchors; the stack holder evaluates anchor applicability separately.
- **M2 — Viewer gestures and imagescope region workflows.** ✓ Added drag-gesture reporting in [`public/thestack/imzero2/egui2/widgets/imageview`](../../public/thestack/imzero2/egui2/widgets/imageview/doc.go) and interactive plus catalog-driven region workflows in `apps/imagescope` (creating, editing, drawing, listing, measuring, profiling, and Play handover). ADR-0373's rectangle stays a transient mark that can be promoted to a region on request. The app stamps each region's origin from the caller identity and converts regions between pixel and image frames only when exact, refusing otherwise with a reason. Measurements turn stale whenever the region, image, or stack selection changes, and regions last for the window's lifetime unless saved as JSON.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported Go API: `public/science/imaging/regions` | added shapes, frame transforms, coverage, statistics, profiles, JSON document | package tests, package-properties table, [`doc/howto/image-engine.md`](../howto/image-engine.md) |
| Exported Go API: `public/science/imaging/stats` | row-span counting for arbitrary shapes beside rectangle counting | tests against direct reference evaluations |
| Region document (JSON) | added versioned interchange format | round-trip tests and golden file per shape |
| Exported Go API: `public/thestack/imzero2/egui2/widgets/imageview` | drag-gesture reporting (`Options.DragGestures` and drag events) | `widgets/conformance`, gallery demo |
| App operations and UI: `apps/imagescope` | region creation, editing, frame switching, measurement, profiling, JSON import/export, and Play handover (`list_regions`, `add_region`, `update_region`, `measure_region`, `profile_region`, and related catalog ops) | app help book, scenes |

## Alternatives

- **Area coverage as the sole rule.** Rejected: counts, percentiles, and rendered outlines require binary pixel membership, and ADR-0373's rectangle uses whole pixels.
- **Centre coverage as the sole rule.** Rejected: small apertures around stars or spots can differ by several percent, and supersampling elsewhere makes results depend on an arbitrary subdivision factor.
- **Store every shape as a polygon.** Rejected: GeoJSON's approach discards the centre, axes, and radius a user entered and programs expect back.
- **Use DS9, CRTF, or GeoJSON as the native format.** Rejected: each drops shapes, frames, or stack anchors supported here. Supporting them belongs in explicit import/export that reports dropped information (`Deferred`).
- **Fixed-step interpolated line profiles.** Rejected as the base definition: step spacing and resampling kernel add hidden choices. Smoothing or resampling belongs downstream on the profile table.
- **Represent regions as mask rasters.** Rejected as the general representation: a raster mask has no editable geometric parameters and cannot move across images in a shared coordinate frame. Measurement-generated masks belong with label images (`Deferred`).

## Consequences

### Positive

- Regions drawn interactively and regions submitted programmatically share one value type, and measurements reproduce from the saved JSON document.
- Independent tools inspecting a result can verify exactly which pixels contributed.
- A region defined in a placement frame applies across every image sharing that frame.

### Negative

- Having two coverage rules means readers must check which rule produced a reported figure.
- Analytic ellipse-pixel area intersection takes more code than supersampling, verified against closed-form formulas and fine supersampling.
- A region cannot transfer between images in different coordinate reference systems because the engine resolves no projection codes ([ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md) §SD4).

### Neutral

- A rotated rectangle mapped through a sheared affine transform evaluates as a polygon in measurement results while remaining a rectangle in the stored region.
- Line profiles have uneven sample spacing along the line by construction.

## Verification plan — Tier 1

- **Lane.** Default `go test`:
  - Centre coverage compared against brute-force pixel-centre tests across integer coordinates, half-integer coordinates, and shapes sharing an edge.
  - Exact area coverage compared against closed-form areas (circle area πr², polygon shoelace area) and 64 × 64 supersampling.
  - Statistics compared against direct reference evaluations over covered samples for every sample kind, including invalid samples.
  - Line profile segment lengths verified to sum to the full line length.
  - JSON document round-trip and per-shape golden tests.
- **What would fail.** A boundary pixel counted twice or omitted along a shared edge, or an ellipse degraded into a polygon on round-trip. Also a region applied to an image in a mismatched frame, an interpolated value in a profile, or an invalid sample counted as valid.
- **Gap.** Polygon approximation error under non-affine placements is verified by sampling at one-quarter, one-half, and three-quarters along each edge's outline segment, leaving points between those samples unchecked.

## Deferred

- **DS9, CRTF, and GeoJSON import and export.**
- **Polygons with holes, multi-part shapes, and dedicated annulus shapes.** Measurements needing an annulus can combine two ellipses.
- **Mask and label regions.**
- **Wide line profiles** averaged perpendicular to the transect.
- **Reprojecting a region between different image coordinate frames.**

## Status

Accepted 2026-12-26. All subsidiary design decisions (SD1 through SD9) and both milestones (M1 and M2) are implemented and verified.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) §SD3, §SD8, §SD9: pixel convention, full-resolution measurements, and tabular results.
- [ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md) §SD2–§SD4: invalid samples, stack axes, and pixel placement.
