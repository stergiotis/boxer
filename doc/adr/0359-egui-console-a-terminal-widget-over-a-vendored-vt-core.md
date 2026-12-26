---
type: adr
status: accepted
date: 2026-11-06
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0359: egui-console — a terminal widget over a vendored VT core

## Context

Building a terminal emulator as an imzero2 app requires three pieces. A
pseudo-terminal manages the child process, a VT core turns program output into
a character grid, and a UI view draws the grid while encoding keys into escape
sequences. Downstream applications also need audited sessions where every byte
in both directions is recorded, attributed (typed, pasted, or answered by the
terminal), and replayable.

Process management, policy, and audit recording belong in Go, leaving the
placement of the VT core as the main design choice. Running the VT core in Go
would place screen state beside the recorder, but every frame would ship the
full character grid over the per-frame `FFFI2` pipe.

A Go core would also require raw keyboard events that imzero2 does not expose.
The host converts Command+C/X into `Copy` and `Cut` events, intercepts shell
chords before widgets see them, and uses `Tab` and arrow keys for focus
traversal. Running the VT core inside the Rust client lets the widget read egui
events directly, keeps the grid off the pipe (sending only new output bytes),
and compiles for the browser tab.

An evaluation on 2026-11-06 compared candidate Rust VT cores:

- **`fux-vt`** (MIT license, zero runtime dependencies, no `unsafe`, ~10.5k
  non-test / ~20.5k total non-comment Rust LOC in the trimmed vendored tree):
  passed 80.7 % of xterm's `esctest2` against a committed expected-failure list
  and agreed with a nine-engine panel (Ghostty's core, Alacritty, libvterm,
  avt, WezTerm, vt100, xterm.js, tmux, and xterm) on recorded sessions. It
  built for `wasm32-unknown-unknown`, produced chunk-invariant screens, and
  included key, paste, focus, and mouse encoders. Its risks at evaluation
  (2026-11-06) were young upstream age (two months), a single maintainer, and a
  Rust 1.95 floor.
- **`alacritty_terminal`** (fallback): mature, but lacks grapheme clusters,
  terminates synchronized-output mode 2026 via wall clock, and keeps key
  encoding in the application layer instead of the library.

## Decision

We will add a semi-retained `console` widget to imzero2
([ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md)).
The VT core runs inside the Rust client: Go feeds child-process output bytes in
and receives every byte destined for the child process back. The core is
`fux-vt`, vendored from a reviewed upstream commit under
[`rust/imzero2/vendor/fux-vt`](../../rust/imzero2/vendor/fux-vt).

### Subsidiary design decisions

- **SD1 — Go owns every byte in both directions.** ✓ The widget never talks to
  a process directly. Go sends output bytes into the widget; the widget returns
  typed rows of bytes destined for the program: `key` (typed input), `paste`,
  `focus` (focus reports), and `reply` (terminal-generated answers to device or
  mode queries). Tagging `reply` separately lets session recorders distinguish
  terminal answers from user keystrokes. The visible screen is a pure projection
  of the fed byte stream, so replaying a recorded stream reconstructs the same
  screen.

- **SD2 — Feeding is offset-addressed and acknowledged.** ✓ On each frame, Go
  sends output bytes starting at the widget's last acknowledged byte offset
  along with that offset. The widget applies only bytes beyond what it already
  processed, ignores overlap, and reports its updated byte total. Go retains
  unacknowledged bytes until the acknowledgement arrives. Because hidden dock
  tabs discard frame bodies in imzero2, offset-addressed acknowledgements make
  byte delivery survive hidden tabs without a separate receipt protocol. If
  widget state is evicted and an offset gap occurs, the widget reports a `gap`
  event explicitly.

- **SD3 — Results come back through one register.** ✓ A single fetcher returns
  ordered rows of `(widget id, kind, payload)` covering the SD1 input kinds,
  `size` (columns and rows on change, for `TIOCSWINSZ`), `ack` (SD2), `title`,
  `bell`, `clipboard` (OSC 52 set requests), and `notification`. It also emits
  OSC 133 `command started` / `command ended` with exit status (for session
  segmentation), `gap`, and kind 25 (`screen`). A `screen` row reports stream
  offset, grid dimensions, cursor state, and visible text (matching the
  accessibility node) after screen changes, throttled to at most once every
  `100 ms` with a scheduled egui repaint when changes wait on the interval.
  Using one register preserves cross-kind ordering within a frame;
  `StateManager` splits rows per widget while keeping that order.

