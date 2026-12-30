---
type: adr
status: accepted
date: 2026-11-08
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0363: Porting from an end-user egui application

## Context

imzero2 is driven by Go over a per-frame opcode stream, and most of its egui
knowledge comes from internal apps used by their authors and by agents. As a
result, a class of end-user UI failures surfaces late or not at all: what screen
readers announce, how compositors treat hidden windows, what happens to text
selection when a scrolled list moves off screen, and how narrow windows clip
toolbars. Applications shipped to external desktop users hit those bugs through
issue reports and accumulate targeted fixes.

[zapfast](https://github.com/crmne/zapfast) is one such desktop messaging
client written directly in Rust on `eframe` and `egui` (MIT license, Linux,
macOS, and Windows). On 2026-11-08 (zapfast commit
`421d194fb45530ad0811e2b5d81be8f805c47748`), both zapfast and boxer's imzero2
host ran on egui 0.36.2 and had independently patched `winit` for the same
Wayland stall ([ADR-0332](./0332-a-hidden-desktop-host-keeps-running-passes.md)).
A survey of zapfast's rendering, pacing, text selection, accessibility, testing,
and dependency checks identified seven transferable areas where boxer had a
confirmed gap on 2026-11-08 (desktop-only concerns such as custom window chrome,
colour emoji, and right-to-left shaping did not transfer):

- **Layout checks:** zapfast asserts geometric invariants (controls inside
  viewports, minimum hit sizes, unclipped text) across window sizes, themes, and
  zoom levels. Boxer's headless scenes wrote accessibility node bounds beside
  each capture (`<name>.tree.jsonl`, see
  [imzero2-drive skill](../skills/imzero2-drive/SKILL.md)) without checking them
  for layout regressions, and ran each scene at one fixed size.
- **Accessibility semantics:** zapfast maintains
  [two alternating live regions](https://github.com/crmne/zapfast/blob/421d194fb45530ad0811e2b5d81be8f805c47748/src/announcer.rs)
  so repeated announcements are spoken and makes long lists
  [one Tab stop with an active descendant](https://github.com/crmne/zapfast/blob/421d194fb45530ad0811e2b5d81be8f805c47748/src/ui/list_nav.rs).
  It also [traces focus](https://github.com/crmne/zapfast/blob/421d194fb45530ad0811e2b5d81be8f805c47748/src/demo/focus_trace.rs)
  across keystrokes, failing if focus moves to the window root, moves twice on
  one key, or changes node ID unexpectedly. The imzero2 host emitted no live
  regions, list roles, or active descendants.
- **Hidden-window pacing:** zapfast's `egui` fork runs `App::logic` without
  painting once a redraw is 250 ms overdue, and its `winit` fork reports Wayland
  `suspended` as `Occluded` (submitted upstream as `emilk/egui#8631` and
  `rust-windowing/winit#4709` / `#4710`). This matches ADR-0332's O3, rejected
  there to avoid forking `eframe`; boxer's bounded wait still paints hidden
  windows at up to 4 Hz.
- **Repaint on demand:** zapfast repaints only on events or scheduled on-screen
  animations and stops text-cursor blinking when idle.
  [ADR-0062](./0062-imzero2-render-cadence.md) keeps imzero2 continuous by
  default because monitors throttle under a reactive heartbeat, and Go lacked a
  way to wake the desktop host between passes.
- **Long transcripts:** zapfast caches measured message heights, estimates
  unmeasured rows, lays out rows within three viewports of the visible area, and
  preserves scroll position when prepending history. Boxer's `chatview` laid out
  every message in its window (`defaultWindow` in
  [`public/thestack/imzero2/egui2/widgets/chatview/plan.go`](../../public/thestack/imzero2/egui2/widgets/chatview/plan.go)).
- **Selection across scrolled lists:** egui drops text selection whenever either
  endpoint scrolls off screen. zapfast keeps off-screen endpoints registered
  with `visible = false`, widens selection bounds to list width so drag sweeps
  cross left- and right-aligned bubbles, and rewrites copied text via a plugin
  `output_hook` ([`CopyAnnotator`](https://github.com/crmne/zapfast/blob/421d194fb45530ad0811e2b5d81be8f805c47748/src/transcript.rs)).
  Boxer's selectable labels
  ([`rust/imzero2/imzero2_egui/src/style/linked.rs`](../../rust/imzero2/imzero2_egui/src/style/linked.rs),
  [`rust/imzero2/imzero2_egui/src/style/pill.rs`](../../rust/imzero2/imzero2_egui/src/style/pill.rs))
  participated only while visible.
- **Smaller fixes:** texture caches evicted by frame count (`MAX_AGE_FRAMES` in
  [`rust/imzero2/src/imzero2/image.rs`](../../rust/imzero2/src/imzero2/image.rs)
  and [`rust/imzero2/src/imzero2/scrolling_texture.rs`](../../rust/imzero2/src/imzero2/scrolling_texture.rs)),
  stretching retention whenever frame cadence slowed. Linux text coverage used
  egui's heavier dark-mode curve, `ui.horizontal` reversed inside right-aligned
  cells, key-matching quirks went undocumented, CI lacked a Rust
  dependency-source check, and shell chords in
  [`public/thestack/imzero2/egui2/keycodes/shellchords.go`](../../public/thestack/imzero2/egui2/keycodes/shellchords.go)
  had no descriptions.

This ADR sets the rules for porting end-user techniques into boxer, records
provenance and MIT notice obligations once for all seven groups, and tracks
their delivery as milestones M1–M7.

## Decision

We will reimplement the seven transferable groups idiomatically for boxer as
milestones M1–M7 under the five porting rules SD1–SD5. Any follow-on work that
revises an accepted contract (such as changing default render cadence in
ADR-0062) gets its own ADR.

### SD1 — Techniques cross, code is reimplemented ✓

Boxer ports techniques and observable behaviours, re-expressed across the Rust
host, egui2 IDL, Go widgets, and scene runner. zapfast's code is coupled to its
own application types (`App`, `Account`, `Action`) and does not lift out
directly. No zapfast source file is vendored, and boxer adds no dependency on
zapfast, its `fastframe-*` crates, or its `egui`/`winit` forks.

### SD2 — Notice is given once, and again where code is close ✓

zapfast's MIT licence notice lives in
[`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md) §1.13, citing this
ADR and the 2026-11-08 surveyed commit as provenance. Whenever a ported function
tracks zapfast's implementation closely enough to constitute a translation, the
boxer file also includes the copyright and permission header and is listed in
§1.13 (defaulting to inclusion when in doubt). Techniques adapted from issue
reports or prose documentation receive attribution in comments or ADRs without
duplicating the licence header.

### SD3 — A port reproduces boxer's failure first ✓

Before porting a fix from zapfast, boxer reproduces the corresponding failure in
a test, headless scene, or recorded observation, and ships the fix alongside the
passing check. Any technique whose failure does not reproduce in boxer is left
unported and closed with its rationale.

### SD4 — Upstream first for egui and winit ✓

Where zapfast's fix lives in its `egui` or `winit` fork, boxer tracks the
upstream pull request and adopts it in a future upstream release instead of
tracking zapfast's fork. Upstream PR links serve as the drop condition for any
temporary vendored patch.

### SD5 — What stays out, and why ✓

- **Colour emoji** (placeholder glyphs overpainted with bitmaps plus copy
  restoration): requires a dedicated font pipeline with no boxer consumer.
- **Right-to-left and mixed-direction text:** requires text-shaping changes
  inside `epaint` that Go cannot provide; revisit if upstream `egui` adds them.
- **Window glass, custom title bars, and windowless background apps:**
  consumer-desktop concerns outside boxer's egui-window model.
- **Post-frame action application:** boxer's operations engine already applies
  agent commands after frame write-back
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD4).

### M1 — Layout invariants over scene captures ✓

A layout checker inspects scene capture sidecars for three blocking invariants:

- an interactive node extending past the horizontal window bounds;
- an interactive node smaller than 14 points (egui's minimum control size);
- text elided with an ellipsis (read from the SVG sidecar, since the
  accessibility tree keeps full un-elided strings).

Four advisory checks report findings beside scene output without failing the
run: overlapping enabled siblings (ignoring duplicate nodes with identical
bounds), misaligned row neighbours, cramped central panels, and open menus past
viewport edges. The Rust host exports roles and rectangles for panels, dock
tabs, and open menus to feed those checks.

Because accessibility tree bounds are unclipped by scrolling, vertical overflow
and content scrolled beneath fixed headers cannot be distinguished reliably
until the host exports clipped rectangles. Accepted
[ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)
§SD6 later added a fifth advisory invariant, `cut`, for text nodes reaching past
the window's right edge.

The scene runner writes `.tree.jsonl` and evaluates invariants for every
capture, failing a scene only when the capture step requests strict tree
checking so existing captures can opt in incrementally. Known exceptions live in
the scene document instead of the checker. Scenes also support a matrix axis
running one trace across multiple viewport sizes and light/dark launch themes
([ADR-0258](./0258-imzero2-fresh-light-theme-chosen-at-launch.md)).

The initial 2026-11-08 sweep fixed status-bar clipping and undersized buttons
and headers; single-line control rows overflowing narrow windows in `play` and
`mdedit` remain open for investigation alongside desktop cell minimums
([ADR-0346](./0346-imzero2-tiled-desktop-dynamic-layouts-over-floating-windows.md)).

### M2 — Accessibility semantics in the IDL ✓

The egui2 IDL adds:

- a live-region opcode (`announce`) with polite and assertive slots, alternating
  between two AccessKit nodes so repeated text is re-announced;
- list semantics (`accessibleList`, `accessibleListItem`) supplying a list role,
  active descendant, and per-row position in set.

A generic custom role on painter-drawn regions was omitted because no boxer
widget needed one beyond the standard region role. `imzero2 drive` exposes
live-region text so `wait` and `read` steps can key on announcements (first
adopted by play's settled-query announcement). A `focusTrace` option on `key`
steps enforces zapfast's three focus-stability rules over sampled accessibility
trees (transient flickers shorter than the sampling interval are outside its
visibility).

### M3 — Hidden-window pacing tracks upstream ✓

Boxer un-vendored its `winit` fork and tracks `emilk/egui#8631` and
`rust-windowing/winit#4709` / `#4710` upstream (per SD4). Once upstream releases
include them, ADR-0332's O3 rejection trigger relaxes: the desktop host can run
logic without painting while hidden and consume `Occluded` under ADR-0062 §SD6.

### M4 — A wake path from Go, then repaint on demand ✓

Go can wake the desktop Rust host outside the lock-step frame loop so work
arriving between passes draws immediately without waiting for a heartbeat. On
Unix platforms, the Go launcher creates a named FIFO passed to the Rust client
via `IMZERO2_WAKE_FIFO`. A dedicated safe-Rust thread reads the FIFO and
requests a repaint on each wake. On platforms without FIFOs (Windows), the
existing cadence stays unchanged.

Any Go package calls `hostwake.Wake`, which coalesces wakes without blocking.
The operations engine invokes it whenever a command is queued, eliminating
inter-pass latency for agent commands. Two companion items from the survey
(host-side animations requesting only their next due frame while visible, and
halting text-cursor blink after idle) wait until a future successor to ADR-0062
decides based on measurement whether repaint-on-demand becomes the default
render cadence.

### M5 — Height-cached virtualization for transcripts ✓

`chatview` caches measured heights per message key and estimates heights for
unmeasured rows, laying out only rows near the viewport and reserving space for
off-screen rows. Because the host pins egui to a single pass per frame
(`max_passes` in [`rust/imzero2/src/imzero2/apphost.rs`](../../rust/imzero2/src/imzero2/apphost.rs)),
zapfast's discard-and-redo multipass is unavailable. When a row above the
viewport changes height, the difference shows for one frame, the next frame
adjusts spacer height and emits `uiScrollWithDelta`, and scroll compensation
applies on the following frame. Unlaid-out rows are absent from the
accessibility tree, so scenes scroll to reach distant messages.

### M6 — Selection survives scrolling ✓

Selectable Rust host widgets stay registered with egui's selection state while
selected and scrolled off screen. A `selectionColumn` option on
`labelAtomsLinked` widens selection hit bounds to the enclosing container so
pointer sweeps cross aligned columns cleanly. Neither mechanism applies to rows
omitted by virtualization (M5).

Rewriting copied text via a host plugin `output_hook` was skipped under SD3
because no boxer app loses formatting when copying across rows; the hook remains
available if a failure arises.

### M7 — Smaller items ✓

- **Wall-clock texture cache eviction and upload safety:** texture caches in
  [`rust/imzero2/src/imzero2/image.rs`](../../rust/imzero2/src/imzero2/image.rs)
  and [`rust/imzero2/src/imzero2/scrolling_texture.rs`](../../rust/imzero2/src/imzero2/scrolling_texture.rs)
  evict idle entries by wall-clock age (`IdleClock::MAX_AGE = 10s` with an
  8-pass `MIN_AGE_FRAMES` floor), skip uploads exceeding `max_texture_side`, and
  reuse handles on same-size updates via `TextureHandle::set`.
- **Linear text coverage on Linux:** matches GTK glyph weight instead of egui's
  heavier dark-mode curve.
- **Explicit left-to-right horizontal layout:** adds `horizontalLeftToRight` so
  horizontal rows inside right-aligned containers keep left-to-right order.
- **egui pitfalls reference:** documents Shift/shifted-symbol key matching,
  `Align::Center` vertical expansion, and right-aligned row reversal in the
  imzero2 skill.
- **Rust dependency-source lint:**
  [`scripts/ci/lint/rust-dep-sources.sh`](../../scripts/ci/lint/rust-dep-sources.sh)
  checks every tracked Rust manifest and lockfile. Every `Cargo.lock` `source`
  must be `crates.io`, and `Cargo.toml` must contain no `git` or alternate
  `registry` dependencies. Every `[patch.*]` entry must target `vendor/<dir>`
  containing a `VENDORING.md` file, and `.cargo/config*` must declare no
  `[source]` or `[registries]` overrides.
- **Shell chord help page:** adds descriptions to `keycodes.ShellChords` and
  generates a help-book page checked by a drift test.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| IDL (`public/thestack/imzero2/egui2/definition/`) | added `announce`, `accessibleList`, `accessibleListItem` (M2), `uiScrollWithDelta` (M5), `selectionColumn` on `labelAtomsLinked` (M6), and `horizontalLeftToRight` (M7) | regenerated bindings, `interpreter.rs` dispatch, browser host digest (`tabhost/browserhost.sum`) |
| `TreeNode.flags` on carrier wire | added bit 4 (value 16, `0x10`; `FLAG_LIVE` / `FlagLive`) for live regions (M2) | [`rust/imzero2/src/imzero2/treemap.rs`](../../rust/imzero2/src/imzero2/treemap.rs), [`public/thestack/imzero2/carrierclient/client.go`](../../public/thestack/imzero2/carrierclient/client.go), drive tree `live` flag |
| Drive trace step | added `focusTrace` on `key` (M2) | [imzero2-drive skill](../skills/imzero2-drive/SKILL.md) |
| Scene document | added matrix axis and layout-check exceptions (M1) | scene runner, [ADR-0248](./0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md) |
| Go-to-host wake (M4) | added `IMZERO2_WAKE_FIFO` and `hostwake` | desktop host wake thread, launcher, future ADR-0062 successor |
| `chatview` state | added per-message height cache (M5) | chat apps persisting `State` |
| Help corpus | added generated desktop-keys page from `keycodes.ShellChords` (M7) | drift test beside `shellchords.go` |
| Lint steps | added `rust-dep-sources` ([`scripts/ci/lint/rust-dep-sources.sh`](../../scripts/ci/lint/rust-dep-sources.sh), M7) | [`scripts/ci/lint.sh`](../../scripts/ci/lint.sh) |
| [`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md) §1.13 | added zapfast MIT notice | file-level headers where SD2 marks a translation |

## Alternatives

- **Depend on zapfast's `fastframe-*` crates or its egui fork:** rejected
  because those crates target desktop messaging apps and do not build for
  boxer's browser or headless hosts. A forked egui would also pin imzero2's
  entire egui crate ring (`egui_table`, `egui_dock`, `egui-wgpu`) to an
  external fork.
- **Vendor selected zapfast source files:** rejected because zapfast's modules
  depend pervasively on its application types; detaching them already amounts to
  SD1's reimplementation without extra vendored copies to maintain.
- **Write seven separate ADRs:** rejected because all seven groups share one
  provenance source, MIT licence workflow, and reproduce-first rule. Follow-up
  work changing an accepted contract (such as M4's default cadence) still gets
  its own ADR.
- **Wait for boxer's own bug reports:** rejected because screen-reader
  announcements, off-screen selection loss, and root-focus escapes are invisible
  to internal developers and automated agents.

## Consequences

### Positive

- Existing scene captures double as an automated layout regression suite at no
  extra capture cost (M1).
- Live-region announcements and list positions feed both screen readers and
  `imzero2 drive` from the same AccessKit nodes (M2).
- Long transcripts pay per-frame layout cost proportional to visible rows
  instead of total transcript length (M5).

### Negative

- New IDL opcodes (M2, M5, M6, M7) expand the compatibility contract maintained
  across egui upgrades.
- Height caching with single-pass scroll adjustment can show a one-frame jump
  when an estimate misses, unlike zapfast's multipass redraw (M5).
- Boxer does not track subsequent zapfast revisions automatically after a port.

### Neutral

- Recording zapfast's MIT notice in `THIRD_PARTY_NOTICES.md` §1.13 satisfies
  attribution regardless of whether individual files qualify as translations.
- M3's upstream PRs may close unmerged; if so, ADR-0332's bounded wait stays in
  force.

## Migration — Tier 1

Nothing to migrate. Every change is additive, and zero-initialized `chatview`
height-cache entries mean "unmeasured".

## Verification plan — Tier 1

- **Lanes:**
  - M1 runs in the scene lane (`//go:build integration`) across every capture.
  - M2 runs Rust unit tests inspecting `accesskit_update` for live regions and
    list metadata, plus a scene asserting live-region announcements and
    `focusTrace`.
  - M5 runs Go unit tests on `chatview`'s height cache and virtualization window.
  - M7's `rust-dep-sources` runs in the default CI lint lane
    ([`scripts/ci/lint.sh`](../../scripts/ci/lint.sh)), alongside Rust unit
    tests on `IdleClock` and `max_texture_side` and Go drift tests on shell
    chords.
- **Failure conditions:** a layout invariant violation in a strict capture; a
  missing live region, active descendant, or list position in AccessKit output;
  a `Cargo.lock` non-crates.io source, `git`/`registry` dependency, or
  undocumented `[patch.*]` target.
- **Gaps:** M6 off-screen selection copy lacks an automated scene; actual
  screen-reader speech is untested beyond the AccessKit tree; hidden-window
  pacing (M3, M4) requires a real compositor and uses ADR-0332's manual
  hidden-window check.

## Status

Accepted 2026-12-26. All seven milestones (M1–M7) and porting
rules (SD1–SD5) are implemented. M1–M2 cover layout invariants, matrix scenes,
and accessibility opcodes; M3 un-vendored `winit` while tracking upstream PRs;
M4 adds the `IMZERO2_WAKE_FIFO` wake path ahead of an ADR-0062 cadence
successor; and M5–M7 deliver `chatview` virtualization, off-screen selection
retention, wall-clock texture eviction, Linux linear text coverage,
`horizontalLeftToRight`, `rust-dep-sources`, and shell-chord help generation.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [zapfast at surveyed commit `421d194f`](https://github.com/crmne/zapfast/tree/421d194fb45530ad0811e2b5d81be8f805c47748): MIT-licensed upstream source (notice in [`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md) §1.13).
- Upstream pull requests tracked under M3: `emilk/egui#8631`, `rust-windowing/winit#4709`, and `rust-windowing/winit#4710`.
- [ADR-0062](./0062-imzero2-render-cadence.md): render cadence.
- [ADR-0248](./0248-imzero2-scenes-one-runner-and-assertions-in-the-trace.md): headless scenes and trace assertions.
- [ADR-0258](./0258-imzero2-fresh-light-theme-chosen-at-launch.md): light/dark theme selected at launch.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md): Go widget API contract.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md): app operations catalog and post-frame command application.
- [ADR-0332](./0332-a-hidden-desktop-host-keeps-running-passes.md): hidden desktop host pacing.
- [ADR-0346](./0346-imzero2-tiled-desktop-dynamic-layouts-over-floating-windows.md): tiled desktop layouts and cell minimums.
- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md): §SD6 advisory `cut` layout invariant.
