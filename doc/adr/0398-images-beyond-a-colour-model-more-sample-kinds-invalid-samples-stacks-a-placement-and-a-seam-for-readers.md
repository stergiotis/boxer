---
type: adr
status: accepted
date: 2026-11-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0398: Images beyond a colour model — more sample kinds, declared invalid samples, stacks with axes, a placement, and a seam for readers

## Context

[ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md) scoped the image engine to what PNG and JPEG files store: one to four planes under a colour model, in 8-bit unsigned, 16-bit unsigned, or 32-bit float samples. Its Deferred section listed bands beyond a colour model, extra axes, and scientific formats (such as TIFF and FITS), noting that keeping planes and presentation recipes separate lets those features add models, views, and selectors without replacing the core design.

Measured images from remote sensing, astronomy, and microscopy need four capabilities absent from the initial engine:

- **More sample kinds.** Elevation models and calibrated detector frames use signed 16-bit integers. FITS uses 32-bit signed integers and 64-bit floats as standard sample types ([FITS Standard 4.0](https://fits.gsfc.nasa.gov/fits_standard.html) §4.4.1.1, `BITPIX`), and GeoTIFF products use all three.
- **Invalid samples across integer and float planes.** Integer rasters mark missing measurements with a reserved code, such as FITS `BLANK` or GDAL's nodata value ([raster data model](https://gdal.org/en/stable/user/raster_data_model.html)). In float planes, all non-finite IEEE-754 values (`NaN`, `+Inf`, `-Inf`) are invalid measurements; accepting `±Inf` as data causes unbounded ranges and overflow, and treating a nodata border of zeros as valid silently corrupts statistics.
- **More planes than a colour model names, along extra axes.** A multispectral scene has a dozen bands. A spectral cube, focus series, or time series has one plane per position along another axis. These arrive in one file or acquisition, while a user inspects one or three planes at a time.
- **Pixel placement.** Scientific images map pixels to physical or world coordinates: an affine transform to a projected coordinate system ([GeoTIFF 1.1](https://docs.ogc.org/is/19-008r4/19-008r4.html)), a world coordinate system on the sky ([FITS WCS](https://fits.gsfc.nasa.gov/fits_wcs.html)), or a physical pixel spacing. ADR-0373 §SD3 fixed the pixel-coordinate convention so placement could build directly on it.

Four operational lessons inform the design:

- **Finish a narrow model instead of shipping an inert general one.** napari stored axis labels and units as inert metadata from 0.5.0 (2024) until 0.7.0 (2026) made them active ([release notes](https://napari.org/stable/release/index.html)). This decision defines the smallest model that readers populate completely.
- **A reader's interpretation affects every downstream coordinate.** Which georeferencing tag a reader chose when a file declares several, whether it applied a half-pixel shift ([GDAL RFC 33](https://gdal.org/en/stable/development/rfc/rfc33_gtiff_pixelispoint.html)), or whether it flipped rows is invisible in the sample values alone and must be recorded.
- **Refuse unknown features instead of guessing.** ADR-0373 §SD2 records unstated properties as unknown; the same rule applies to an unimplemented projection or an unsupported compression codec.
- **Keep format parsers out of the core repository.** Scientific image formats are numerous, and each parser handles untrusted bytes with its own fixtures and fuzz corpus. This repository provides the reader interface, a host registry, and a conformance kit that checks whether external readers follow the engine's rules; deployments register whichever format readers they need.

## Design space (QOC)

**Question.** How do planes beyond a colour model, and axes beyond rows and columns, enter the data model?

**Options.**

- **O1**: widen `Image` with a `"bands"` colour model holding any number of planes and extra axes.
- **O2**: add a **stack** above `Image` holding many planes along named axes, from which a 1-to-4-plane `Image` is selected without copying.
- **O3**: introduce a general N-dimensional array type with named axes, making `Image` a 2-D view of it.

**Criteria.**

- **C1**: stability of the tile source, tiled store, mapping kernels, and viewer, all of which operate on 1-to-4-plane images.
- **C2**: memory and tile overhead when a dataset holds a dozen planes and a view shows one.
- **C3**: keeping `"the image as stored"` (ADR-0373 §SD1) unambiguous.
- **C4**: room for deferred features (per-band recipes, out-of-core sources, axis coordinates).
- **C5**: avoiding design commitments ahead of any concrete reader.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 |
|----|----|----|----|
| C1 | −− | ++ | −− |
| C2 | −  | ++ | +  |
| C3 | −  | ++ | −  |
| C4 | −  | +  | ++ |
| C5 | +  | ++ | −− |

Under O1, every tile of a twelve-band scene stores twelve planes even when showing one, and colour images differ from arbitrary band images only by an uninformative model tag. O3 requires settling chunking, axis ordering, and per-axis transforms at once before any reader uses them.

## Decision

We adopt O2. The image engine gains three sample kinds and uniform invalid-sample handling (declared nodata codes and all non-finite IEEE-754 floats). It also adds a **stack** of planes along named axes from which images are selected, a **placement** mapping pixel coordinates into a stated frame, and a **reader interface and registry** through which hosts plug in format decoders. An `Image` stays one to four planes under a colour model, so existing display and measurement paths keep their contract. Apart from PNG and JPEG, this repository bundles no format readers of its own.

### Subsidiary design decisions

#### SD1 — Three more sample kinds ✓

Signed 16-bit integers, signed 32-bit integers, and 64-bit floats join the three kinds from ADR-0373 §SD2. Samples are stored as read and never narrowed.

Integer kinds up to 16 bits produce exact one-bin-per-code histograms and compile to lookup tables. Signed 32-bit integers and 64-bit floats use binned histograms and windowed mapping like 32-bit floats. Reduced pyramid levels of an integer plane store rounded means in that plane's own sample kind. Existing kind identifiers stay unchanged, so digests of previously supported images remain identical. Unsigned 32-bit integers, 64-bit integers, and complex samples are unsupported; a reader refuses them by name.

#### SD2 — Uniform invalid samples and declared nodata codes ✓

All non-finite IEEE-754 floating-point samples (`NaN`, `+Inf`, `-Inf`) are invalid samples uniformly across `imaging`, `levels`, `stats`, `tiles`, `regions`, `display`, and `ops`. In addition, a plane of any kind may declare one stored value that means `"no measurement"`.

Every invalid sample (whether non-finite float or declared code) is excluded from ranges, histograms, percentiles, statistics, reductions, region measurements, display windows, and operator inputs, counted separately as invalid, and drawn with the invalid-sample appearance. Each reduced pyramid cell holds the mean, minimum, and maximum of its valid inputs and becomes invalid when none are valid. If a reduced cell's rounded mean equals the declared invalid code, it shifts by one step to the neighbouring code (towards the exact mean, or up on a tie; to the next representable float in float planes). Reduced levels exist solely for display and never supply numeric measurements (ADR-0373 §SD8).

The declared invalid value is excluded from an image's digest, just like the value transform. All planes of an image or stack share one declared value or none, and an alpha plane declares none. When a file declares both transparency and an invalid value, the value is recorded in provenance and not applied.

#### SD3 — Stacks with named axes ✓

A `Stack` holds planes of identical dimensions and sample kind arranged along named axes beyond rows and columns. Each axis has a name, a size, a role, and optional per-position coordinates (wavelength, time, or depth with a unit) and labels.

An axis takes one of two roles:
- **Band axis**: positions measured together that may be displayed together (at most one band axis per stack).
- **Selector axis**: positions inspected one at a time.

Selecting an image from a stack specifies one position on every selector axis and one or three positions on the band axis. The resulting image shares the stack's underlying planes without copying and retains the selected position labels so readouts show the band name instead of `"red"`. A stack whose band axis matches a colour model declares it, making that selection the image as stored. Planes differing in size or sample kind become separate stacks. Stacks are resident in memory under the same byte bound as images (ADR-0374 §SD9).

#### SD4 — Pixel placement ✓

A `Placement` maps the continuous pixel coordinates of ADR-0373 §SD3 via an affine transform into one of four frames:
- A coordinate reference system identified by the code from the file (coordinates stay in that system; the engine embeds no projection library).
- A gnomonic sky projection about a reference point, which the engine evaluates to longitude and latitude.
- A physical pixel scale with a unit.
- None (unplaced).

The placement records which file header statement produced it. Anything the file declares that the engine cannot evaluate (other map projections, distortion polynomials, secondary coordinate systems) is recorded as declared and unapplied. Whenever applying only the affine part would misplace pixels, the placement stays empty instead of approximating. Reduced levels derive their placement from their scale factor. Each image and stack holds at most one placement, and placement is excluded from the content digest.

#### SD5 — Readers normalise conventions and report provenance ✓

Every reader outputs pixels in the convention of ADR-0373 §SD3 (row 0 at the top, each pixel covering `[col, col+1)`) regardless of file layout, and records each conversion in provenance (flipped rows, half-pixel shift for point-registered rasters, reversed axis order).

Readers accept random-access input (`io.ReaderAt` plus byte size) so ranged sources can back them later without changing the interface. A reader enforces pixel, byte, and plane limits from the header before decoding sample data, refuses unsupported features by name, and guesses nothing. When one reader covers multiple format variants (such as wider offsets, multi-array archives, or compressed wrappers), it records the variant in provenance using the format's own terminology. Premature end-of-file is reported as malformed input; other underlying I/O failures pass through untouched so callers distinguish read errors from bad files.

#### SD6 — Reader interface and explicit host registry ✓

A reader describes its format (name, human title, common file extensions, and reader version), detects matching files from leading header bytes, lists file entries, and decodes an entry into a stack within caller-supplied limits.

Readers live in a registry populated explicitly where a host wires its apps, never via package `init` side effects. Every linked reader parses untrusted bytes, so the set exposed by a deployment must be visible at one wiring site and replaceable in tests. Each format name registers once. If two registered readers claim the same file bytes, opening fails naming both readers; registration order never breaks ties.

PNG and JPEG register as standard readers so one entry point opens every format a host supports. `apps/imagescope` continues to stream PNG and JPEG directly as designed in ADR-0374 §SD7 and recognises them before consulting the registry, so a duplicate host reader for PNG or JPEG is bypassed by the streaming path.

#### SD7 — Multi-entry files ✓

A single file can contain multiple images (such as FITS header-data units or multi-array archives). A reader enumerates them as entries, each with a file-stable identifier, a title, dimensions and sample kind, and readability status (or refusal category and message when unreadable).

Exactly one entry is marked as the default: the entry opened by a plain open call, or, when no entry is readable, the entry whose refusal represents the file. Decoding selects either a named entry or the default. An app holding the file bytes can switch entries without re-opening the file, and agents can query the entry list.

#### SD8 — Typed refusal taxonomy and read-error isolation ✓

[`public/science/imaging/decode`](../../public/science/imaging/decode/doc.go) defines six refusal categories: no reader claims the file, multiple readers claim the file, unsupported format feature, limit exceeded, malformed file, and unknown entry name.

Readers wrap the last four refusal errors with messages naming the specific feature, limit, defect, or entry. Callers can display the reader's message and switch on the refusal kind without knowing which reader produced it, and can extract both the category and bare message. The decode package also provides read wrappers (including through decompressors) that tag underlying source errors so read failures are never misclassified as malformed files.

#### SD9 — Reader conformance kit ✓

[`public/science/imaging/decode/decodetest`](../../public/science/imaging/decode/decodetest/doc.go) provides a test suite that every external reader runs in its own tests to verify SD5 through SD8:
- Complete format metadata and accurate magic-byte detection (rejecting empty input, zeros, random noise, other formats' headers, and inputs shorter than its signature).
- Listed entries decode to the dimensions, kind, and readability announced.
- Files exceeding pixel, byte, or plane limits are refused before reading sample data, measured against the bytes read to list entries (readers that must scan an entire file to list entries are exempt from that check and supply their own limit test).
- Context cancellation stops decoding promptly.
- Refusals wrap the package's refusal categories, any truncation of a valid file completes without panicking, and injected I/O errors are never reported as malformed input.
- Files with no readable entry reproduce the default entry's announced refusal.
- Reader-internal chunk or tile bounds are named explicitly and chosen so files within the caller's limits still decode.

The kit includes an in-tree synthetic test format used only by tests so `apps/imagescope` exercises stacks, multi-entry files, and refusals without bundling a production format parser.

### Milestones

- **M1 — Core data model.** ✓ Added the three sample kinds, declared invalid values, `Stack` with axes, `Placement`, and stack digests in [`public/science/imaging`](../../public/science/imaging/doc.go). An image selected from a stack has the same digest as those planes assembled directly (from cached per-plane digests), while a stack's own digest stays distinct from any image digest.
- **M2 — Kernels and callers.** ✓ Updated mapping, histograms, statistics, reduced levels, the tiled store, viewer readouts, and app reads to honour all six sample kinds, non-finite IEEE-754 floats, and declared invalid values. In a colour image, any pixel with an invalid sample in a colour plane renders with the invalid-sample appearance. Colour images of binned kinds (32-bit integer, 32-bit float, 64-bit float) cannot map through a direct colour lookup table: the viewer widget displays the first plane, while `apps/imagescope` opens them in the composite view added by [ADR-0401](./0401-showing-bands-together-a-recipe-per-band-an-additive-composite-and-limits-by-zscale.md).
- **M3 — Reader interface, registry, and conformance kit.** ✓ Added the reader contract, registry, entry listing, refusal taxonomy, PNG/JPEG registrations, and `decodetest` conformance kit with its synthetic test format in [`public/science/imaging/decode`](../../public/science/imaging/decode/doc.go).
- **M4 — Stack selection and coordinate readout in the app.** ✓ Enabled `apps/imagescope` to open host-registered formats, select bands and selector-axis positions, and report coordinates in the placement frame. A stack opens as stored when its band axis matches a colour model, and on its first band otherwise. Selection changes run off-frame as a cancellable phase (newer requests supersede older ones), preserving viewport, marked region, and compatible display recipes while reporting recomputed limits. Every reading and measurement records the selection it used; file opens respect the file broker's read limit. Three bands of a binned kind open through the composite view of [ADR-0401](./0401-showing-bands-together-a-recipe-per-band-an-additive-composite-and-limits-by-zscale.md).
- **M5 — Format listing and multi-entry opening in the app.** ✓ Added host format listing and entry switching in `apps/imagescope`. The app retains file bytes in memory only while the open file has multiple entries; while an entry decode is active, band or position changes are refused instead of superseding the decode.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| Exported Go API: `public/science/imaging` | three sample kinds, declared invalid value, uniform non-finite float invalidity, `Stack` and axes, `Placement`, plane labels and placement on `Image` | digest calculation, `samples`, package-properties table, [`doc/howto/image-engine.md`](../howto/image-engine.md) |
| Exported Go API: `imaging/display`, `imaging/stats`, `imaging/levels`, `imaging/tiles` | every kernel handles six sample kinds, non-finite floats, and declared invalid values | kernel tests against direct reference evaluations |
| Exported Go API: `public/science/imaging/decode` | reader contract, registry, entries, limits, six refusal categories, PNG/JPEG readers | [`public/science/imaging/decode/decodetest`](../../public/science/imaging/decode/decodetest/doc.go) conformance kit and test format, [`doc/howto/image-engine.md`](../howto/image-engine.md) |
| Host wiring sites | explicit registration of deployment format readers | host capability and format listings |
| Exported Go API: `public/thestack/imzero2/egui2/widgets/imageview` | readouts and source descriptions expose the new kinds, invalid values, and plane labels | `widgets/conformance`, gallery demo |
| App operations: `apps/imagescope` | reads report new kinds, invalid samples, and labels; host formats and file entries are listed and selectable | app help book |
| egui2 IDL, FFFI2 frame, renderers | none | none |

## Alternatives

- **O1: a `"bands"` colour model on `Image`.** Rejected on C1 and C2: every consumer would handle arbitrary plane counts, and tiles would store planes that no view displays.
- **O3: a general N-dimensional array.** Deferred on C5: `Stack`'s named, typed axes leave room to wrap an N-dimensional array later without settling chunking and transforms prematurely.
- **Promote integer planes with nodata codes to float and `NaN`.** Rejected: it alters the file's sample kind, forfeits exact one-bin-per-code 16-bit histograms, and doubles memory in the common 16-bit case.
- **Attach a separate validity mask plane to every plane.** Rejected: costs a full byte per sample for formats that state one nodata code. File-supplied raster masks are separate planes and belong in `Deferred`.
- **Embed a projection library or EPSG lookup table.** Rejected: adds a heavy dependency and registry when a single-image viewer only needs to label coordinates in the file's own system.
- **Bundle TIFF, FITS, and NPY readers in this repository.** Built initially on 2026-11-21 and moved out. Maintaining three untrusted-byte parsers, their fixtures, and their fuzz corpora is a standing burden for a core library whose viewer only needs a `Stack`. Every new scientific format would repeat that problem.
- **Register readers via blank-import `init` side effects.** Rejected: unlike apps selected by linking, file parsers are untrusted-input boundaries better named explicitly at the host wiring site, which also lets tests inject isolated registries.
- **First registered reader wins ambiguous files.** Rejected: makes file decoding depend on registration order.
- **Closed format enum inside the engine.** Rejected: replaced by the open reader registry so external modules add formats without modifying `boxer`.
- **Out-of-process or WebAssembly readers behind the same interface.** Left open: nothing in the reader interface prevents a reader implementation from running out of process or in WebAssembly.
- **Recover reader panics inside the registry.** Rejected: `decodetest` requires readers not to panic on truncated input; an escaped panic signals a reader bug and should fail loudly instead of looking like a file refusal.

## Consequences

### Positive

- Instrument files open with their native sample kind, invalid samples excluded from every calculation, and pixel coordinates placed in their declared frame.
- The viewer, tiled store, and mapping kernels continue operating on 1-to-4-plane images; `Stack` stays a thin selection layer in front of them.
- Putting a ranged source beneath the reader interface later requires no signature change.

### Negative

- Every kernel handles six sample kinds, non-finite IEEE-754 floats (`NaN`, `+Inf`, `-Inf`), and an optional declared invalid code instead of three kinds and `NaN` alone; direct-evaluation tests guard each combination.
- Out of the box, `boxer` opens only PNG and JPEG; any scientific format requires host registration of a reader.
- Each external module is responsible for verifying that its reader decodes its format faithfully; `decodetest` checks engine-contract compliance, not format accuracy.
- Stacks are resident in memory, so cubes or time series exceeding the memory bound do not open.
- Projected coordinates are labelled without reprojection, so two images in different coordinate reference systems cannot be compared by world position.

### Neutral

- Downstream `switch` statements over `SampleKindE` encounter three new sample kinds.
- Bottom-up file formats decode top row first; content digests hash samples in the engine's top-down order.
- A reduced pyramid cell on a plane with a declared invalid code can differ by one code from the exact valid-sample mean when nudged off the invalid sentinel.

## Migration — Tier 1

- **Breaks.** Model and kernel additions stay source-compatible. `SampleKindE.IsInteger` returns true for signed integer kinds as well; callers checking for one-bin-per-code histograms switch to `Codes`. `NominalMax` still answers for unsigned kinds only, while `NominalRange` covers every integer kind. The short-lived `decode/tiff`, `decode/fits`, and `decode/npy` packages (along with their format constants and hard-coded dispatch) were removed on 2026-11-21.
- **Path.** Audit each `switch` over `SampleKindE` in consuming code. Modules that need TIFF, FITS, or NPY register their own readers through `public/science/imaging/decode`; the removed reference implementations remain in git history at the commit before their removal.
- **Regeneration.** Regenerate the package-properties table and [`doc/SURFACE.md`](../SURFACE.md).
- **Old API.** Model additions keep the previous API intact; the bundled scientific readers are removed outright.

## Verification plan — Tier 1

- **Lane.** Default `go test`:
  - Every kernel across all six sample kinds, with and without declared invalid codes and non-finite floats (`NaN`, `+Inf`, `-Inf`), checked against direct reference evaluations.
  - Stack selections sharing backing planes and matching direct-assembly digests.
  - Placement transforms tested against closed-form cases and their own inverses.
  - Registry refusal paths and `decodetest` run over the synthetic test format, PNG, and JPEG.
  - `apps/imagescope` tests opening test-format stacks, multi-entry files, and refusals.
- **What would fail.** A signed sample read as unsigned, a declared invalid value or `±Inf` counted in a mean, range, or display window, or any digest change on existing PNG/JPEG images. Also a reader passing `decodetest` while reading samples past a limit or ignoring cancellation, or an ambiguous file claimed by two readers opening as either.
- **Gap.** Because no production scientific format reader lives in this repository, in-tree tests validate placement and invalid values using synthetic samples and `decodetest`'s test format instead of real instrument files.

## Deferred

- **Stacks and files larger than memory**: ranged reads, multi-resolution overview directories, and chunked formats.
- **Unsigned 32-bit samples and label images**: identifier rasters requiring nearest-neighbour reduction, no arithmetic, and per-ID colours.
- **Additional map projections, distortion polynomials, and EPSG code resolution.**
- **Separate raster masks and per-band masks.**
- **Ranged-source readers** and registry metadata advertising ranged-read support.

## Status

Accepted 2026-12-26. All subsidiary design decisions (SD1 through SD9) and all five milestones (M1 through M5) are implemented and verified, including the 2026-12-17 uniform non-finite float invalidity policy.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place, Tier 2 dated `## Updates` entry, Tier 3 new superseding ADR).

## References

- [ADR-0373](./0373-an-image-viewer-samples-apart-from-presentation-mapped-in-go-shipped-as-tiles.md): the image engine extended here (§SD2, §SD3, §SD8, and Deferred).
- [ADR-0374](./0374-imageview-shows-a-tile-source-and-the-decoder-streams-into-one.md): tile sources, streaming PNG/JPEG decoding, and memory bounds.
- [ADR-0401](./0401-showing-bands-together-a-recipe-per-band-an-additive-composite-and-limits-by-zscale.md): composite display view for multi-band and binned-kind colour images.
- [GeoTIFF 1.1](https://docs.ogc.org/is/19-008r4/19-008r4.html) and GDAL's [raster data model](https://gdal.org/en/stable/user/raster_data_model.html): placement and nodata conventions.
- [FITS Standard 4.0](https://fits.gsfc.nasa.gov/fits_standard.html); Greisen & Calabretta 2002 and Calabretta & Greisen 2002, [representations of world coordinates in FITS](https://fits.gsfc.nasa.gov/fits_wcs.html).