- **SD4 — The widget takes keyboard focus and keeps the keys.** ✓ Clicking the
  console focuses it. While focused, it locks focus against `Tab`, arrow keys,
  and `Escape`, and consumes the text, key, and paste events it encodes so
  surrounding widgets never react to them. Key encoding respects active program
  modes (cursor keys, keypad, `modifyOtherKeys`, kitty keyboard protocol, and
  bracketed paste) inside the VT core's encoder. Host shell chords still drain
  ahead of widgets, preserving host key precedence.

- **SD5 — The size follows the widget's rect, with an optional fixed grid.** ✓
  By default, the widget fills the area allocated by Go (or remaining parent
  space), computes columns and rows from the monospace cell size, resizes the
  core, and reports the grid via `size` (SD3). For session replay needing
  original dimensions regardless of pane size, `console` adds a `grid(cols,
  rows)` IDL method and `console.Options.{Cols,Rows}`. Any non-zero axis fixes
  that cell count and sizes the widget to that exact grid in points (letting
  smaller panes clip or scroll), while a zero axis tracks available space. Both
  axes cap at 1,000 cells, and `size` keeps reporting the active grid so
  fixed-grid programs see no resize when the pane changes.

- **SD6 — The core stays behind a small adapter boundary.** ✓
  [`rust/imzero2/src/imzero2/console.rs`](../../rust/imzero2/src/imzero2/console.rs)
  isolates `fux-vt` behind a minimal internal interface: feed bytes, resize,
  read row cells, read cursor and modes, and encode keys or paste. Swapping to
  the fallback core (`alacritty_terminal`) stays contained in Rust without
  altering the Go API.

- **SD7 — The vendored core is pinned to a commit and trimmed.** ✓ Upstream
  changes enter boxer only through deliberate merges recorded in
  [`rust/imzero2/vendor/fux-vt/VENDORING.md`](../../rust/imzero2/vendor/fux-vt/VENDORING.md).
  The raw client-input decoder (`fux` multiplexer code unused when reading egui
  events) is removed. Sixel decoding and picture placement stay in place and
  disabled by default because they thread through parser, screen, grid, and
  history and removing them would create a recurring merge conflict. Any update
  to the vendored tree is verified with upstream's `fux-vt/compare` differential
  harness before merging.

- **SD8 — `rust/imzero2`'s declared Rust floor rises to 1.95.** ✓ `fux-vt`
  relies on Rust 1.95 language features, and patching them out would maintain a
  pointless fork while the pinned toolchain (1.96.1) already meets the floor.
  Sibling crates keep their own floors (for example,
  [`rust/imzero2/browser/Cargo.toml`](../../rust/imzero2/browser/Cargo.toml)
  remains at 1.94).

- **SD9 — One accessibility node and throttled screen snapshots; the rest deferred.** ✓
  The widget exposes one accessibility node named `terminal` whose value is the
  visible screen text, generated lazily when the host requests the tree.
  Headless scenes type into that node and assert visible output through it. For
  Go-side non-human readers (agent operations and tests), `ConsoleRow.Screen`
  decodes SD3's kind-25 `screen` row (throttled at `100 ms`), and
  `Console.Screen` retains the latest snapshot. Deferred as additive extensions
  on SD3's register and widget state: text selection and copy, mouse reporting,
  scrollback viewing, OSC 8 hyperlinks, per-row accessibility nodes, host-held
  frames for synchronized output mode 2026, and a viewer-only browser-tab mode.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| egui2 IDL | added `console` (with `grid(cols, rows)`) and `consoleRelease` builder nodes, plus `fetchR29Console` fetcher | regenerated bindings, `enums_out.rs`, `interpreter.rs` dispatch block, `IDL_FINGERPRINT`, API reference |
