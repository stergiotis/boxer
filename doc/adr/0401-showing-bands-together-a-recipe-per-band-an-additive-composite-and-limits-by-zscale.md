---
type: adr
status: accepted
date: 2026-11-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0401: Showing bands together — a recipe per band, an additive composite, and limits by zscale

## Context

[ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) §SD4 gives a colour image one shared pair of limits and one transfer function across all colour planes so display settings never silently alter colour balance, deferring band selection, false colour, and per-band stretches. With [ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md), three bands from a stack can open as a colour image under one shared recipe, leaving three gaps:

- **Bands with incompatible dynamic ranges.** Near-infrared vegetation reflectance is several times brighter than red, narrowband filters can span orders of magnitude, and fluorescence channels are independent measurements sharing only a pixel grid. Under a single pair of limits, every band dimmer than the brightest renders nearly black.
- **Non-8/16-bit colour images.** Colour images with 32-bit integer or floating-point samples cannot use ADR-0373's sample-indexed lookup table ([ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md), M2).
- **Non-RGB channel palettes.** Two-channel overlays are easiest for most readers to distinguish in green and magenta, and a fourth channel needs colours beyond red, green, and blue.

Domain conventions point to three rules:

- **Make per-channel stretches explicit.** Stretching channels independently alters colour balance; tools default to a shared stretch and display an explicit indicator whenever channels diverge ([astropy, RGB images](https://docs.astropy.org/en/stable/visualization/rgb.html)).
- **Sum per-channel display records.** Multichannel microscopy viewers converge on one record per channel (visibility, display window, colour) combined additively ([OME-NGFF, omero metadata](https://ngff.openmicroscopy.org/latest/#omero-md)).
- **Use zscale for background-dominated fields.** Astronomy viewers default to zscale, which fits limits around the sky background from a pixel sample and stays insensitive to a small fraction of bright sources where percentiles fail ([astropy `ZScaleInterval`](https://docs.astropy.org/en/stable/api/astropy.visualization.ZScaleInterval.html)).

Because display mapping runs in Go and ships RGBA tiles (ADR-0373, Decision), this adds a Go mapping kernel and view mode with no renderer changes.

## Decision

We add a third display mode alongside image-as-stored and single-plane view: an additive **composite** of layers. Each layer binds one plane to a display recipe and a fixed colour, and visible layers sum pixelwise. A composite starts linked under one shared recipe and shows an explicit warning whenever unlinked. Display recipes also gain `zscale` limit estimation, and the histogram view reports the fraction of valid samples clipped at each limit.

### Subsidiary design decisions

#### SD1 — Additive composite of up to eight layers ✓

A composite is an ordered list of up to eight layers. Each layer specifies a plane of the source image, display limits and a transfer function, a fixed colour, and a visibility flag. Each output pixel sums `level(plane) × colour` over all visible layers, clamping at full scale. Three layers coloured red, green, and blue sharing one recipe match ADR-0373 §SD4's colour mapper pixel for pixel.

Because layers read planes of a single `Image` (which holds at most four planes), a composite shows at most four distinct bands (or three when an invalid code is declared, since the fourth plane of RGBA is alpha and declares no invalid value). Reaching five to eight layers repeats planes of that source; compositing five or more distinct bands or combining multiple sources stays in `Deferred`.

#### SD2 — Linked by default, explicit warning when unlinked ✓

A composite starts linked: every layer shares one recipe, and editing that recipe updates every layer. Unlinking requires toggling the explicit `Linked` setting and never happens as a side effect of a pan, zoom, or drag gesture.

Whenever `Linked` is off and two or more layers are shown, the viewer displays an unlinked warning beside the image and reports the unlinked state in catalog queries, even while the layers' individual recipes still happen to agree. Independently, `display.Composite.IsLinked()` inspects whether all shown layers share identical recipes. Any future image export must include the unlinked warning. Two unlinked views of the same data are not comparable by colour, and the help states this explicitly.

#### SD3 — Support for all six sample kinds ✓

Each layer maps its single plane through the standard single-plane path (lookup table for 8/16-bit integers, direct windowing for 32-bit integers and floats) into a scalar display level before tinting by its layer colour. As a result, 32-bit integer and floating-point bands composite directly. When `apps/imagescope` opens a float or 32-bit colour image (which has no image-as-stored view), it opens a linked composite of the colour planes over their data range and labels it as such. Given the same image directly, `widgets/imageview` displays its first plane.

#### SD4 — Fixed seven-colour palette ✓

Each layer chooses from seven fixed colours: red, green, blue, cyan, magenta, yellow, and white. Default assignments are white for one layer, green and magenta for two, and red, green, and blue for three. Arbitrary RGB colours are omitted so additive sums stay legible and verbal descriptions (such as `"band 8 in cyan"`) remain reproducible.

#### SD5 — Invalid samples and alpha omission ✓

If any shown layer has an invalid sample at a pixel, that pixel renders with the invalid-sample appearance. Composites omit alpha: compositing an image with transparency uses only its colour planes and does not represent the image as stored.

#### SD6 — Single source grid ✓

All layers of a composite come from planes of one source image. Compositing bands from separate sources, whether on matching or differing grids, is deferred.

#### SD7 — Limits by zscale and linked-composite limit rules ✓

Display recipes gain `zscale` as a limit source:
- Valid full-resolution samples are collected at the centres of a regular grid capped at a configured sample count (taking every pixel when the image has fewer pixels than the cap) and sorted by value.
- A line is fitted to sample value versus rank with iterative outlier rejection.
- Passing through the median with slope divided by the configured contrast parameter, the line is evaluated at the first and last ranks and clamped to the sampled extremes. If too few valid samples survive rejection, the sampled extremes become the limits.

Evaluating at the first and last ranks follows IRAF's specification; some widely used implementations evaluate one rank inward at each end and therefore differ by one slope step. Recipes record both contrast and sample count alongside the limits (matching percentile recording in ADR-0373 §SD4), and the exact algorithm is documented in both package docs and app help.

Under a linked composite recipe, `data` limits span the joint data range across all shown layers, whereas `percentile` and `zscale` limits are computed from the plane of the selected layer.

#### SD8 — Clipped-sample shares beside the histogram ✓

Beside the histogram, the viewer reports the fraction of valid samples lying strictly below the lower limit and strictly above the upper limit. Values equal to a limit count as unclipped. For integer kinds with one bin per code, the shares are exact; for binned kinds, the bin straddling a limit is split proportionally and the UI states that the figure is approximate.

### Milestones

- **M1 — Composite mapper, zscale limits, and clipped shares.** ✓ Implemented the composite mapper, `zscale` limit estimator, and histogram clipped-share calculation in [`public/science/imaging/display`](../../public/science/imaging/display/doc.go). Each layer quantises its display level identically to the colour mapper, and RGB channels combine via saturating sums of those quantised levels.
- **M2 — Layer view, composite controls, and catalog operations.** ✓ Added multi-layer display support to `widgets/imageview` and wired composite mode, the `Linked` toggle, layer colour selection, and catalog operations (`set_composite`, `set_layer`, and `zscale` limits) into `apps/imagescope`. Three non-colour-model bands from a stack open as a linked composite over their joint data range with an explicit label, while a colour image as stored keeps the nominal range of ADR-0373 §SD4.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported Go API: `public/science/imaging/display` | added composite mapper, `zscale` limit source, and histogram clipped shares | kernel tests against direct reference evaluations |
| Exported Go API: `public/thestack/imzero2/egui2/widgets/imageview` | added composite layer support and active-layer histogram/limits | `widgets/conformance`, gallery demo, scene |
| App operations: `apps/imagescope` | added composite read/write operations and `zscale` limits | app help book, composite scenes |
| Serialised display recipe | added `zscale` limit source | recipe readers (older readers reject the unknown name instead of misinterpreting it) |
| egui2 IDL, FFFI2 frame, renderers | none | none |

## Alternatives

- **Per-channel stretches inside colour-image mode.** Rejected: alters what `"the image as stored"` shows without separating it into a distinct, clearly labelled mode.
- **Unlinked layers by default.** Rejected: for multi-band measurements of one physical quantity, a shared stretch is faithful to relative intensities; diverging should require an explicit user choice.
- **Windowed lookup table for float colour images.** Rejected: still forces one shared recipe across all three planes, whereas composite mode solves both float colour display and multi-band compositing.
- **Arbitrary layer colours and per-layer colormaps.** Deferred: summing arbitrary colormaps obscures which layer produced a given hue.
- **Colour-preserving `asinh` RGB composite (Lupton stretch).** Deferred: maps three bands jointly instead of adding independent per-layer stretches, and merits its own specification and reference tests.
- **Use percentiles instead of zscale.** Kept alongside zscale: on background-dominated fields with sparse bright sources, a single percentile setting fails to generalise across images.
- **Move tile mapping to the host renderer** (ADR-0373, O3). Unchanged: revisit only if measurements show Go-side mapping missing frame budgets.

## Consequences

### Positive

- Bands with mismatched dynamic ranges and any supported sample kind can be viewed together, with an explicit warning whenever stretches are unlinked.
- Float and 32-bit integer colour images have an interactive display view.
- Limits for sky images need no manual tuning.

### Negative

- A composite maps one plane per shown layer for every tile, so mapping time scales roughly linearly with layer count. In an informal single-machine check (2026-11-21), mapping a 512 px tile under a logarithmic stretch took 0.3, 0.5, and 2.1 ms for one, three, and eight 16-bit layers (roughly 7× from one to eight). For 32-bit float layers, the same tile took 0.7, 2.0, and 6.3 ms (roughly 9×). The image upload-cost trial ([doc/trials/image-upload-cost/README.md](../trials/image-upload-cost/README.md) (draft), §0) measured single-plane mapping only; composite cost across those hosts is outside that trial.
- Users choose among three display modes instead of two.
- Because `zscale` samples a grid of pixels, two views of the same field can yield limits differing in trailing digits, and sampled limits are not an exact whole-image statistic.

### Neutral

- A linked red/green/blue composite and colour-image mode produce identical pixels through two paths, pinned equal by tests.
- White is included in the palette, so a single visible white layer displays the plane in greyscale.

## Verification plan — Tier 1

- **Lane.** Default `go test` plus headless scenes:
  - Composite mapper verified against direct reference evaluations across all six sample kinds, invalid samples, and hidden layers.
  - Linked RGB composite verified pixel-for-pixel identical to colour-image mapping of the same planes.
  - `zscale` verified against reference values on a table of synthetic fields.
  - Clipped shares verified against direct sample counts.
  - A headless scene unlinking a composite and asserting the unlinked warning appears on screen.
- **What would fail.** An unlinked composite missing its on-screen warning; one layer's limits leaking to another; a float band refused; an invalid sample drawn as black; or `zscale` limits changing when the same image is re-read.
- **Gap.** Interactive mapping cost is not gated in CI; rerun the upload-cost trial whenever the mapping path changes.

## Deferred

- **Joint multi-band mappings**: colour-preserving `asinh` composites and decorrelation stretches as display views.
- **Data-dependent transfer functions** (such as histogram equalisation), which couple the recipe to image contents.
- **Multi-source composites** across images on matching or differing pixel grids.
- **Per-layer colormaps and arbitrary layer colours.**
- **Five or more distinct bands in one view** (requiring multi-source views or wider images) and more than eight layers.

## Status

Accepted 2026-12-26. All subsidiary design decisions (SD1 through SD8) and both milestones (M1 and M2) are implemented and verified.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) §SD4, §SD5: display recipes and mapping.
- [ADR-0398](./0398-images-beyond-a-colour-model-more-sample-kinds-invalid-samples-stacks-a-placement-and-a-seam-for-readers.md) §SD1–§SD3: sample kinds, uniform invalid samples, and stack bands.
- [Image upload-cost trial](../trials/image-upload-cost/README.md) (draft): measured cost of mapping and uploading a single plane.