| `StateManager` | added per-widget console row splitting, `ConsoleRowScreen` (kind 25), `ConsoleRow.Screen`, and scripted-row injection | `Sync` issue/collect order, scripted-input reset |
| [`public/thestack/imzero2/egui2/widgets/console`](../../public/thestack/imzero2/egui2/widgets/console) | added semi-retained widget (`New`, `Write`, `Render`, `RenderFill`, `Close`, `Screen`, `Options.{Cols,Rows}`) buffering unacknowledged output | gallery demo and headless scene |
| [`rust/imzero2/Cargo.toml`](../../rust/imzero2/Cargo.toml) | raised `rust-version` from 1.94 to 1.95; added path dependency on `vendor/fux-vt` | `Cargo.lock`, browser host digest (`tabhost/browserhost.sum`) |
| [`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md) | added `fux-vt` MIT notice (§1.12) | none |

## Alternatives

- **A Go VT core shipping the grid over `FFFI2`:** rejected because shipping the
  full grid every frame inflates pipe traffic and imzero2 lacks a raw key lane
  for Go. In addition, no surveyed Go core offered grapheme clusters together
  with `modifyOtherKeys` and the kitty keyboard protocol.
- **`libghostty-vt` via Wasm (wazero) or cgo:** rejected because cgo violates
  the CGO-free build invariant, and the Wasm path adds Zig to the toolchain
  alongside an upstream-declared unstable API.
- **Trimmed `alacritty_terminal`:** kept as the fallback behind SD6; rejected as
  first choice because adding grapheme clusters restructures its cell layout
  without strong upstream test coverage for that change.
- **`fux-vt` from crates.io:** rejected because the published crates.io release
  lacked the 32-bit/browser-target fix, and vendoring a pinned commit makes
  upstream updates explicit and reviewable.

## Consequences

### Positive

- Terminal rendering sends only incremental output bytes over `FFFI2`, and
  recorded session bytes replay into identical screens.
- Terminal key encoding (`modifyOtherKeys`, kitty keyboard protocol, and
  bracketed paste) comes from one conformance-tested library instead of a
  hand-maintained Go lookup table.

### Negative

- Roughly 10.5k non-test (20.5k total non-comment) lines of third-party Rust in
  `rust/imzero2/vendor/fux-vt` become boxer's responsibility to audit and
  update.
- Every client binary (desktop, headless, and browser Wasm) grows by the size
  of the VT core.
- Programs inside the terminal can trigger automatic terminal replies (device
  attributes, mode reports, cursor position); Go observes and records these as
  `reply` rows, while the VT core generates them.

### Neutral

- Screen state lives in the Rust client. Go reads screen snapshots through SD3's
  kind-25 `screen` row, one frame behind and throttled to at most ten snapshots
  per second (`100 ms`), incurring one visible-text copy per emitted snapshot
  even when no Go consumer calls `Console.Screen`.

## Migration — Tier 1

Nothing to migrate. The widget, IDL nodes, fetcher, and `StateManager` helpers
are additive, and existing builds with pinned Rust 1.96.1 satisfy the 1.95 floor
in `rust/imzero2/Cargo.toml`.

## Verification plan — Tier 1

- **Go unit tests:** [`public/thestack/imzero2/egui2/widgets/console/console_test.go`](../../public/thestack/imzero2/egui2/widgets/console/console_test.go)
  verifies offset-addressed output buffering, acknowledgement trimming, size
  events, gap reporting, and `Console.Screen` snapshot retention.
- **Rust unit tests:** [`rust/imzero2/src/imzero2/console.rs`](../../rust/imzero2/src/imzero2/console.rs)
  verifies VT feeding, fixed-grid sizing and 1,000-cell caps, kind-25 `screen`
  row encoding and throttling, and key encoding, alongside `fux-vt`'s vendored
  unit tests (`cargo test`).
- **Headless scene (`//go:build integration`):**
  [`public/thestack/imzero2/egui2/widgets/console/scenes/console-echo.scene.md`](../../public/thestack/imzero2/egui2/widgets/console/scenes/console-echo.scene.md)
  types into the `terminal` accessibility node and checks the visible echo text.
- **Vendor update check:** upstream's `fux-vt/compare` differential harness runs
  before merging any new vendored commit (SD7).

## Status

Accepted 2026-12-26. Opened 2026-11-06. All subsidiary
decisions (SD1–SD9), including kind-25 `screen` snapshots and optional fixed
grid sizing (`grid(cols, rows)` / `console.Options.{Cols,Rows}`), are
implemented and tested.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [`rust/imzero2/vendor/fux-vt/VENDORING.md`](../../rust/imzero2/vendor/fux-vt/VENDORING.md): pinned upstream commit, trimmed files, and update workflow.
- [`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md): §1.12 MIT licence notice for `fux-vt`.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md): semi-retained Go widget contract followed by [`public/thestack/imzero2/egui2/widgets/console`](../../public/thestack/imzero2/egui2/widgets/console).
