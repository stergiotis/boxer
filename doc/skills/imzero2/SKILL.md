---
name: imzero2
description: "Use when writing imzero2 / egui2 GUI code — the FFFI render pipeline, memory management, the deterministic id stack, retained/deferred bodies, and widget contracts."
type: reference
audience: contributor
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-04-24
---

This document provides a technical specification and developer guide for the **FFFI-based Immediate Mode GUI (IMZERO2)** library.
It is designed for Go developers and as a context-injection for LLM agents.

---

# 1. Core Architecture: The FFFI Pattern

The library operates on a **Framed Foreign Function Interface (FFFI)**. Unlike standard FFIs that call across language boundaries synchronously, FFFI is optimized for high-frequency, batch-driven UI updates.

*   **Server-Client Split**: The "Server" (Go) contains the business logic and UI description. The "Client" (Presentation Tier) is an interpreter loop that executes rendering and handles low-level input.
*   **Framed Execution**: Commands are not sent individually. Instead, the Go side builds a command buffer for the entire frame. Calling `FinishServersideFrame()` flushes this buffer to the client.
*   **State Syncing**: Interaction results (clicks, focus, text input) are collected by the Client and synced back to the Server at the start of the next frame (`StartServersideFrame()`).
*   **Interpreter Loop**: The client-side consumes a linear stream of FFFI instructions, mapping them to draw calls or layout updates.

---

# 2. Memory Management

The FFFI architecture avoids the overhead of shared pointers or CGo garbage collection issues through specific strategies:

*   **Linear Stream**: Go writes length-prefixed messages to a pipe and the Client reads them in order.
*   **Retained Holders (`.Keep()`)**:
    *   Fluid builders (e.g., `AtomsFluid`) are transient.
    *   Calling `.Keep()` serializes the current configuration into a `RetainedFffiHolderTyped[T]`.
    *   These holders are "Value Objects"—they contain the data needed for a command and can be reused across frames to reduce Go-side allocations.
*   **No Pointer Sharing**: All data passed to the client is copied or serialized. The client does not access Go memory directly.

---

# 3. Deterministic ID Management (The ID Stack)

The library uses a **64-bit id stack** to maintain widget identity. Identity is required for the client to know if "Button A" in Frame 1 is the same as "Button A" in Frame 2.

### The Formula
$$ID_{effective} = mix(ID_{stack}) \oplus ID_{local}$$
Where $mix$ is splitmix64 (the identity on an empty, unsalted stack) and $\oplus$ is XOR. Scrambling the scope first makes the combination order-sensitive: `IdScope(a){W(b)}` and `IdScope(b){W(a)}` derive unrelated ids, and a widget keyed like its own scope does not cancel to the scope's parent — so a widget keyed by two ordinals (row and column) needs no packing trick. This allows for efficient namespacing: if you move a group of widgets into a new sub-scope, their relative identities remain stable while their effective IDs change.

### ID Categories
| Type                              | Behavior | Best Use Case |
|:----------------------------------| :--- | :--- |
| **Relative (`*WidgetIdStack`)**  | Combined with the current stack value. | Standard widgets, list items, nested components. |
| **Absolute (`AbsoluteWidgetId`)** | Replaces the stack value; ignores parents. | Top-level Windows, Modals, Global Overlays. |
Both types do satisfy the `c.WidgetIdCreatorI` interface. The WidgetIdStack must be created by the application:
```go
ids := c.NewWidgetIdStack()
```
Use of string (absolute) id:
```go
c.Button(c.MakeAbsoluteIdStr("my id"), c.Atoms().Text("button").Keep()).Send()
```
Use of numerical high-entropy (e.g. hash) (absolute) id:
```go
c.Button(c.MakeAbsoluteIdHighEntropy(0xcaffebabe), c.Atoms().Text("button").Keep()).Send()
```
Use of numerical low-entropy (e.g. counter) (absolute) id:
```go
c.Button(c.MakeAbsoluteIdSeq(i), c.Atoms().Text("button").Keep()).Send()
```
Use of string (relative) id:
```go
c.Button(ids.PrepareStr("my id"), c.Atoms().Text("button").Keep()).Send()
```
Use of numerical high-entropy (e.g. hash) (relative) id:
```go
c.Button(ids.PrepareHighEntropy(0xcaffebabe), c.Atoms().Text("button").Keep()).Send()
```
Use of numerical low-entropy (e.g. counter) (relative) id:
```go
c.Button(ids.PrepareSeq(i), c.Atoms().Text("button").Keep()).Send()
```

### The id value is carried verbatim — and it is the read-back key

Two properties of the derivation are worth knowing, because response
read-back depends on both:

- **Derivation is injective within one scope, not across scopes.** Under
  one enclosing scope, distinct inputs produce distinct wire ids, for every
  creator above. Only one value is rewritten: an id that derives to exactly
  `0`, which egui rejects (`egui::Id` is a `NonZeroU64`), is replaced by a
  fixed high-entropy stand-in. Adjacent integers
  (`MakeAbsoluteIdHighEntropy(base+0)`, `+1`, `+2`, …) are safe. Across
  scopes, ids collide only by 64-bit chance: the scope is scrambled
  before it meets the local id, so swapped ordinals
  (`IdScope(a){W(b)}` vs `IdScope(b){W(a)}`) and self-keyed scopes
  (`IdScope(x){W(x)}`) are distinct. What still collides is the same id
  derived twice under the same scope — the same widget drawn twice in a
  frame, or two rows sharing a key. `checkId` logs "id has already been
  used" when that happens.
- **An `AbsoluteWidgetId`'s numeric value *is* its wire id**, so
  `uint64(absId)` and `absId.Derive()` agree. Side tables keyed by an
  absolute id may use either spelling.

Neither held before 2026-07-30: derivation OR-ed bit 0 into every id, so
each even id merged with its odd successor. Losing a bit of a label hash
is unobservable, which is why the flaw hid — but for caller-supplied
numbers it collapsed adjacent ids in pairs. See §11 "Silent SendResp" for
the failure it produced.

### Colliding ids fail silently on read-back, not on render

Worth internalising once: **egui does not hit-test on the id you supply.**
`apply_widget` calls `w.ui(ui)`, and egui allocates the widget's own
interaction id from `ui.next_auto_id()`. Your id is used for exactly one
thing — as the key under which the frame's response flags are pushed into
r7 and read back by `SendResp` / `StateManager.GetResponse`.

So a duplicate id never breaks rendering or clicking. It breaks only the
read-back, and quietly: `Sync` compacts duplicate r7 keys newest-wins, so
the *later* widget keeps the slot and every earlier one reads
`NilResponseFlags` forever. The symptom is a widget that is visibly
pressed by the click it appears to accept while its handler never runs.

`checkId` logs `id has already been used` (WARN, with caller) on the
emitting frame. In a chatty console that line is easy to miss — when a
`SendResp` never fires, grep the log for it before suspecting anything
else.

### Explicit ID Scoping
When the framework cannot derive an ID (e.g., in a loop with identical labels), the user must manage the stack using **`c.IdScope(id)`**:
```go
for range c.IdScope(ids.PrepareStr("myscope")) {
    ...
}
```

---

# 4. The Fluid API & Terminal Methods

The API uses a **Fluid Builder** pattern. Every widget factory returns a "Fluid" type that represents a pending instruction. The instruction is only executed or transformed when a **Terminal Method** is called.

| Terminal Method | Output | Purpose                                                                                       |
| :--- | :--- |:----------------------------------------------------------------------------------------------|
| **`.Send()`** | `void` | Standard fire-and-forget command (e.g., `Label`).                                             |
| **`.SendResp()`** | `ResponseFlagsE` | Executes and returns interaction bitmasks (Click, Hover, etc.).                               |
| **`.KeepIter()`** | `iter.Seq[...]` | Used for containers. Opens a block in Go; sends "Close" on exit.                              |
| **`.SendIter()`** | `iter.Seq[...]` | Similiar to `.KeepIter()`                                                                     |
| **`.Keep()`** | `RetainedHolder` | Converts a builder into a data object to be passed into another widget (evaluated arguments). |

---

# 5. `.Keep()` and Deferred Blocks — Capture-Now-Use-Later Patterns

The framework has two complementary mechanisms for deferring when and where opcode bytes are sent to Rust.

## 5.1 `.Keep()` — Retain a Single Builder's Bytes

Calling `.Keep()` on a fluid builder serializes the builder's accumulated bytes into a `RetainedFffiHolderTyped[T]`. **Nothing is sent to Rust.** The retained holder is later **spliced** into another widget's message via `SpliceRetained`.

```go
atoms := c.Atoms().BeginRichText("bold").Strong().End().Keep()
// Serialized bytes stored in Go memory, NOT sent to Rust yet.

c.Button(ids, atoms).Send()
// Button's message now contains: [Button opcode][id][Atoms bytes...][ButtonBuild]
// The Atoms payload is embedded inside the Button message.
```

On the Rust side, `Button`'s handler calls `interpret_inner` on the embedded `Atoms` opcode. Everything is processed within the scope of that one `Button` message.

### Properties

- **Content-addressed deduplication**: `BuildRetained()` interns the byte buffer via `unique.Make`. Identical builders across frames produce the same `RetainedElementId` — same pointer, zero allocation.
- **Reusable across frames**: A retained holder can be stored in a `var` and reused every frame without rebuilding.
- **Single-widget scope**: Captures exactly one builder's output. Used for evaluated arguments (`Atoms`, `WidgetText`, `Color32`).

### Usage Scenarios

| Pattern | Example | Why `.Keep()` |
|:---|:---|:---|
| Evaluated arg for a widget | `Button(ids, Atoms().Text("x").Keep())` | Atoms embedded inside Button's message |
| Evaluated arg for a block | `Window(ids, WidgetText().Text("title").Keep())` | Title embedded inside Window's message |
| Pre-built constant | `var label = Atoms().Text("OK").Keep()` (global) | Avoid rebuilding identical bytes every frame |
| Color argument (primary) | `color.RGB(0, 200, 200).Keep()` | ADR-0003: unified `color.Color` type; encoder picks transport per-arg |
| Color argument (legacy escape-hatch) | `color.FromRetainedHolder(c.Color().FromRgbaUnmultiplied(r,g,b,a).Keep().Untype(), rgba)` | For non-premult / `FromBlackAlpha` semantics not surfaced by `color.*` constructors |

## 5.2 Deferred Blocks — Capture Arbitrary Opcode Sequences

Deferred blocks capture **multiple independent `.Send()` calls** into a keyed buffer. A parent widget embeds all captured blocks in its own message, and the Rust side replays them inside callbacks.

```go
et := c.EndETable(ids, numRows, rowHeight, 1, 0)

et.BeginHeaders(0, 0)           // redirect SendIntermediate → capture buffer
c.LabelAtoms(c.Atoms().BeginRichText("Name").Strong().End().Keep()).Send()
                                // Send() writes framed message to capture buffer, NOT to Rust
et.EndHeaders()                 // stop capture, store bytes keyed by (0, 0)

et.BeginCells(row, col)         // capture cell content
c.Label(value).Send()           // captured
et.EndCells()

et.Send()                       // SpliceDeferredBlockMap: all blocks embedded in EndETable message
```

On the Rust side, `EndETable` reads the block map, stores it, and passes it to the `TableDelegate`. When egui calls `cell_ui(row, col)`, the delegate calls `replay_deferred_block(ctx, ui, block)` which feeds the captured bytes back through `interpret_outer` with a real `ui`.

### Properties

- **Multi-message capture**: Captures a sequence of `.Send()` calls — each becomes a framed message in the buffer.
- **Keyed storage**: Each block is identified by a composite key (e.g., `(row, col)` for cells, `(header_row, col)` for headers).
- **Callback replay**: Captured opcodes are replayed inside Rust-side callbacks that provide a `ui` context. Required for APIs like `egui_table::TableDelegate` where Rust calls back into the interpreter.
- **Fresh each frame**: Unlike `.Keep()`, deferred block captures are not reused across frames.

### IDL Declaration

```go
idl.NewBuilderFactoryNode("endETable").
    WithDeferredBlockMap("cells", ctabb.U64, ctabb.U32).   // generates BeginCells/EndCells
    WithDeferredBlockMap("headers", ctabb.U32, ctabb.U32). // generates BeginHeaders/EndHeaders
```

### How tall an etable is

An etable does not take the room around it: left alone it takes what its rows
need, capped at 400 px. Two methods decide otherwise, and a table that owns a
pane needs one of them.

```go
et.FillPane(true)     // take the room left in the parent, whatever the rows need
et.MaxHeight(252)     // a ceiling: what the rows need, and no more than this
```

`FillPane` is for a table that owns its pane — a dock tab body, a central
panel, a leaf of a split — and is placed last in it. `MaxHeight` is for one
that should stay as short as its content. Together they mean "the pane, but
never more than this". Why the default is neither, and what goes wrong
without them: §12, *Table Stops Short of Its Pane*.

## 5.3 How They Compose

`.Keep()` and deferred blocks are complementary layers that can nest:

```
                         ┌─────────────────────────────────────┐
  .Keep()                │ Captures ONE builder's bytes         │
  (evaluated arg)        │ Spliced INTO a parent widget message │
                         │ Processed via interpret_inner        │
                         └─────────────────────────────────────┘
                                         │
                                    can be used inside
                                         │
                         ┌─────────────────────────────────────┐
  Deferred Block         │ Captures MANY Send() calls          │
  (BeginX/EndX)          │ Spliced into drain-node message     │
                         │ Replayed via replay_deferred_block  │
                         └─────────────────────────────────────┘
```

A `.Keep()` holder can appear **inside** a deferred block capture. When you call `.Send()` on a widget that contains a spliced `.Keep()` holder during a `BeginCells`/`EndCells` scope, the entire message (including the retained bytes) goes into the capture buffer:

```go
et.BeginHeaders(0, 0)
// .Keep() splices the atoms into LabelAtoms; .Send() is captured by the deferred scope
c.LabelAtoms(c.Atoms().BeginRichText("Name").Strong().End().Keep()).Send()
et.EndHeaders()
```

Two layers of "capture now, use later" working together: `.Keep()` scopes the Atoms arg inside LabelAtoms, and the deferred block scopes the entire LabelAtoms call inside the table header.

## 5.4 Nested Deferred Blocks

Deferred blocks can nest inside other deferred blocks. `Fffi2.captureStack` is a stack of buffers — each `BeginCapture` pushes, `EndCapture` pops, and `SendIntermediate` writes to the innermost. This unlocks compositions like "an etable inside a dock-area tab body":

```go
for dock := range c.DockArea(ids.PrepareStr("main")) {
    for range dock.Tab(2, "data") {
        // this begins ANOTHER deferred capture (etable cells) inside the
        // one opened by Tab() — perfectly fine since the framework's
        // capture stack supports arbitrary nesting
        et := c.EndETable(ids.PrepareStr("inner"), rows, 20.0, 1, 0)
        for row := range rows {
            et.BeginCells(row, 0)
            c.Label(val).Send()
            et.EndCells()
        }
        et.Send()
    }
}
```

Each inner `Send()` routes to the innermost active capture buffer. On the wire, the etable's whole message (opcode + args + spliced cells/headers block maps) ends up embedded in the tab body's bytes; on replay the interpreter reads the tab body, sees the etable opcode, reads ITS deferred block maps from the replay stream (which recursively points at the tab body's byte slice), etc.

Historical footnote: an earlier version of `Fffi2` stored a single `captureBuf` and paniced on "nested BeginCapture". Any deferred-block widget inside another deferred-block widget — including the first `DockArea` attempt to host an etable — tripped it. The stack conversion is the enabling invariant.

There is also a complementary primitive, `Fffi2.AppendRawToCapture(raw []byte)`, that writes already-framed bytes directly into the innermost capture without adding a new frame header. Used when a builder has captured opcodes into a detached buffer at declaration time and wants to flush them into a deferred block at a later `Send` — see the `DockArea` iter-scope pattern below.

## 5.5 Iter-Scope Wrapper for Deferred-Block Widgets

When an IDL-generated deferred-block factory takes upfront arg arrays (`dockAreaRaw(ids, titles)` — all tabs need to be known before the first `BeginTabBody` is called on the wire) but you want ergonomic iter-style per-item declaration with `(id, title, body)` grouped at the call site, wrap the generated factory with a hand-written iter-scope helper. Reference: `DockArea` in `egui2_methods.go`.

### Pattern

1. Rename the IDL node to a `*Raw` variant so the primary name is available for the wrapper. The generated `DockAreaRaw(id, ids, titles) DockAreaRawFluid` stays as the low-level entry point; users never call it directly.
2. Define a hand-written `*Fluid` struct that accumulates the per-item args plus pre-captured body bytes:
   ```go
   type DockAreaFluid struct {
       idGen     WidgetIdCreatorI
       derivedId uint64
       ids       []uint64
       titles    []string
       bodies    [][]byte
   }
   ```
3. Make the primary entry point an `iter.Seq[*Fluid]` (matches `IdScope`/`KeepIter` lifecycle). On entry: `DeriveStacked` to consume the prepared id state and push — inner PrepareStr calls then work, and tab-body widget ids are scoped under the dock id. Defer: `send()` + `PopIdFromStackChecked`:
   ```go
   func DockArea(id WidgetIdCreatorI) iter.Seq[*DockAreaFluid] {
       return func(yield func(*DockAreaFluid) bool) {
           fluid := &DockAreaFluid{idGen: id, derivedId: id.DeriveStacked()}
           defer func() {
               fluid.send()
               id.PopIdFromStackChecked(fluid.derivedId)
           }()
           yield(fluid)
       }
   }
   ```
4. Per-item method (`Tab(id, title)`) returns `iter.Seq` and captures its body into a detached `*bytes.Buffer` via `BeginCapture`/`EndCapture`, then appends `(id, title, buf.Bytes())` to the fluid's slices.
5. Private `send()` calls the generated raw factory with the accumulated arrays, then for each item opens `BeginTabBody(id)` (pushes the deferred block map's temp buf onto the capture stack), flushes the detached bytes via `AppendRawToCapture`, closes `EndTabBody`, and finally calls raw `.Send()`.

### Usage shape

```go
for dock := range c.DockArea(ids.PrepareStr("main")) {
    for range dock.Tab(1, "widgets") { /* body emits widgets */ }
    for range dock.Tab(2, "data")    { /* body emits etable, plot, … */ }
    // no explicit Send — iter exit emits the opcode and pops the id
}
```

### Declared layout, and a pane that opens and closes

`InitRoot` and `Split` declare the layout; it is sent every frame. The host
builds the dock from it the first time it sees the dock, and keeps the
person's drags after that. A tab is shown while `Tab` is called for it. A tab
that appears later goes where the layout declares it, not to the first leaf
([ADR-0404](../../adr/0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)
§SD8, `interpreter/dock_layout.rs`): beside another tab of its `InitRoot` or
`Split` list, in front; or, when none of those is shown, its split is made
again in the declared direction and fraction. So a pane the person opens and
closes is declared in the layout always and passed to `Tab` only while open:

```go
root := dock.InitRoot(transcriptID)
_ = dock.Split(root, c.DockRight, 0.46, docID, settingsID) // the column, open or not
for _, id := range openSideViews {                          // declared only while open
    for range dock.Tab(id, titleOf(id)) { /* body */ }
}
```

A tab closes when the app stops declaring it. `dock.Closable(id)` gives a tab
egui_dock's own close button (and the close in its context menu, and a middle
click); the host does not remove the tab but reports the request, which
`dock.CloseRequested(id)` reads on the next frame, so the app closes the view
the same way its menu would and anything that follows the view being open
(a *View* menu's check) follows too:

```go
for _, id := range sideViews {
    if open[id] && dock.CloseRequested(id) { open[id] = false }
}
for _, id := range openSideViews {
    dock.Closable(id)
    for range dock.Tab(id, titleOf(id)) { /* body */ }
}
```

A tab not marked closable has no close button, and the leaf's close-all is
off. The close button is named `Close <title>` in the accessibility tree, so
a scene presses it by name; note that `contains` on a closable tab's title
then matches both.

`dock.HideTabBarWhenAlone(id)` drops the tab strip of the leaf while that tab
is the only one in it (egui_dock's per-leaf `tab_bar_hidden`, set by rule each
frame): a pane that holds one view needs no strip. A tab dragged in beside it
brings the strip back. Such a leaf has no strip to drag it by, so use it for
views that stay where they are declared (the chat's transcript and composer).
In a dock with such a tab the tabs' context menus are off.

The dock draws each pane's frame, rounded and whole, and a gap between panes
that turns into a line under the pointer (`interpreter/dock_frame.rs`). A tab
body draws no frame of its own around everything in it. A panel inside a
window (`PanelTopInside` and its siblings) has no fill: the window is the
ground.

A dock inside another dock's tab works (play's Schema tab, the chat's
document): give the outer tab `TabNoScroll`, so the inner dock gets the leaf's
height rather than a scroll area's.

### Why this shape

- `iter.Seq` lifecycle + defer mirrors `IdScope` and `KeepIter` — the existing idiom for "push an id, do work, pop an id".
- Grouping `(id, title, body)` at the call site is the whole reason for the wrapper; plain `DockAreaRaw` separates ids/titles (constructor args) from bodies (Begin/End calls), which reads awkwardly.
- `AppendRawToCapture` sidesteps double-framing: bodies captured into detached buffers already carry their inner `[u32 len][payload]` frames per `SendIntermediate`; concatenating raw bytes into the deferred block map's temp buf preserves framing.
- `DeriveStacked` on entry consumes the "prepared" id-stack state that `ids.PrepareStr(…)` left behind, so user code inside a tab body can freely call `ids.PrepareStr(…)` / `IdScope`. Without this step the first `PrepareStr` inside a body panics with "invalid state transition — allowed=initial state=prepared".

## 5.6 Colors — Unified `color.Color` over Two FFFI Transports (ADR-0003)

Color-bearing widget arguments are surfaced uniformly as a single Go type, [`egui2/color.Color`](../../../public/thestack/imzero2/egui2/widgets/color), regardless of whether the underlying FFFI2 transport for that argument is a `PlainArg(U32)` or an `EvaluatedArg(Color32)`. The IDL annotates color-shaped args with `.AsColor()` (scalar) or `.AsColors()` (slice, literal-only per SD9); the generator emits `color.Color` / `color.Colors` in the Go signature and routes the wire encode through `color.PutAsU32` / `c.PutColorAsRetainedColor32` / `color.PutColorsSlice` based on the per-arg transport.

### Construction

| Need | Call | Notes |
|:---|:---|:---|
| Hex literal | `color.Hex(0xRRGGBBAA)` | sRGB non-premultiplied per SD8 |
| RGB (opaque) | `color.RGB(r, g, b)` | alpha=0xff |
| RGBA | `color.RGBA(r, g, b, a)` | full control |
| Gray (opaque) | `color.Gray(v)` | shorthand for `RGB(v,v,v)` |
| Retained variant | `<any literal>.Keep()` | promotes to retained kind; retains the originating u32 so PlainArg-transport flattening is zero-cost |
| Bulk (literal-only) | `color.NewColors(n)`, `color.ColorsFromU32(s)`, `color.ColorsFromSlice(cs)` | wire = packed `U32h`; nil-slice sentinel guarded |
| Escape hatch | `color.FromRetainedHolder(c.Color().FromRgbaUnmultiplied(r,g,b,a).Keep().Untype(), rgba)` | for `FromBlackAlpha` / `FromRgbaUnmultiplied` semantics not surfaced by `color.*` constructors |

### Key invariants

- **Wire format unchanged.** A literal `color.Color` over a `PlainArg(U32)` transport emits the same 4 bytes as the pre-ADR `uint32` arg. A literal over an `EvaluatedArg(Color32)` transport emits the same Color32-construction opcodes that `c.Color().FromRgbaUnmultiplied(r,g,b,a).Keep()` + splice produced — verified byte-for-byte by [`bindings/egui2_color_splice_test.go`](../../../public/thestack/imzero2/egui2/bindings/egui2_color_splice_test.go).
- **Retained variant is stateless.** `Color.Keep()` on a literal flips the kind flag and stashes the originating `u32`; no retained holder is built eagerly. The actual opcode splice is synthesised by `c.PutColorAsRetainedColor32` at wire time. This sidesteps the deferred-block / culling discipline issue that any encoder-side state would face (ADR-0003 SD2).
- **Arrays are literal-only.** `color.Colors` is `type Colors []uint32`. Retained values cannot enter a `Colors` (no `Set(int, Color)` overload) — the constraint is enforced by construction (SD9). For "share one color across many calls", use a retained scalar, not an array of retained colors.

### When you might still see `Color32S` / `c.Color().Foo().Keep()`

The legacy fluent factory at [`egui2_definition_d_colors.go`](../../../public/thestack/imzero2/egui2/definition/egui2_definition_d_colors.go) is unchanged. It remains the right tool when you need:
- `FromRgbaUnmultiplied` for wire-explicit unmultiplied semantics in a one-off site (most code paths default to non-premult through `color.*` constructors anyway).
- `FromBlackAlpha`, `GammaMultiplyU8`, `LinearMultiplyF32`, `ToOpaque`, named palette constants (`ColorCyan`, `ColorGold`, etc.) — egui-side modifiers that the `color.*` constructor surface deliberately does not mirror.
- A pre-built retained holder you intend to share across many widget calls without re-emission. Wrap with `color.FromRetainedHolder(holder.Untype(), rgba)` before passing to a `.AsColor()`-typed argument.

The hot path for SQL syntax highlighting in [`widgets/codeview/sql.go`](../../../public/thestack/imzero2/egui2/widgets/codeview/sql.go) uses this escape hatch to keep its per-category palette as pre-built retained holders, paying zero per-frame synthesis cost.

---

# 6. Rich Text (Styled Text in Widgets)

Widgets that display text come in two flavors based on their egui type:

| egui Type | Go Evaluated Arg | Widgets |
|:---|:---|:---|
| `Atoms` (multi-segment, styled) | `Atoms().Keep()` | `Button`, `RadioButton`, `LabelAtoms`, `MenuButton` |
| `WidgetText` (single string) | `WidgetText().Text("...").Keep()` | `Label`, `Window`, `CollapsingHeader`, `ComboBox` |

There is no conversion between `Atoms` and `WidgetText` in egui — they are distinct types.

## 6.1 Plain Text

For unstyled text, use `Atoms().Text()` or `WidgetText().Text()`:

```go
// Button with plain text
c.Button(ids, c.Atoms().Text("Click me").Keep()).Send()

// Window with plain title
for range c.Window(ids, c.WidgetText().Text("My Window").Keep()).KeepIter() { ... }
```

## 6.2 Inline Rich Text via the Typed RichTextScope

Styled (rich) text is constructed inline on `Atoms()` using `BeginRichText(text)`, which returns a `RichTextScope`. This scope **only** exposes style methods — calling `.Text()` or `.Keep()` inside it is a compile error. Call `.End()` to close the segment and return to `AtomsFluid`. Multiple segments can be chained.

```go
// Single styled segment:
c.Button(ids, c.Atoms().BeginRichText("bold").Strong().End().Keep()).Send()

// Multi-segment rich text:
c.Button(ids, c.Atoms().
    BeginRichText("bold").Strong().End().
    BeginRichText(" normal").End().
    BeginRichText(" code").Code().End().
    Keep()).Send()

// Mixed plain + styled:
c.Button(ids, c.Atoms().
    Text("plain ").
    BeginRichText("styled").Italics().End().
    Keep()).Send()
```

### Type Safety

`BeginRichText` / `BeginRichTextColored` are the **only** public way to open a
rich-text segment. The raw wire sub-protocol on `AtomsFluid` — `richText`,
`richTextColored`, `endRichText`, and every style method (`strong`, `code`,
`heading`, …) — is emitted **unexported** (via the IDL `.Unexported()` flag in
`egui2_definition_d_evaluated.go`), so it is callable only from inside the
`bindings` package. Public code cannot open a segment without the balancing
`End()`, which means the classic desync footgun
`Atoms().RichTextColored(v, fg, bg).Text(...)` — emitting a `Text` opcode inside
an unclosed rich segment — is now a **compile error**, not a runtime FFI crash.
Only `Text(...)` and `Keep()` stay exported on `AtomsFluid`.

| Expression | Compiles? | Why |
|:---|:---|:---|
| `Atoms().BeginRichText("x").Strong().End()` | Yes | `Strong()` is on `RichTextScope` |
| `Atoms().BeginRichText("x").Bold().End()` | Yes | `Bold()` selects the host's bold face; `Strong()` is only the strong colour, so a heading takes both |
| `Atoms().Text("x")` | Yes | `Text` (plain atom) stays exported on `AtomsFluid` |
| `Atoms().Strong()` | No | style methods are unexported on `AtomsFluid` — use `BeginRichText(…).Strong()` |
| `Atoms().RichTextColored(v, fg, bg).Text(y)` | No | `RichTextColored` is unexported — the old runtime-desync footgun, now caught at compile time |
| `Atoms().BeginRichText("x").Text("y")` | No | `Text()` not on `RichTextScope` |
| `Atoms().BeginRichText("x").Keep()` | No | `Keep()` not on `RichTextScope` |

Defense in depth: even if a malformed atoms stream reaches the client (a
hand-written raw byte buffer, a future regression), the Rust richText /
richTextColored sub-loops **self-heal** — a stray `Text` closes the open segment
implicitly and is pushed as its own atom (byte-safe), so the frame degrades to
"segment + plain text" and logs a warning instead of crashing.

### Available Style Methods (on RichTextScope)

| Method | Argument | Effect |
|:---|:---|:---|
| `Strong()` | — | Bold |
| `Weak()` | — | Dimmed |
| `Italics()` | — | Italic |
| `Underline()` | — | Underlined |
| `Strikethrough()` | — | Struck through |
| `Code()` | — | Monospace code style |
| `Monospace()` | — | Monospace font |
| `Heading()` | — | Heading size |
| `Small()` | — | Small text |
| `SmallRaised()` | — | Small + raised |
| `Raised()` | — | Raised baseline |
| `Size(f32)` | font size | Custom font size |
| `ExtraLetterSpacing(f32)` | spacing | Additional letter spacing |
| `LineHeight(f32)` | height | Custom line height |
| `LineHeightDefault()` | — | Reset to default line height |

Style methods can be chained: `.BeginRichText("x").Strong().Italics().Small().End()`.

## 6.3 A Single Styled Label

```go
c.LabelAtoms(c.Atoms().BeginRichText("hello").Strong().End().Keep()).Send()
```

## 6.4 Rich Text in Tables

For the register-drain table (`Table`), use plain text cells (`TableCellText`). For styled table content, use the deferred-block etable (`EndETable`) with `LabelAtoms` inside `BeginHeaders`/`BeginCells` blocks:

```go
et := c.EndETable(ids, numRows, rowHeight, 1, 0)

et.BeginHeaders(0, 0)
c.LabelAtoms(c.Atoms().BeginRichText("Name").Strong().End().Keep()).Send()
et.EndHeaders()

et.BeginCells(row, col)
c.LabelAtoms(c.Atoms().BeginRichText(value).Monospace().End().Keep()).Send()
et.EndCells()

et.Send()
```

**An Arrow record as a grid** needs no hand-rolled etable:
`widgets/recordtable.RenderGrid` draws one with sortable headers, inset cells
whose whole rect selects the row, and widths resolved from and captured to a
`colwidth.Resolver` ([recordtable-grids](../../howto/recordtable-grids.md)).
Paging, computed columns and gloss faces go through its `Input` and
`Column.Cell`; a `CellsKey` lets it replay unchanged cells (play's results
grid is one). A grid whose rows are not record rows — play's per-attribute
view — builds on the same two parts directly: `recordtable.SortState` (the
header sort as a view permutation) and `recordtable.Chrome` (the inset, the
header cell, the selectable cell).

## 6.5 Design Note: Why Not PushRichText?

An earlier API used `PushRichText("text").Strong().Send()` to push styled text into a global register (`r0_atoms`), which a later widget would drain. This was replaced because:

1. **Global register coupling** — any widget evaluating an Atoms arg would drain whatever happened to be in the register, regardless of intent.
2. **Cross-widget leaks** — if a consuming widget was culled or skipped, atoms could leak to unrelated widgets.
3. **WidgetText contamination** — an attempt to auto-drain atoms into WidgetText affected all WidgetText evaluations.

The inline sub-protocol eliminates these issues: everything is scoped within a single `Atoms()` builder evaluation.

---

# 7. Trees

Hierarchies are drawn by `widgets/tree`, a Go widget over `endETable`
(ADR-0176). There is no tree in the bindings and no node register: `NodeDir`,
`NodeLeaf`, `NodeDirClose` and `Tree` were removed with the `egui_ltreeview`
crate, and their register `r3_node_cmds` with them.

The input is **columnar, not a pointer tree** — one label per node and one
parent index per node, `-1` for a root, several roots allowed, any order:

```go
t := tree.Tree{
    Labels:  []string{"dir 0", "dir 1", "leaf 0", "dir 2", "leaf 1"},
    Parents: []int32{-1, 0, 1, 0, 3},
}
res := tree.Render(tree.Input{
    Ids: ids, ScopeKey: "files", Tree: t, State: &st.treeState,
    Outline: tree.Column{Header: "name", Width: 320, Resizable: true},
    MaxHeight: 300,
})
if res.Clicked >= 0 { /* … */ }
```

Four things follow from the design and are worth knowing before you use it:

1.  **The host owns the state.** Expansion, selection and the keyboard cursor
    live in a caller-held `tree.State`, so expand-all, collapse-all, reveal-a-node
    and persistence are ordinary calls. Nothing is stashed on the Rust side.
2.  **`State` keys on node INDICES**, which is the only identity a columnar
    input has. If your tree is rebuilt with a different shape — a filter that
    runs on every keystroke, a reloaded document — key your own expansion and
    selection on something stable and project it onto `State` before each
    `Render`, reading the widget's own changes back out of `Result`. See
    ADR-0176 SD11; all three in-repo callers do this.
3.  **Rows are virtualised and one line high.** A collapsed subtree and an
    off-screen row build nothing. A value that needs two lines wants a second
    column and a tooltip, not a taller row (SD12).
4.  **`MaxHeight` is the host's job.** The widget is an etable underneath and
    inherits its 400 px auto-fit cap (ADR-0176), which a tree in a tall pane
    overruns. `MaxHeight` is a ceiling — a short tree stays short — so feed it
    the pane's height from `c.CapturePaneSize`, with a constant to fall back on
    for the frame before the probe answers. Same for `widgets/fsbrowser`.

---

# 8. Interpreted Values (Scalar/Vector Size)

Because the Server (Go) is often decoupled from the Client (Display), Go does not always know the exact pixel dimensions of the UI.
*   **Concept**: Instead of sending `width: 500px`, Go sends an **Instruction** like `c.UiSetMinWidthAvailable()`.
*   **Evaluation**: The Client evaluates this instruction locally during the render pass to determine the actual size.
*   **When Go needs the number**: capture the Ui's rect (`c.CapturePaneSize`) and read it one frame later.

---

# 9. Idiomatic Best Practices

### ID Management Stability
| Scenario | Approach                                         | Why? |
| :--- |:-------------------------------------------------| :--- |
| **Dynamic Labels** | `ids.PrepareStr("fixed_key")`                    | If the label changes from "Start" to "Stop", the ID stays the same so focus isn't lost. |
| **Loops/Lists** | `c.IdScope(ids.PrepareStr(item.UUID))` | Prevents ID collisions between identical rows. |
| **Localized Text** | `ids.PrepareStr("internal_id")`           | Ensures the ID doesn't change when the user changes language. |

### The "Loop Namespacing" Pattern
Always wrap dynamic content in an `IdScope` to ensure child widgets (like an "Edit" button) have unique effective IDs.

---

# 10. Comprehensive Example

```go
package demo

import (
	"fmt"
	"time"
	"github.com/rs/zerolog/log"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

var n int
var sliderVal float64
var checkboxVal = false
var frame uint64
var myText string
var myDragFloat float64
var dropDownSelected int = -1
var radioChoice uint8
var ids = c.NewWidgetIdStack()
func RenderDemoWindow() {
	c.CurrentApplicationState.StartServersideFrame()
	defer c.CurrentApplicationState.FinishServersideFrame()
	statemanager := c.CurrentApplicationState.StateManager

	incrementLabelAtoms := c.Atoms().Text("increment/decrement").Keep()
	for range c.Window(ids.PrepareStr("imzero2"), c.WidgetText().Text("imzero2").Keep()).KeepIter() {
		c.Label(time.Now().GoString()).Send()
		{
			r := c.Button(c.MakeAbsoluteIdSeq(0xdeadbeef), incrementLabelAtoms).SendResp()
			if r.HasPrimaryClicked() {
				n++
			} else if r.HasSecondaryClicked() {
				n--
			}
		}
		for range c.IdScope(ids.PrepareStr("myscope")) {
			c.TextEdit(ids.PrepareSeq(0xf4f4), myText).SendRespVal(&myText)
			c.DragValueF64(ids.PrepareSeq(0x45445), myDragFloat).SendRespVal(&myDragFloat)
		}
		// The raw block; an app picks one value of many with selector.Dropdown.
		for range c.ComboBox(ids.PrepareStr("combobox"), c.WidgetText().Text("combobox").Keep(), c.WidgetText().Text(fmt.Sprintf("option %d", dropDownSelected)).Keep()).KeepIter() {
			for i := 0; i < 10; i++ {
				selected := i == dropDownSelected
				if c.Button(ids.PrepareSeq(uint64(0x1111+i)), c.Atoms().Text(fmt.Sprintf("option %d", i)).Keep()).Selected(selected).FrameWhenInactive(!selected).Frame(true).SendResp().HasPrimaryClicked() {
					dropDownSelected = i
				}
			}
		}
		if c.RadioButton(ids.PrepareStr("radio 1"), c.Atoms().Text("radio 1").Keep(), radioChoice == 1).SendResp().HasPrimaryClicked() {
			radioChoice = 1
		}
		if c.RadioButton(ids.PrepareStr("radio 2"), c.Atoms().Text("radio 2").Keep(), radioChoice == 2).SendResp().HasPrimaryClicked() {
			radioChoice = 2
		}
		if c.RadioButton(ids.PrepareStr("radio 3"), c.Atoms().Text("radio 3").Keep(), radioChoice == 3).SendResp().HasPrimaryClicked() {
			radioChoice = 3
		}

		c.Label(fmt.Sprintf("%d", n)).Selectable(false).Send()
		c.Separator().Send()

		c.SliderF64(ids.PrepareSeq(0xfefe), sliderVal, 0.0, 100.0).
			Text("my text").
			SendRespVal(&sliderVal)
		c.Label(fmt.Sprintf("checked=%v", checkboxVal)).Send()
		if c.Checkbox(ids.PrepareSeq(0x343af), checkboxVal, "my checkbox").SendRespVal(&checkboxVal).HasChanged() {
			log.Info().Bool("value", checkboxVal).Msg("checkbox has changed")
		}

		if c.Button(ids.PrepareSeq(0x33333), c.Atoms().Text("set to true").Keep()).SendResp().HasPrimaryClicked() {
			checkboxVal = true
			statemanager.OverrideDatabindingBPtr(&checkboxVal)
		}
		if c.Button(ids.PrepareSeq(0x33334), c.Atoms().Text("set to false").Keep()).SendResp().HasPrimaryClicked() {
			statemanager.OverrideDatabindingBPtr(&checkboxVal)
			checkboxVal = false
		}
		{
			c.Label(fmt.Sprintf("frame=%d", frame)).Send()
			c.Passthrough(ids.PrepareSeq(123456789), frame)
			frame += 2
		}

		for range c.VerticalCenteredJustified().KeepIter() {
			c.Label("A").Send()
			c.Label("B").Send()
			c.Label("C").Send()
		}
		for range c.Grid(ids.PrepareSeq(0xfefe)).NumColumns(3).KeepIter() {
			c.Label("A").Send()
			c.Label("B").Send()
			c.Label("C").Send()
			c.EndRow()
			c.Label("D").Send()
			c.Label("E").Send()
			c.Label("F").Send()
		}

		// A hierarchy is a Go widget over an etable — see §7. It draws where
		// it is called, so there is no register to drain and no ScrollArea to
		// wrap it in; it brings its own.
		if res := tree.Render(tree.Input{
			Ids: ids, ScopeKey: "smoke-tree", Tree: demoTree,
			State: &treeState, MaxHeight: 180,
		}); res.Clicked >= 0 {
			selected = demoTree.Labels[res.Clicked]
		}

		for range c.ScrollArea().Vscroll(true).KeepIter() {
			for range c.CollapsingHeader(ids.PrepareStr("section 1"), c.WidgetText().Text("section 1").Keep()).KeepIter() {
				c.Label("hello section1").Send()
				r := c.Button(ids.PrepareSeq(0xcaffe), incrementLabelAtoms).SendResp()
				if r.HasPrimaryClicked() {
					n++
				} else if r.HasSecondaryClicked() {
					n--
				}
			}
		}
	}

	for range c.Window(ids.PrepareSeq(0xffeefe), c.WidgetText().Text("imzero2 debug tools").Keep()).KeepIter() {
		c.ShowDebugTools()
	}

	c.RequestRepaint()
}
```

---

# 11. Debugging & Troubleshooting

1.  **Ghost Interactions**: If clicking "Button A" triggers "Button B", you have an **ID Collision**. Check if you are using identical labels in the same scope without an `IdScope`.
2.  **Focus Loss**: If a text field loses focus as soon as you type, your ID is **unstable**. Check if your ID is derived from a string that changes based on the input text.
3.  **A tree row shows but does not respond**: the row's click sense sits *behind* its cells so the disclosure control can win its own rect, so a label emitted `Selectable(true)` (egui's default) sits over the row and swallows every click on its own rect. Emit cell labels `Selectable(false)`. A driver hits the same wall from the other side — the row's label is an ordinary node with no accessible name, findable by `value` and deaf to an AccessKit action; press its bounds centre instead (ADR-0176 SD13).
4.  **Layout Jumps**: Ensure Absolute widgets (like Windows) use an absolute id (`c.MakeAbsoluteIdStr`) to avoid being shifted by the relative stack of a parent container.
5.  **Silent `SendResp`**: A widget renders, visibly reacts to the click, and its handler never runs — `SendResp()` keeps returning `NilResponseFlags`. The id is not reaching the read-back map under the value you look it up by. In order of likelihood: (a) **two widgets share one id** — r7 is a flat map and `Sync` keeps the last writer, so every earlier twin reads nothing; grep the log for `id has already been used`. (b) **The id is not stable across frames** — responses arrive one frame late, so an id salted by a per-frame counter is looked up after it has already changed. (c) **You are reading a different id than you emitted** — `sm.GetResponse(widgethandle.Make(...))` needs the same value the widget put on the wire; call `Derive()` on the creator rather than reconstructing the number by hand. Note that clicking is *not* evidence the id is right: egui hit-tests on its own auto-ids, so a wrong or duplicated id still renders and still accepts input. See §3 for the derivation contract.

# 12. Pitfalls
##  Pattern: Stable Pointers for Delayed FFI State (ImZero2)

**The Pitfall: Frame-Local Variables**
In traditional immediate-mode GUIs (like Dear ImGui in C++), passing a pointer to a local stack variable works because interactions are processed synchronously within the same frame. However, **ImZero2** operates across an RPC/FFI boundary, meaning data bindings and event responses suffer a **1-frame delay**.
If you pass a pointer to a temporary frame-local variable (e.g., `val := state[key]; widget.SendRespVal(&val)`), the framework will attempt to write the user's input to a discarded pointer on the next frame. The local UI state will fail to update.

**The Solution: Stable Heap Pointers**
Widgets that accept pointer bindings (`*string`, `*float64`, `*bool`) must be bound to **stable, heap-allocated memory** that survives across frame boundaries.

1. **Store pointers, not values:** Change your state maps from `map[string]string` to `map[string]*string`.
2. **Initialize stably:** If a key doesn't exist, allocate a new string on the heap (`newVal := ""; state[key] = &newVal`).
3. **Bind directly:** Pass this stable pointer directly to the widget (`widget.SendRespVal(state[key])`).
4. **Read on demand:** When an action occurs (like a button click), dereference the stable pointer (`*state[key]`) to capture the asynchronously updated value.


* **The Symptom:** Text edits or sliders reset the user's input instantly, or the text cursor behaves erratically.
* **The Cause:** ImZero2 operates across an FFI (Foreign Function Interface) boundary, meaning user input events are processed with a 1-frame delay. If you bind a widget to a local stack variable (`val := state[key]; widget.SendRespVal(&val)`), the backend attempts to write the asynchronous user input into a pointer that died on the previous frame.
* **The Pattern:** **Stable Heap Pointers**. Always bind input widgets to stable memory that survives frame boundaries.
  ```go
  // WRONG:
  val := myMap[key]
  c.TextEdit(id, val).SendRespVal(&val)

  // RIGHT:
  valPtr, ok := myMap[key]
  if !ok {
      newVal := "default"
      valPtr = &newVal
      myMap[key] = valPtr // Store the pointer stably
  }
  c.TextEdit(id, *valPtr).SendRespVal(valPtr)
  ```

## Lost Sends (Host-Skippable Regions)
* **The Symptom:** A texture/image renders 0×0 (or a one-shot setting never applies) — but *only* when its dock tab is activated by clicking, or after the tab was hidden for ~10 s. Scripted captures that start ON the tab look perfect.
* **The Cause:** Go runs **every** dock-tab body every frame into a detached buffer, but the host interprets only the **active** tab's buffer and discards the rest (an ungated collapsed block is the same seam). Any protocol where Go remembers "already sent" and then sends less — a content-version tracker shipping empty "use cached" slices, a delta stream advancing its head, a `SetZoom` behind an `inited` flag — silently desynchronizes: the one full send landed in a discarded buffer. The host's idle texture LRU (~600 unrendered frames) adds the same failure for tabs that *were* shown once.
* **The Pattern:** **A send is not a receipt.** Inside any host-skippable region, ops must be idempotent per frame, or Go-side "already sent" memory must be validated against host feedback:
  * Content-versioned textures: use `ImageVersionTracker.PixelsToSendFor` (not `PixelsToSend`) — it consults the host's starved-texture report (`StateManager.TextureStarved`, `fetchR22StarvedTextures`) and re-ships automatically. Custom version fields (`lastSentVersion`) must check `TextureStarved(id)` themselves.
  * Delta streams (`scrollingTexture`): on `TextureStarved(id)`, reset the ring (head = 0) — the lost columns are unrecoverable; restart honestly instead of desyncing (heatmapscroll does this).
  * One-shot ops: keep sending until a host register proves receipt, or focus the target tab first (`DockAreaFluid.ActivateTab`) when delivering content into another tab's body (the snippet-library insert).
  * Small static images: skip trackers entirely and re-send pixels every frame (the markdown widget's choice — fine below ~100 KB).
  * Skipping the region entirely (the cost-side complement): `widgets/lazypane` gates a heavy body on last frame's rendered-probe report (`captureUiRect`/`GetUiRect`) — while the host discards the region, Go emits only a probe + loading placeholder, and the body lands one frame after activation. Send-once ops underneath still re-arm via the starved report on reveal; see the package doc for when not to use it.

## Jumping UI (ID Drift)
* **The Symptom:** Windows reset their positions when you click a button, or scroll areas jump wildly when a new item is added to a list.
* **The Cause:** Widgets rely on a hash ID to remember their state (position, scroll, focus). If you rely on a single flat auto-incrementing ID stack, dynamically rendering a new element (like an error message or a new list item) shifts the auto-IDs of *everything rendered after it*. ImZero2 thinks the shifted widgets are completely new elements and resets their state.
* **The Pattern:** **Tree Hashing & ID Scopes**. Wrap dynamic lists and conditional blocks in `c.IdScope()`. This pushes a namespace onto the hash tree, isolating the auto-ID counter so siblings aren't affected.
  ```go
  // WRONG: Flat stack shifting
  if hasError { c.Label("Error").Send() }
  c.Window(ids.PrepareStr("win"))... // ID changes if hasError toggles!

  // RIGHT: Scoped namespaces
  if hasError {
      for range c.IdScope(ids.PrepareStr("error_scope")) {
          c.Label("Error").Send()
      }
  }
  // The Window ID remains perfectly stable
  for range c.Window(ids.PrepareStr("win"))... 
  ```

## Flickering Widget (Boolean Short-Circuiting)
* **The Symptom:** Buttons or input fields completely vanish from the screen when a certain condition is met (like a background task starting), causing the layout to collapse and expand.
* **The Cause:** In Go, `if condition && widget.SendResp().HasPrimaryClicked()` will short-circuit if `condition` is false. In immediate-mode GUIs, if you don't call `.Send()` or `.SendResp()` on a widget during the frame loop, **it is not added to the render tree at all**.
* **The Pattern:** **Unconditional Rendering**. Always evaluate the widget's send method *before* or *independent of* the logical condition.
  ```go
  // WRONG: Widget vanishes when processing
  if !isProcessing && c.Button(id, "Save").SendResp().HasPrimaryClicked() { ... }

  // RIGHT: Widget always renders, but click is conditionally ignored
  btn := c.Button(id, "Save")
  if btn.SendResp().HasPrimaryClicked() && !isProcessing { ... }
  ```

## Micro-Flash (Sub-Frame UI Locking)
* **The Symptom:** When triggering local disk I/O, disabled widgets "flash" or "strobe" erratically instead of looking deliberately locked.
* **The Cause:** Local tasks (like a simple file write or `pijul` local execution) might complete in 2-5 milliseconds. This means `isProcessing` becomes `true` and then `false` within the span of a single 16ms frame (60FPS). The widget drops focus and grays out for exactly one frame, which the human eye perceives as a visual glitch.
* **The Pattern:** **Artificial Delays for Micro-Tasks**. If you intend to use a global "Locked/Loading" state for the UI, ensure the task takes long enough for the user to register the state change.
  ```go
  func WorkerLoop() {
      // Lock UI
      isProcessing = true
      
      DoFastLocalDiskIO() 
      
      // Ensure the "Locked" state is visible to the human eye
      time.Sleep(300 * time.Millisecond) 
      
      // Unlock UI
      isProcessing = false
  }
  ```

## Stubborn Text (Frontend State Override)
* **The Symptom:** You update a variable in the backend (e.g., from a network request or disk read), but the `TextEdit` widget immediately reverts it back to what the user last typed.
* **The Cause:** Widgets with internal state (like text cursors) consider the frontend the "source of truth". If you modify the bound pointer from the backend, the frontend simply overwrites it on the next frame with its cached state.
* **The Pattern:** **State Manager Overrides**. When you programmatically change a value that is bound to an interactive widget, you must call `OverrideDatabinding...` to command the frontend to drop its cache.
  ```go
  *valPtr = "new data from network"
  c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(valPtr)
  ```
## Self-Deadlock (Non-Reentrant Mutexes)
* **The Symptom:** A background worker or UI interaction freezes the entire application indefinitely.
* **The Cause:** Go’s `sync.Mutex` and `sync.RWMutex` are **not reentrant**. If a goroutine acquires a lock, it cannot acquire it again. In our app, `WorkerLoop` held the lock and called `ReloadAllActors`, which subsequently called `runCmd`. Because `runCmd` *also* tried to acquire the lock to append to the CLI log, the thread deadlocked waiting for itself.
* **The Pattern:** **Lock-Free Internal Helpers**. Never call a lock-acquiring method from inside another lock-acquiring block. Separate functions into public (locking) methods and private (lock-free) helpers. Alternatively, bypass the locking method entirely (as we did by using a raw `exec.Command` for silent background logging instead of the UI-bound `runCmd`).

## Framework Data Race (Thread-Unsafe GUI APIs)
* **The Symptom:** The Go race detector panics, or the app crashes randomly when background tasks finish and try to wake up the UI or trigger repaints.
* **The Cause:** **All functions in the ImZero2 `c` package are strictly single-threaded** and belong exclusively to the main UI frame lifecycle. Calling *any* framework method (like `c.RequestRepaint()`, widget builders, or layout scopes) from a background `WorkerLoop` goroutine causes a severe data race with the main render thread.
* **The Pattern:** **Main-Thread Handoffs**. Never invoke UI framework functions from background goroutines. If a background worker needs to trigger a repaint or an override, it must signal the main thread using thread-safe Go primitives (channels, atomic booleans, or a locked pending-overrides map). The main `RenderWindow` loop must check this signal and call the `c.*` functions itself.

## FFFI2 Widget Definition Rules

When defining new widgets via `idl.NewBuilderFactoryNode()`:

### Argument Naming: Minimum 2 Characters
All argument names in factories and methods **must be at least 2 characters long**. Single-letter names (e.g. `r`, `s`, `w`) clash with the FFFI2 framework's internal variables in generated Rust code (`r` is the response, `w` is the widget instance, `u` is the UI context, `i` is the ID, `c` is the egui context, `d` is the recursion depth).

```go
// WRONG: single-letter arg name clashes with framework variables
BeginMethod("radius").Arg("r", ctabb.F32)

// RIGHT: use descriptive 2+ character names
BeginMethod("radius").Arg("ra", ctabb.F32)
```

### Non-Scalar PlainArg Types (Homogeneous Arrays)
`PlainArg` supports non-scalar canonical types like `ctabb.F64h` (homogeneous `[]float64` array), `ctabb.U64h`, `ctabb.I64h`, `ctabb.Sh`, etc. These generate:
- **Go factory**: e.g. `func MapPolyline(mapId uint64, lats []float64, lons []float64)` using `runtime.PutFloat64SliceArg(r, lats)`
- **Rust read**: `let mut xs = self.io.read_plain_f64h()` returning `Vec<f64>`
- **Wire format**: `u32 length` + `element * length`

### Return Types Are Required
Every `BuilderFactoryNode` must have a `WithReturnType(...)` call. Missing it produces `<invalid>` in the generated `Keep()` method signature. Define concrete type helpers in `egui2_definition_d_types.go`:
```go
func structMyWidget() ir.ConcreteType {
    return ir.NewConcreteType("myWidget")
}
```

### Never Edit Generated Files
Files ending in `.out.go` and `enums_out.rs` are regenerated by `./generate.sh`. All customizations must go into:
- **Definition files** (`egui2_definition_d_*.go`) for widget IDL
- **Hand-maintained Rust** (`interpreter.rs` struct fields/data types, `io.rs` read methods, `fenums.rs` constants)
- **Hand-maintained Go** (non-`.out.go` files in `bindings/`)

### Register-Drain Pattern for Non-Widget APIs
APIs that take closures with non-`egui::Ui` contexts (historically `egui_plot::Plot::show(|plot_ui|{})` in the retired plot bridge; the live example is the `Table` drain node) cannot use the BlockIterator pattern. Use register-drain instead:
1. Define accumulator nodes that push data into Rust-side `Vec` registers
2. Define a drain node whose apply code calls `.drain(..)` on all registers and renders inside the closure

### DeferredBlockMap for Callback APIs
APIs with `egui::Ui` callbacks (like `egui_table::TableDelegate`) use `WithDeferredBlockMap(name, keyTypes...)`. Go captures opcode blocks via `BeginCells/EndCells`, Rust replays them in callbacks via `replay_deferred_block()`.

## State Bleed (Unscoped Background Updates)
* **The Symptom:** User A is actively typing in a text field. User B clicks a button that triggers a background update. When the update finishes, User A's unsaved typing is instantly reverted to the old value on disk.
* **The Cause:** The background worker blindly synchronized the *entire* disk state back to the UI state manager, failing to differentiate between the data that actually changed and the data that users were currently modifying in memory.
* **The Pattern:** **Targeted Cache Overrides**. Background tasks must return an explicit list of "Affected Targets" (e.g., `affectedActors []string`). The synchronization loop must strictly limit UI pointer overrides to those specific targets, ensuring the unsaved memory of other UI components remains mathematically isolated and protected.

## Silent Hover Tooltip (Scope Response Hit-Test Order)
* **The Symptom:** A block wraps a widget in `ui.scope(...)`, takes the scope's response, and calls `.on_hover_text("tip")` or `.on_hover_ui(|ui| ...)`. The tooltip never appears, even though the pointer is clearly over the widget. No panic, no log line — just silence.
* **The Cause:** In egui (verified against 0.34), `ui.scope` registers its response widget at **child-ui construction**, i.e. BEFORE the scope body runs and adds its children. In the frame's back-to-front hit-test order the scope therefore sits BEHIND its children. egui's interaction snapshot (`interaction.rs`) only marks a non-interactive widget (hover-only sense) as `hovered` when it lies ABOVE the topmost interactive widget — the rule is there so that a label rendered on top of a draggable window still shows a tooltip. For a scope wrapping a `Button`, the scope is below the button, so `scope.response.hovered()` stays false whenever the pointer is over the button, and `on_hover_text` / `on_hover_ui` early-return silently via `should_show_tooltip` → `response.hovered()` guard.
* **The Pattern:** **Overlay Interact Widget**. After the scope body closes, re-register a fresh hover-only widget at the scope's rect via `ui.interact(rect, id.with("suffix"), egui::Sense::hover())`. This new widget is inserted AFTER all children, so it sits in front → hit-test sees it → `hovered()` returns true → tooltip fires. `HoverText` and `HoverUi` use this pattern. The Frame block uses the same technique for `senseClick`.
  ```rust
  // WRONG: tooltip never shows when pointer is over the button inside
  let resp = ui.scope(|ui| { /* button here */ }).response;
  resp.on_hover_text(text);

  // RIGHT: explicit overlay widget registered post-body
  let scope_resp = ui.scope(|ui| { /* button here */ }).response;
  let hover_resp = ui.interact(
      scope_resp.rect,
      scope_resp.id.with("imzero2_hover_text"),
      egui::Sense::hover(),
  );
  hover_resp.on_hover_text(text);
  ```

## Ragged Control Row (a Row That Is Not on One Centre Line)
* **The Symptom:** In a toolbar of mixed controls the first ones, usually a caption, a combo box or a check box, stand a few pixels higher than the buttons after them. The layout check `row` reports it.
* **The Cause:** egui centres each item of a horizontal layout in the height the row has *so far*, and starts that height at `interact_size.y`. The IDS spacing makes that less than a button is high, so the first taller item moved the centre line and the items before it stayed where they were.
* **The Pattern:** **Use `c.Horizontal()`, and put the captions in it as they come.** The client starts the row, and sizes the combo boxes, check boxes and sliders in it, at a button's height (`style/row.rs` in `imzero2_egui`); the same holds for `c.HorizontalLeftToRight()` and `c.HorizontalWrapped()`. A column or a grid inside the row has its usual spacing again.
  * **A row written without a row container is not a row.** Controls drawn one after another in a pane, or in a `c.HorizontalTop()` because it was there, do not share a centre line; a toolbar is always inside `c.Horizontal()` or, where it may need two lines, `c.HorizontalWrapped()`.
  * In `c.HorizontalWrapped()` a `c.HoverText`, `c.AccessibleRegion`, `c.HoverUi` or `c.EnabledUi` scope and a badge go to the next line as one when the rest of the line is too short for them (`style::row::scope`). A scope taller or wider than a line still starts where the row is.
  * `c.HorizontalTop()` aligns the top edges. It is for columns of different heights beside each other. A label beside a button in it sits at the button's top edge, so it is not a way to straighten a toolbar.
  * A line of text in a box of fixed height, such as a two-line `endETable` row, is not a row of controls: started at a button's height it pushes what is under it out of the box, past the row's highlight. Use `c.HorizontalTop()` for a name with an icon and badges; they are all about a line of text high.
  * An item taller than a button (a multi-line editor, a picture) still moves the line for what follows it. Put it first in the row, or beside the row.
  * egui stretches a `c.Frame` in a centred row to the row's height, so a badge drawn by hand comes out as high as a button and reads as one. `widgets/badge` keeps its own height; a hand-made one takes `.OnLine()`, which is for a line of text and not for controls or content that fills.
  ```go
  // WRONG: tops aligned — the caption stands above the button's text
  for range c.HorizontalTop().KeepIter() {
      c.Label("colour").Send()
      if c.Button(ids.PrepareStr("value"), c.Atoms().Text("value").Keep()).SendResp().HasPrimaryClicked() { ... }
  }

  // RIGHT: one centre line, whatever the order
  for range c.Horizontal().KeepIter() {
      c.Label("colour").Send()
      if c.Button(ids.PrepareStr("value"), c.Atoms().Text("value").Keep()).SendResp().HasPrimaryClicked() { ... }
  }
  ```

## Label Wider Than Its Pane (Text Cut at a Pane's Edge)
* **The Symptom:** The end of a sentence, or the last columns of a grid, are missing at the right edge of a dock pane or a side panel. In a wide window everything is there. The layout check `cut` reports it as `past pane`.
* **The Cause:** A label in a horizontal row, a `c.Grid` or an `.Extend()`ed text is as wide as its text, whatever the pane is. The pane clips it, and nothing scrolls.
* **The Pattern:** Put prose on a line of its own, where it wraps, or in `c.HorizontalWrapped()`; `.Truncate()` with the whole text on hover for a name or a path; a `recordtable` for anything with columns, with `Input.PaneWidth` and `Column.From` where not all of them fit.

## Dock Share That Depends on the Window (a Declared Fraction Is Read Once)
* **The Symptom:** A side pane is a good width in a large window and too narrow to use in a small one, or the reverse.
* **The Cause:** `dock.Split` takes a fraction, and the host builds the layout from it the first time it sees the dock. After that the person's drags hold, and another fraction in a later frame changes nothing.
* **The Pattern:** Work the fraction out from the width the pane needs and the width of the window, before the dock is first drawn: hold the dock back for the one frame until `c.CapturePaneSize` has answered. Choose it for the smallest window the app supports if only one number is wanted.
  ```go
  // The list needs about 320 points, in a window of any width.
  frac := min(0.5, 320/max(paneW, 1))
  _ = dock.Split(root, c.DockLeft, frac, listID)
  ```

## Oversized, Off-Centre Glyph (Affordance Text Escaping to the Fallback Font)
* **The Symptom:** A glyph used as a *control* — a disclosure triangle, an arrow on a move button, a status mark — renders visibly larger than the text beside it and sits above or below the line it should share. Everything else in the row is fine. It looks like a layout or padding bug, and no amount of alignment work fixes it, because the box is already centred: it is the ink *inside* the box that is wrong.
* **The Cause:** The codepoint is not in the main font, so it resolves through the client's **fallback chain**. The host loads a CJK fallback (`--fallbackFontTTF`, which `hmi.sh` always passes), and a CJK face draws geometric shapes at ideographic full-em and centres them on the ideographic box rather than the Latin baseline. Measured on one scene with and without the fallback, everything else equal: `▶` (U+25B6, absent from Noto Sans) grew from **8px to 12px of ink and dropped 2px** below the label beside it.

  Two things make this hard to catch. It is invisible on any host with a thinner font stack — the **headless lane loads no CJK fallback**, so a scene can verify a widget four times over and never show it. And placing the same codepoint *inline in a label's own text run* (helphost's nav prefixes, schemaview's `◆ entity-id`, the leewaywidgets section chevrons) hides half of it: baselines align within a run, so the glyph stops sitting off the line — but the fallback face still decides its SIZE, so it can still read oversized next to the letters beside it. Inline is mitigation, not immunity, and it is why the same glyph can look acceptable in one place and wrong in another.
* **The Pattern:** **An affordance's glyph comes from a font the client loads, not from the fallback chain.** Text may fall back — that is what a fallback is for. A control may not, because its size and baseline then belong to whichever face happened to answer, which varies per host. In practice that means the bundled **Phosphor** font (`icons.Ph*`, loaded via `--phosphorFontTTF`) for anything inside a `Button` or standing alone as a control.
  ```go
  // WRONG: a control whose glyph is not in the text font — the fallback face
  // decides its size and baseline, differently on every host.
  glyph := "▶"
  if expanded { glyph = "▼" }
  c.Button(id, c.Atoms().Text(glyph).Keep()).Frame(false).Small().SendResp()

  // RIGHT: a glyph from the font the client loads explicitly.
  glyph := icons.PhCaretRight
  if expanded { glyph = icons.PhCaretDown }
  c.Button(id, c.Atoms().Text(glyph).Keep()).Frame(false).Small().SendResp()
  ```
  The same root shows up as its other failure mode — a plain **tofu box** where the fallback has no glyph at all. `◈` (U+25C8) does this in `schemaview`'s navigator while rendering correctly in its own legend a few pixels away, because the legend's chips are `Monospace()` and land on a different face. If a glyph looks wrong in one place and right in another, suspect the font before the layout.
* **Diagnosing it:** run the same scene twice, once with `--fallbackFontTTF` and once without, and measure the glyph's ink box against the neighbouring label's. If the two runs disagree, it is the fallback chain and not your code. Found this way for ADR-0176's tree; the widget's `render.go` carries the numbers.

## Content Drawn at the Left of a Right-Aligned Row (Unknown-Width Frames)
* **The Symptom:** A `Frame` that should hug the right edge — a chat bubble, a trailing card — is drawn at the *left* although it sits inside `c.UiWithLayout().MainDirRightToLeft()`. A related one: a small `Frame` (an avatar disc) that wraps a `c.VerticalCentered()` renders as a bar across the whole pane.
* **The Cause:** egui's `Frame::show` hands its content ui the **full available rect** and only afterwards wraps the content's min rect. A `c.Vertical()` inside the frame (or inside the RTL row) opens a top-down/left-aligned child ui over that full rect, so the content lands at the left; the RTL parent then merely advances its cursor past it. `VerticalCentered` is `ui.vertical_centered`, which takes all the width it is offered.
* **The Pattern:** **A top-down column aligned to the cross axis's end, and nothing inside that resets it.** `c.UiWithLayout().MainDirTopDown().CrossAlignMax()` places every child at the right edge; `c.UiSetMaxWidth(w)` inside then shrinks the column from the *left* (the placer aligns the max-width rect by the cross alignment); a `Frame` directly inside inherits the alignment and wraps its content tightly at the right. Rows inside the frame must be `MainDirRightToLeft()` ones — the first child drawn sits rightmost, so draw the items in reverse. For a fixed small box, pin `UiSetMinWidth`/`UiSetMaxWidth`/`UiSetMinHeight`/`UiSetMaxHeight` and centre the glyph with `MainDirTopDown().CrossAlignCenter()`, not `VerticalCentered`. Reference: `widgets/chatview/render.go` (`column`, `hrow`, `ordered`, `renderAvatar`).
  ```go
  // WRONG: the Vertical opens a left-aligned ui over the whole width
  for range c.UiWithLayout().MainDirRightToLeft().KeepIter() {
      for range c.Vertical().KeepIter() { bubble() }
  }

  // RIGHT: a right-aligned column; the frame inherits it
  for range c.UiWithLayout().MainDirTopDown().CrossAlignMax().KeepIter() {
      for range c.Frame(id).Fill(fill).KeepIter() {
          c.UiSetMaxWidth(bubbleW)
          c.Label(body).Wrap().Send()
          for range c.UiWithLayout().MainDirRightToLeft().KeepIter() { status(); timeLabel() } // reversed
      }
  }
  ```

## A Row Reversed Inside a Right-Aligned Container
* **The Symptom:** A row of widgets in a right-aligned table cell or bubble comes out in reverse order: the icon that should lead the row trails it.
* **The Cause:** egui's `ui.horizontal` runs right to left when the enclosing ui prefers it — a `MainDirRightToLeft` row, a right-aligned cell — so `c.Horizontal()` there lays out last-to-first.
* **The Pattern:** `c.HorizontalLeftToRight()` is `Horizontal` that always runs left to right (ADR-0363 (proposed) §M7). Use it for a row whose order means something; keep `Horizontal` where following the container is the point.

## A Centred Row That Swallows the Column
* **The Symptom:** A row built with `c.UiWithLayout().MainDirLeftToRight().CrossAlignCenter()` directly inside a vertical container pushes everything after it to the bottom of the pane.
* **The Cause:** A centred cross axis in a top-down parent claims the whole remaining height, so the row's rect is the rest of the column.
* **The Pattern:** Wrap it in `c.Horizontal()` (or `HorizontalLeftToRight`), whose height starts at one interaction row and grows to its content.

## A Shortcut That Fires With Shift, or a Shift Shortcut That Never Fires
* **The Symptom:** Host-side: a handler written for F1 also runs on Shift+F1. Or a chord bound to Shift+`[` never fires on a US layout.
* **The Cause:** egui's `consume_key(Modifiers::NONE, key)` matches *logically*: it insists only on the modifiers asked for, so Shift held still matches. And a key is reported by what it types, so Shift+`[` arrives as `{`, Shift+`=` as `+`.
* **The Pattern:** In the host, match the more specific chord first or compare modifiers exactly (`keychord::chord_matches`). In a chord table, list every spelling a keyboard can produce — `keycodes.ShellChords` binds CountUp under Plus, Shift+Plus and Shift+Equals for this reason. A layout that puts a different character on the shifted key produces neither spelling, so prefer letters and arrows for anything that must work everywhere.

## A Selection That Disappears While Scrolling
* **The Symptom:** Text selected across several labels in a scroll area vanishes once its start scrolls out of view, or a drag from a right-aligned message upward past a left-aligned one leaves the left one unselected.
* **The Cause:** egui drops a selection in any pass that does not see both of its ends, and its labels take part in selection only while on screen. Separately, it treats two labels whose bounds do not overlap horizontally as separate columns and does not sweep from one to the other when the drag ends outside both.
* **The Pattern:** `LabelAtomsLinked` and the pill label keep taking part while off screen and a selection exists (ADR-0363 (proposed) §M6). `.SelectionColumn()` on a `LabelAtomsLinked` gives it its clip rect's width for egui's column test, for bubbles and side-by-side cells. Neither helps a row that is not drawn at all: a virtualized list (chatview) that stands rows in as space loses a selection whose end it stopped drawing.

## Something Changed and Nobody Heard It
* **The Symptom:** A query finishes, an export fails, an agent turn ends — and a screen reader says nothing, and a scene has nothing to wait on but a status label that may not exist.
* **The Pattern:** `c.Announce(text, assertive)` speaks `text` at the end of the pass through two live regions that take turns, so a repeated message is spoken again; `assertive` interrupts, keep it for errors. The announcement is a `label` flagged `live` in `imzero2 drive`'s tree, so a scene can `wait` on `valueContains`. A list the person moves a cursor through is `c.AccessibleList(name, len)` around its rows, each row a `c.AccessibleListItem(key, index, selected, current)`: the list is one node with its length, each row says its position, and the current row is the list's active descendant (ADR-0363 (proposed) §M2).

## Gallery Scroll-Host Layout — Side Panels Collapse, and the Tour Hides It
* **The Symptom:** A widget-gallery demo puts a control column beside a filling content area with `c.PanelLeftInside(...)` + `c.PanelCentralInside()`. The screenshot tour looks perfect, but in the *interactive* gallery the left panel collapses to a sliver and clips its controls while the central area fills wide. Related symptoms from the same layout: a fixed-width output column (`UiSetMaxWidth`) strands dead space on the right of a wide window with its scrollbar floating mid-pane, and a `DockArea` overflows / clips instead of scrolling.
* **The Cause:** The two demo hosts are not equivalent. The **TestDriver** (tour; `IMZERO2_SCREENSHOT_DIR` set) wraps each demo in a bounded `c.AllocateUiAtRect(0, 0, stageW, stageH)` — finite width **and** height, with a real region for side panels to claim. The **InteractiveDriver** (the gallery you click around in) wraps each demo in `c.ScrollArea().Vscroll(true).AutoShrink(false, false)` — full host width but **unbounded, scrollable height**, and **no CentralPanel region**. egui side panels (`SidePanel` / the `*Inside` variants) size against a CentralPanel region; inside a bare scroll area they get a degenerate width and clip. A `DockArea` (egui_dock fills its allocated rect) has no finite height to fill in the vscroll, so it clips. The tour's bounded rect papers over both — which is exactly why a tour-only "fix" readily regresses the gallery.
* **The Pattern:** **Author gallery-demo layouts for an unbounded-height, full-width scroll host.**
  - Top-level split: a plain `c.Horizontal()` — pin the control column to its fixed-control width (`UiSetMinWidth` + `UiSetMaxWidth`) and leave the content column **unconstrained** so the dock / scroll area inside fills the remaining width. Do **not** use `*Inside` side panels in a gallery demo. (A standalone *app* with its own `c.Window` may use them — the Window supplies the region the gallery's scroll host lacks; cf. `regex_explorer`.)
  - Give any `DockArea` / canvas a **bounded height** via `c.UiSetMinHeight(...)` before it, so it has a finite rect in the vscroll.
  - Fill content panes with `c.ScrollArea().AutoShrink(false, false)` so they occupy the full pane width (scrollbar at the pane edge, not mid-pane).
  - **Verify host-dependent layout in the interactive gallery, not the tour.** The tour is ideal for deterministic *content* checks (syntax highlighting, per-widget rendering) but a poor proxy for fill / clipping / bounded-height behaviour.
  ```go
  // WRONG — side panels collapse in the gallery's scroll host, clipping the editor
  for range c.PanelLeftInside(ids.PrepareStr("editor")).DefaultSize(540).Resizable(true).KeepIter() { renderEditor() }
  for range c.PanelCentralInside().KeepIter() { renderOutput() }

  // RIGHT — fixed control column + unconstrained fill column + bounded dock
  for range c.Horizontal().KeepIter() {
      for range c.Vertical().KeepIter() {
          c.UiSetMinWidth(560); c.UiSetMaxWidth(560)   // controls are fixed-width
          renderEditor()
      }
      for range c.Vertical().KeepIter() {              // unconstrained → fills remaining width
          c.UiSetMinHeight(360)                        // a DockArea needs a finite rect in the vscroll
          renderOutput()                               // DockArea + ScrollArea(AutoShrink(false,false)) fill the pane
      }
  }
  ```

### The mirror image — embedding a floored widget in a *bounded* host (`FillHost`)

That `UiSetMinHeight(...)`-before-a-`DockArea` floor is a **scroll-host device**. Reuse the same widget inside a host that is *already* bounded — a dock-tab leaf, a fixed `PanelCentralInside`, a windowed app's central region — and the floor turns from load-bearing into a bug: when the host is **shorter** than the floor, the widget forces itself past the host's rect, and a *nested* `DockArea` then paints its tab-bars / separators / stray empty leaves across the neighbouring panes. It can look fine at rest, but the moment a pane's `ScrollArea` scrolls that oversized viewport the scroll gesture leaks into the outer dock and the layout tears (the play **Schema** tab overflowing its leaf was exactly this).

* **The Pattern:** **gate the floor behind an `Input.FillHost bool`.** The widget keeps the floor for the gallery (default `false`); a bounded host sets it `true` and the widget fills the host rect instead.
  ```go
  type Input struct {
      // ...
      FillHost bool // host already bounds our height — fill it, don't floor to dockMinHeight
  }

  func Render(in Input) {
      for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
          if !in.FillHost {                 // gallery (unbounded scroll host) → floor
              c.UiSetMinHeight(dockMinHeight)
          }                                 // bounded host (FillHost) → fill the leaf
          for dock := range c.DockArea(in.Ids.PrepareStr("...")) { /* ... */ }
      }
  }
  ```
  - **Carry `FillHost`:** `schemaview.Input` and `mappingplanview.Input`. The gallery demos leave it `false`; play's Schema dock-tab (`apps/play/play_schema_panel.go`) sets it `true`.
  - **Inlined floor, no field:** an *app* that owns its dock and always renders into a bounded window may keep an unconditional floor **iff** the window is guaranteed ≥ the floor — the floor is then a no-op that fills the window (e.g. a 620 px floor inside a window that is never below 760 px). Resizing such a window below the floor reintroduces the overflow, so prefer `FillHost` (or drop the floor) for any widget that can also land in a short bounded host.
  - **Verify in the real bounded host, not the gallery/tour** — the inverse of the caveat above. The overflow only shows where the host is bounded *and* shorter than the floor; the play window (or a resized leaf), not the demo, is the falsifier.

## Table Stops Short of Its Pane (Etable Auto-Fit)

* **The Symptom:** An `EndETable` that is the whole content of a dock tab, a central panel or a split leaf draws about 400 px of rows and then stops. The rest of the pane is empty, with no scrollbar to say there is more, and the table does not grow when the window does. The row count makes no difference: 12 log lines or 500 processes, the table ends in the same place. Resizing the pane *smaller* than 400 px shows the other half of it — the table overflows and is clipped by the pane.
* **The Cause:** An etable does not take the room around it. Left alone it asks for its natural height (header rows + body rows + a scrollbar margin) capped at `ETABLE_AUTOFIT_CAP_PX` = 400. That cap is not a mistake and cannot be dropped: an etable's parent is often *unbounded* — an auto-sized `Window`'s inner ui reaches to the bottom of the screen, a `Vscroll` `ScrollArea` accepts any content height it is offered — and a table that measured such a parent and believed the answer would ask it for 180 000 px of content on a 10k-row result. Nothing at the call site distinguishes an unbounded parent from a pane, so the binding assumes the former.
* **The Pattern:** **Say which one it is.** A table that owns its pane declares `FillPane(true)` and gets the room left in the parent, whatever the rows need — read on the Rust side at the point of allocation, so there is no probe to key and no frame of lag. A table that should stay as short as its content declares `MaxHeight(h)`, which is a *ceiling*: the rows decide, and `h` bounds them.
  ```go
  // WRONG: the table owns the tab, but takes 400 px of it
  et := c.EndETable(ids.PrepareStr("rows"), n, rowH, 1, 0).Striped(true)

  // RIGHT: the table owns the tab and is the last thing in it
  et := c.EndETable(ids.PrepareStr("rows"), n, rowH, 1, 0).
      Striped(true).
      FillPane(true)

  // ALSO RIGHT, different intent: a popup's log, as tall as its rows, never
  // taller than 252 px. Do NOT hand over min(natural, 252) — the binding
  // knows the natural height and applies the min itself.
  et := c.EndETable(ids.PrepareStr("history"), n, rowH, 1, 0).MaxHeight(252)
  ```
  Both, together, mean "take the pane but never more than `h`".

  Two things follow from `FillPane` reading the parent:
  - **Do not use it in an unbounded parent.** In an auto-sized `Window` or a vscroll `ScrollArea` there is nothing to fill and the table grows the parent instead of fitting it. That is the case the 400 px cap exists for — leave those tables on the default. A `Tab` body is *not* one of these: egui gives a `ScrollArea`'s content ui a max_rect the size of the visible viewport, so a dock tab body measures its leaf.
  - **Place it last in the pane.** It claims the room from the cursor down, so anything emitted after it is pushed out of view.

  A widget that wraps an etable and cannot know its host's intent (`widgets/tree`, `widgets/fsbrowser`) takes the ceiling as an `Input.MaxHeight` and leaves the choice to the embedder, which feeds it a pane height from `c.CapturePaneSize`.

## A Pane That Clips but Does Not Scroll (ScrollArea Bounded From Outside)

* **The Symptom:** A block that should stop at a ceiling and scroll past it —
  `c.UiSetMaxHeight(h)` in a scope of its own, a `c.ScrollArea().Vscroll(true)`
  inside it — stops at `h` exactly as asked, and the content past `h` is
  **unreachable**. No scrollbar appears, the wheel over the block scrolls
  whatever encloses it (the dock leaf, the window) or nothing at all, and
  `scroll_into_view` on a node below the fold does nothing. Changing `h` moves
  the boundary, which is what makes it look like the ceiling is working.
* **The Cause:** `set_max_height` on the ui that *holds* the area bounds what
  the area is allocated, and the area's content ui is bounded with it. The area
  then measures its content as fitting its viewport, so by its own account there
  is nothing to scroll: no bar, and no claim on the wheel — which is why the
  gesture lands on the enclosing scroll area instead. The clip you see is the
  area clipping content it does not believe overflows.
* **The Pattern:** **Put the ceiling on the scroll area, not around it.**
  `MaxHeight(h)` is egui's `ScrollArea::max_height`, and it bounds the viewport
  while leaving the content free to be taller — which is the whole definition of
  scrollable. Leave vertical auto-shrink ON so it stays a ceiling: short content
  occupies its own height and only taller content scrolls.
  ```go
  // WRONG: stops at 220 and hides the rest for good
  for range c.Vertical().KeepIter() {
      c.UiSetMaxHeight(220)
      for range c.ScrollArea().Vscroll(true).AutoShrink(false, true).KeepIter() { body() }
  }

  // RIGHT: a ceiling on the viewport; the overflow scrolls
  for range c.ScrollArea().Vscroll(true).MaxHeight(220).AutoShrink(false, true).KeepIter() { body() }
  ```
  `UiSetMaxHeight` keeps its other uses — a ceiling on a block that is *meant*
  to clip, a fixed box for a glyph (§12 "Content Drawn at the Left…") — it is
  only the pairing with a scroll area that does not do what it reads as.
* **Diagnosing it:** the tell is in the accessibility tree, which reports layout
  rects: dump it, scroll, dump again. A scrolling area moves its content's `y`
  by the wheel delta; a clipping one leaves every row where it was. A capture
  alone cannot tell the two apart, because both show the same picture.

---

# 13. Culling, Block Skipping, and Register Mechanics

This section describes the internal machinery that keeps the FFFI message stream and register state consistent when blocks are collapsed, closed, or otherwise skipped.

## 13.1 The Global Register File

The Rust interpreter maintains a set of **global registers** that act as staging areas between push operations and consuming widgets. They are **not** scoped to any block — all widgets in a frame share the same register file.

| Register | Rust Field | Pushed By | Drained By |
|:---|:---|:---|:---|
| **Atoms** | `r0_atoms` | `Atoms().Text(...)`, `Atoms().BeginRichText(...)` | Widgets with `structAtoms()` arg: `Button`, `LabelAtoms`, `MenuButton`, `RadioButton` — via `std::mem::take(&mut self.r0_atoms)` |
| **WidgetText** | `r1_widget_text` | `WidgetText` apply code (drains `r0_atoms` into it), `WidgetText().Text(...)` | Widgets with `structWidgetText()` arg: `Label`, `CollapsingHeader`, `Window`, `ComboBox`, `TableCellRichText` — via `std::mem::take(&mut self.r1_widget_text)` |
| **Color32** | `r11_color32` | `Color()` evaluated arg (legacy) / synthesised inline by `c.PutColorAsRetainedColor32` for `color.Color` literal variants (ADR-0003) | Widgets with `.AsColor()`-annotated `EvaluatedArg(Color32)`: `Frame.Fill/Stroke/Shadow`, `ProgressBar.Fill`, `Atoms.RichTextColored`, `CodeViewJob.Section` |
| **Table columns** | `table_columns` | `TableColumn` | `Table` drain node |
| **Table headers** | `table_header_texts` | `TableHeaderText` | `Table` drain node |
| **Table cells** | `table_cells` | `TableCellText`, `TableCellRichText` | `Table` drain node |

### Register Lifecycle Within a Frame

1. **Push**: A registered or evaluated node writes data into the register.
2. **Drain**: A consuming widget or drain node calls `std::mem::take` (evaluated args) or `.drain(..)` (registered nodes) to consume the data.
3. **Safety net**: `prepare_next_frame()` clears any non-empty registers at frame boundaries and logs a debug warning. This catches programming errors where a push has no matching drain.

## 13.2 Evaluated Arguments: Always Consumed

Evaluated arguments (`structAtoms()`, `structWidgetText()`, `structColor32()`) are embedded inside their parent widget's message via `SpliceRetained`. On the Rust side, the parent widget calls `interpret_inner` to evaluate the argument and then immediately calls `std::mem::take` on the target register. This sequence runs **unconditionally** — before any `u.is_some()` check:

```rust
// Button handler (interpreter.rs)
let atoms = {
    let (f2, _) = self.read_from_repr(FuncProcId::from_repr)...;
    self.interpret_inner(c, u, &f2, d+1);   // evaluates Atoms opcode
    std::mem::take(&mut self.r0_atoms)       // ALWAYS drains register
};
let mut w = egui::Button::new(atoms);
// ... builder methods ...
self.apply_widget(w, u, f, Some(i));         // skips if u is None
```

**Consequence**: Even when a widget is culled (`u` is `None`), its evaluated arguments are read from the stream and the registers are drained. The widget is constructed but `apply_widget` returns `None` without rendering. The register is left clean.

## 13.3 Culling on the Rust Side

### Widgets

`apply_widget(w, u, f, i)` checks `u.is_some()`:
- **`Some(ui)`**: Renders the widget, captures response flags.
- **`None`**: Logs `"late culled widget"`, returns `None`. No rendering, but the widget's arguments and builder methods have already been consumed from the stream.

### Blocks: Two Distinct Culling Scenarios

**Scenario A — Block decides to cull its own children** (e.g., Window closed, CollapsingHeader collapsed):

The block's egui call returns a result indicating the body was not shown. The block then calls `interpret_outer(ctx, &mut None)` to drain all child messages from the stream without rendering them. Example from Window:

```rust
if retr.is_none() {
    // Window closed
    resp2.insert(ResponseFlags::BLOCK_SKIPPED);
    self.interpret_outer(ctx, &mut None);   // drain children
}
```

All child opcodes are processed with `u=None`. Their evaluated args drain registers normally. Their `apply_widget` calls skip rendering. The `End` sentinel terminates the drain loop.

**Scenario B — Block is already inside a culled context** (`u` is already `None`):

Most blocks guard their body with `if u.is_some()`:
```rust
// Horizontal (and Frame, ScrollArea, ComboBox, CollapsingHeader, etc.)
if u.is_some() {
    u.as_mut().unwrap().horizontal(|ui| {
        self.interpret_outer(c, &mut Some(ui));
    });
} else {
    self.interpret_outer(c, &mut None)?;
}
```

When `u` is already `None`, the else arm drains the block's own children and its `End` sentinel without rendering, so the parent's drain loop reads a balanced stream (§13.4).

### Table Drain Node: The Cleanup Reference Pattern

The `Table` drain node demonstrates explicit register cleanup under culling:
```rust
if u.is_some() {
    // ... render table using table_columns, table_header_texts, table_cells ...
} else {
    self.table_columns.clear();
    self.table_header_texts.clear();
    self.table_cells.clear();
}
```

New registered-node patterns should follow this: **always clear registers in the else branch** of the drain node.

## 13.4 Go-Side Yield Always — Rust Drains When Collapsed (ADR-0012)

Block iterators **always yield**. Rust drains body opcodes when egui says the block is collapsed; the previous-frame `BLOCK_SKIPPED` flag is now an **advisory** signal for app-level perf decisions, not a structural gate.

```go
func (inst WindowFluid) KeepIter() iter.Seq[...] {
    inst.r.WriteOpCode(uint32(WindowMethodIdBuild))
    r := inst.r.BuildRetained()
    return func(yield func(...) bool) {
        defer func() { inst.idGen.PopIdFromStackChecked(inst.id) }()
        r.SyncRetained()                    // send block header to Rust
        defer func() { End() }()            // always send End sentinel
        yield(...)                          // user code runs, emits children
    }
}
```

**Why the gate was removed.** It read the previous frame's `BLOCK_SKIPPED` and decided whether to emit body opcodes this frame. On a closed→open click, Rust toggled egui's open state in the same frame the click landed but Go had already chosen *not* to emit body content (gate read frame N-1 = skipped). Result: a one-frame "open header with empty body" flicker per level of nested collapsible. See ADR-0012.

**Why this is now safe (framing).** Every Rust block apply code in [`egui2_definition_d_blocks.go`](../../../public/thestack/imzero2/egui2/definition/egui2_definition_d_blocks.go) carries an explicit `else { interpret_outer(c, &mut None)?; }` arm. Each block drains its own body and `End` sentinel when its `u` is `None` (parent culling). A collapsed parent's drain therefore reads a balanced stream and terminates only on its own `End` — Scenario B's "leak nested End to the parent" failure mode is eliminated by construction.

### Frame Sequence for a Window Transitioning Open → Closed

| Frame | Go Side | Rust Side | Register State |
|:---|:---|:---|:---|
| **N** (open) | Yields. Emits children. | Window open. Renders children with `u=Some(ui)`. Response: no skip. | Atoms pushed and rendered. |
| **N+1** (user closes) | Yields. Emits children. | Window closed (animation may still call closure during animation). If body not rendered, drains via `interpret_outer(ctx, &mut None)` and sets `BLOCK_SKIPPED`. | Atoms pushed; drained or rendered depending on animation phase. |
| **N+2** (steady closed) | Yields. Emits children. | Window closed. show() does not call closure; Rust calls `interpret_outer(ctx, &mut None)` which recursively drains every block (each block's else-arm drains its own body + End). Response: `BLOCK_SKIPPED`. | Atoms pushed and drained (not rendered). |

**Cost characterization.** Bodies emit every frame, regardless of collapse state. For a tree of N nested collapsibles, the wire carries N body emissions per frame in steady-state-collapsed; Rust drains them. For tiny bodies (a few labels) the cost is unmeasurable. For heavy bodies (treemap layout, force-layout graphs) callers should opt into app-level skipping:

```go
ch := c.CollapsingHeader(idCreator, label)
handle := ch.Handle()
for range ch.KeepIter() {
    if c.IsBlockSkipped(handle) {
        continue       // advisory; carries one-frame lag per ADR-0012
    }
    // heavy body
}
```

This is the same kind of skip the gate used to do, but **opt-in at the application level** rather than imposed on every block iterator. App-level skip reintroduces the one-frame click-to-open lag for the skipped portion, which is acceptable when the heavy body would otherwise fire every frame. ADR-0012 Phase 2 (retained bodies) is the long-term replacement for both.

## 13.5 Leaked Atoms

Atoms are built and drained inside one widget message (§6.5). If any remain at
the frame boundary, `prepare_next_frame()` clears them and logs (§13.1).

## 13.6 Message Framing and Stream Recovery

Each FFFI message is length-prefixed. `end_consume_message()` validates that the handler consumed exactly the expected bytes:
- **Under-consumed**: Skips remaining bytes (logs warning). Prevents stream corruption from incomplete handlers.
- **Over-consumed**: Panics. Prevents silent data corruption.

This framing is per-message, not per-block-hierarchy. Block children are separate top-level messages in the `interpret_outer` loop, not nested inside the parent's message frame.

## 14. Screenshot & Visual Testing Infrastructure

### 14.1 FFFI2 Commands

Three procedural commands support programmatic screenshot capture:

| Go API | Purpose |
|---|---|
| `c.RequestScreenshot("/path/to/file.png")` | Captures the current frame as PNG. Uses `ViewportCommand::Screenshot` with the path carried via `UserData` round-trip (1-frame delay). |
| `c.MoveWindowToTop(ids.PrepareStr("name"))` | Brings a window to the foreground via `ctx.move_to_top(LayerId)`. |
| `c.SetWindowCollapsed(ids.PrepareStr("name"), true/false)` | Programmatically collapses/expands a window by manipulating its `CollapsingState`. |

**Timing**: `RequestScreenshot` is async. The request is sent on frame N, eframe captures `glReadPixels` after painting frame N, and the `Event::Screenshot` arrives on frame N+1. The Rust-side `handle_screenshot_event()` extracts the path from `UserData` and writes the PNG. No register or interpreter state is needed.

**ID re-preparation**: `SetWindowCollapsed` and `MoveWindowToTop` both consume the ID via `Derive()`. To call both on the same window, re-prepare the ID between calls:
```go
ids.PrepareStr("mywindow")
c.SetWindowCollapsed(ids, false)
ids.PrepareStr("mywindow")   // re-prepare
c.MoveWindowToTop(ids)
```

### 14.2 Screenshot Tour

Set `IMZERO2_SCREENSHOT_DIR` to a directory path to capture every demo window in isolation:

```bash
IMZERO2_SCREENSHOT_DIR=/tmp/screenshots bash hmi.sh
```

Writes a PNG for each demo in the registry, named after the demo.

The driver lets each demo settle for a few frames before it captures and advances.

**Capturing under the light theme.** `IMZERO2_THEME=fresh` selects the
light theme of ADR-0258 for the whole process — the Rust overlay and the
Go token mirror both read it at launch, and there is no runtime switch —
so the same tour command captures every demo under either theme. A widget
that still looks dark under it has a hard-coded dark colour; move it onto
a `styletokens` spine token, which leaves the dark palette unchanged. The settle frame is necessary because collapse/uncollapse commands take effect on the next frame.

**A capture only proves what its font stack can show.** Whatever lane you verify in — this tour, an `imzero2 drive` scene, an `egui-mcp` session — the run is only as representative as the fonts that host loaded. A headless scene launched without `--fallbackFontTTF` renders a *different* glyph for any codepoint missing from the main font than a desktop launch does, at a different size and baseline; §12 "Oversized, Off-Centre Glyph" is that defect, invisible across four rounds of headless verification and obvious in the first desktop screenshot. Pass the same font flags your users' host passes, or treat glyph appearance as unverified.

### 14.3 PaintCubicBezier

A cubic bezier curve paint command bound to egui's native `CubicBezierShape`:

```go
c.PaintCubicBezier(startX, startY, cp1x, cp1y, cp2x, cp2y, endX, endY, strokeRgba, strokeWidth).Send()
```

All coordinates are canvas-relative (translated to screen coords at render time by PaintCanvas). The bezier is rendered via `painter.add(CubicBezierShape)` for hardware-accelerated tessellation.

### 14.4 Hover, tooltips and accessibility on painted marks — hit regions

A mark drawn with `c.Paint*` gets its hover, its tooltip and its accessibility node from a **hit region** declared beside it, with the same geometry, before the `PaintCanvas` that drains it (ADR-0149, update of 2026-11-01):

```go
c.PaintCircleFilled(x, y, r, col).Send()
c.PaintHitCircle(ids.PrepareSeq(uint64(i)), x, y, r+2).   // also PaintHitRect, PaintHitPolygon
	Label("R4 · Payment fraud").                          // accessible name + the tooltip's strong first line
	Tooltip("Likelihood 20%–60% / yr\nImpact €20k–€400k"). // plain-text body
	Send()                                                 // or SendResp() for last frame's flags
```

- **The host hit-tests, Go does not.** Of the regions under the pointer, the one declared **last** wins; the winner's tooltip shows at the pointer in egui's tooltip layer — above the page, not clipped by the canvas, no tooltip delay. Do not read the canvas cursor back and re-test geometry in Go, and do not paint a tooltip into the canvas: that was the pattern this replaced, and it was a frame late and cut off at the canvas edge.
- **A tooltip's text may change under a resting pointer.** The tooltip follows it, wider or narrower, as long as the region keeps its id. An id made from the text or from a figure in it opens a new tooltip each time, which flickers over live data.
- **Read-back is by the region's id**, like a widget: `SendResp()` returns last frame's `HasHovered` (the winner only), `HasPrimaryClicked` (a click on it, or Enter/Space while focused) and `HasFocus`. The id must be stable across frames — an ordinal under the view's own scope is fine.
- **Rich body:** `.TooltipUi(func(){ … })` captures ordinary widgets (a `Grid`, `LabelAtoms`) as a deferred block, drawn under the label and text.
- **Accessibility:** a labelled region is a node (role `unknown`, its label as name, bounds clipped to the canvas), so a scene can `{"do":"hover","name":…,"role":"unknown"}` a mark instead of aiming at pixels. `.Focusable()` makes it a Tab stop that shows its tooltip and a focus ring while focused; it is opt-in because a dot plot would otherwise add dozens of stops.
- **Hover only.** A region never takes a click or a drag from the canvas or a `PaintSenseRegion` under it; no region wins while anything is being dragged. Inside a `paintAbsoluteOverlay` regions are dropped with a warning.
- **ImPlot `Custom` items** declare regions from the closure with `d.Ids`, scoped per item: `c.PaintHitCircle(d.Ids.PrepareSeq(uint64(i)), d.T.PxX(x), d.T.PxY(y), r)`. No second `CustomUnclipped` closure redoing the geometry.
- **When not to use it:** a widget that already picks in Go over its own registers for click and drag (graphview, `layeredgraph/view`, ADR-0228 §SD6) gains nothing for picking; a region still buys it a tooltip and an accessibility node — both take them for the names of their nodes, up to a few hundred, keeping their pick (`layeredgraph/view` lets the host declare its own through `RenderOpts.NodeRegion`). Each region costs a few bytes on the wire, an r7 entry, and an egui widget when labelled — fine for hundreds of marks, not for a ten-thousand-point scatter.

### 14.5 A painted widget, checked

What egui does for a button nobody does for a mark that is painted. Before calling a painted widget done:

- **Text is measured, not estimated by its length.** `textmetrics` (or `implot.Elide` for a caption in a plot) says how wide a text is in the face it is drawn in; `textmetrics.Elide` cuts it. Do not write another `shorten`. What was cut is in the tooltip.
- **Numbers come from one place.** A default formatter is `humanfmt.Number`, `Compact`, `Percent`, `Share`, `Bytes` or `Span`. A widget whose numbers have a unit takes a `FormatValue func(float64) string` from its caller; an app that has the column passes the column's gloss (`gloss.NumberFormat`, ADR-0186).
- **Every mark a person points at has a hit region** with a `Label` (§14.4), at most a few hundred of them, and an id made from what the mark stands for or its ordinal, never from text that changes.
- **Hover changes nothing about the layout.** A readout has a line of its own that is there when nothing is hovered, and says what to do then.
- **Data that is replaced while it is looked at** leaves the selection, the zoom and the tooltip where they were, keyed by what they stand for; see V6 in the keelson-ux skill.
- **Keys, where the widget takes focus** (`Focusable`, `CaptureKeys`): arrows move, Home and End go to the ends (on a two-dimensional canvas Home shows everything), Enter does what a click does (Space alone where the app has a chord on Enter: a capture takes a key with any modifier), Escape goes back one step (clears the selection, leaves the drill), and is left to the window when there is nothing to go back from.
- **Gestures**: a drag moves, Ctrl+scroll zooms, a double-click shows everything again. The plain wheel scrolls the page the widget is on, unless the widget owns its pane.
- **One hint line** names the gestures that cannot be seen, in the words the other widgets use.
- **Looked at** in the dark and the light theme, at a third of the width it was made for, with no data, one item and too many.

## 15. Binding an External egui Widget Library

Distilled from `egui_dock`, `egui_table`, `egui_plot` (whose bridge has since been retired in favor of the implot port, ADR-0149), and `egui_graphs` (whose `c.Graph` binding has since been removed in favor of the pure-Go `widgets/graphview`, ADR-0224 — the `egui_graphs` snippets below quote that former binding to show the shapes, and name nothing in the tree any more). When the widget you're wrapping isn't just a leaf painter but brings its own state (layout positions, selection, scroll, drag offsets) or its own callback-driven API, these patterns recur.

### 15.1 State location — pick the right bucket

| Bucket | When | Examples |
|---|---|---|
| **Per-frame register** — `Vec<FooData>` on the interpreter, cleared in `prepare_next_frame()` | Pure accumulators. The drain widget consumes all of it and the buffer is empty at frame end. | `table_cells`, `paint_cmds` |
| **Retained HashMap keyed by widget id** — `HashMap<u64, State>` on the interpreter, *not* cleared per-frame | Library owns state that must survive frames (positions, selection, collapse, scroll) | `dock_states` (egui_dock layout) |
| **Local scope in apply code** — `RefCell`, channel, `&mut Vec`, closure captures | Only needed for the duration of this frame's `ui.add_sized(…)` call | an event-sink `frame_events` (§15.5), `EtPrefetchInfo` visible-range probes |

The retained-HashMap pattern is **the** way to bind a stateful library. Go is authoritative about which entities *exist*; the library is authoritative about each entity's layout / position / selection. Every frame Go re-declares the topology, the apply code reconciles (remove-missing + add-new + update-in-place), and the library continues with the same state slot untouched by the reconciliation.

For reconciliation performance, keep a bidirectional map `HashMap<u64_go_key, library_index>` inside the state struct so reconcile and edge/child lookups stay O(1) — scanning the library's container every frame is a trap.

### 15.2 Multi-instance safety — always thread a unique id in

Most egui libraries expose `.with_id(Option<String>)` / `.id_source(...)` on their widget builder. **Two instances without a unique id silently share internal state** (pan/zoom transform, selection, drag, animation). Symptoms: the second widget clusters all its nodes at (0, 0), or has an inexplicably offset pan, or loses its selection when the first widget is interacted with.

Rule: in the apply code, pass the FFFI2 widget gid through:
```rust
.with_id(Some(gid.to_string()))
```
where `gid = {{Id}}.value()`. The short gid is already globally unique and non-zero — don't compose `"prefix-{gid}"`, it just allocates without adding anything.

If the library only takes an `egui::Id`, use `egui::Id::new(gid)` directly — avoids the `to_string()` allocation entirely.

### 15.3 Canvas sizing — fill by default, fixed on opt-in

`ui.add_sized(vec2(w, h), &mut view)` with hard-coded pixel values *does not flow with window resizes* — egui gives you exactly the rect you asked for. For canvas-shaped widgets (graphs, plots, code views) the natural default is "fill available space along both axes".

Pattern: accept `.Width(f32)` / `.Height(f32)` builder methods, default to `0.0`, interpret zero as "use `ui.available_size()` for that axis":
```rust
let avail = ui.available_size();
let size = egui::vec2(
    if gv_width  > 0.0 { gv_width  } else { avail.x },
    if gv_height > 0.0 { gv_height } else { avail.y },
);
```
Users who want a fixed pixel size call `.Width(500)`; everyone else gets flow-with-container for free.

### 15.4 Runtime-switchable library generics — dispatch with `macro_rules!`

egui libraries often pin non-trivial generics at the widget type (`GraphView<…, LayoutState, Layout>`, `TableBuilder<…, Delegate>`, etc.). When the user wants to pick the variant at runtime, you get one match arm per variant, each otherwise identical. Rather than copy the 8-line `GraphView::new().with_id().with_interactions()…ui.add_sized()` block four times, use a `macro_rules!` local to the render function:

```rust
macro_rules! render_variant {
    ($S:ty, $L:ty) => {{
        let mut view: egui_graphs::GraphView<'_, …, $S, $L>
            = egui_graphs::GraphView::new(&mut state.graph)
                .with_id(id.clone())
                .with_interactions(interaction)
                /* …all shared builder methods… */;
        ui.add_sized(size, &mut view);
    }};
}
match layout_kind {
    GRAPH_LAYOUT_FORCE_DIRECTED => render_variant!(FruchtermanReingoldState, LayoutForceDirected<FruchtermanReingold>),
    /* etc. */
}
```
The type parameters are the only thing that varies; every other knob stays in one place. Generic helper *functions* don't work here because calls like `GraphView::<…>::fast_forward(...)` need the full generic list at the call site — a macro splices it cleanly.

Switching variant at runtime discards the prior variant's state (different state types occupy the same egui id slot); document that or fire a reset on switch.

### 15.5 Callback / event streams — scoped sink + push to register

Libraries with event subscriptions typically accept `dyn Trait` or `crossbeam::channel::Sender<Event>`. Neither plays well with `&mut self.interpreter` borrows. The pattern that works without contortion:

```rust
// Scoped to one frame's render call.
let frame_events: std::cell::RefCell<Vec<egui_graphs::events::Event>> =
    std::cell::RefCell::new(Vec::new());
let sink = |e: egui_graphs::events::Event| {
    frame_events.borrow_mut().push(e);
};
{
    let mut view = /* build widget */ .with_event_sink(&sink);
    ui.add_sized(size, &mut view);
}                                                // view dropped → sink borrow released
for e in frame_events.into_inner() {
    /* translate + push to self.graph_events_pending */
}
```

The closure borrows the `RefCell` — local to the apply code. After `view` drops, the borrow is released and we own the Vec. Then translate library-internal ids (petgraph NodeIndex, egui_table CellInfo) into Go-side u64 keys via the retained state and push to a global pending register for a fetcher to drain.

### 15.6 Optional-tunable builder methods — twin `_set` flags

When exposing a library state field that's typically owned by the simulation (FR damping, hierarchical row_dist, etc.) but the Go side wants to *occasionally* override it from a slider, a per-frame "set-if-called" pattern keeps the simulation's running bookkeeping intact. Each builder method flips two locals:

```go
BeginMethod("layoutDamping").Arg("dp", ctabb.F32).
    CodeClientRust(rustClientCode("fr_damping = dp; fr_damping_set = true;\n")).EndMethod().
```

Defaults: `let mut fr_damping = 0.0; let mut fr_damping_set = false;` — the value only matters when the flag is true. Apply code loads the library's current state, overlays only the touched fields, writes back:

```rust
if any_set {
    let mut s = egui_graphs::get_layout_state::<S>(ui, id.clone());
    if fr_damping_set { s.damping = fr_damping; }
    /* …other fields… */
    egui_graphs::set_layout_state(ui, s, id);
}
```

This avoids sentinel-value fragility (`0.0` meaning "unset"?) and preserves any simulation-managed fields we don't expose (`step_count`, `last_avg_displacement`).

### 15.7 IDL pitfall — backticks inside Go raw strings

`rustClientCode(\`…\`)` uses a Go raw-string literal. A backtick character anywhere inside — even in a code-style comment like `` `\`_set\`` flag`` `` — terminates the raw string early and the Rust snippet fragments into broken Go. Symptom: a `syntax error: unexpected name <rust_local> in argument list` during `go build` of the `definition` package, pointing at what *looks* like valid Rust. Fix: never put backticks inside the rust-code raw string; use plain quotes, asterisks, or nothing.

### 15.8 Verification shortcut

- Add a short-lived `tracing::info!(…)` inside the drain/apply for the duration of bring-up (node count, pending lengths, edges added this frame). Remove before committing.
- For visual checks, run `IMZERO2_SCREENSHOT_DIR=/tmp/verify bash rust/imzero2/hmi.sh` and inspect `<window>.png`. Beware the tour's short settle time isn't enough for libraries that do first-frame geometry (force-directed convergence, etc.) — the screenshot captures an un-settled state; that doesn't mean the binding is broken.

## 16. portolan — the slippy map, its overlays and H3

The slippy map is a Go widget on the painter lane (ADR-0204: Leaflet's map core ported; package [`widgets/portolan`](../../../public/thestack/imzero2/egui2/widgets/portolan/)), not an opcode: there is no map IDL, no Rust glue, and the host's only involvement is `paintImage` for the tiles and the canvas registers for input. The former `walkersMap` binding (ADR-0056) left at ADR-0204 M4 — `c.WalkersMap`, `c.MapMarker`, `c.H3Region`, `fetchR15WalkersCameras` and `StateManager.GetWalkersCamera` do not exist any more. The gallery demo [`egui2_hl_portolan_demo.go`](../../../public/thestack/imzero2/egui2/demo/apps/widgets/egui2_hl_portolan_demo.go) exercises everything below.

### 16.1 API surface, in one page

| What | Go | Shape |
|---|---|---|
| The map | `portolan.New(ids, scopeKey, portolan.Options{...}) *Map` | `Options`: `Source` (`TileSource`, OSM by default), `Loader` (`LoaderOptions`), `Center`, `Zoom`, `CRS` (EPSG3857 by default; `EPSG4326`, `EPSG3395`, `Simple`), `MinZoom/MaxZoom` + `Has*`, `MaxBounds`, `ZoomSnap` (0 = continuous), `ZoomDelta`, `NoDragging/NoScrollWheelZoom/NoDoubleClickZoom/NoPinchZoom/NoBoxZoom/NoKeyboard/NoZoomAnimation`, `WheelPans` (the wheel scrolls like a page; the zoom modifier, which egui reports as a zoom, still zooms; `m.SetWheelPans`), `Handlers` (inertia, viscosity, wheel knobs — Leaflet's defaults), `Background`, `HideAttribution`, `NoTiles` |
| Basemap from the environment | `basemap.PortolanSource()`, `basemap.PortolanLoader(basemap.NewTiles(ctx.Bus(), purpose))` | the `BOXER_MAP_TILE_*` vars as a `TileSource`; tiles fetched through the host's `runtime.net.http.fetch.basemap` destination (ADR-0262), so the app declares `basemap.ClientCaps(reason)`. A loader without a fetcher fetches nothing; every app's map goes through these |
| Tiles from pixels, not a URL | `portolan.LoaderOptions{Pixels: src}` with `src` a `portolan.TilePixelsI`; `m.InvalidateTiles()`; `Options.NearestTiles` / `m.SetNearestTiles(on)` | the loader's workers ask `src.TilePixels(ctx, coords)` for each tile (0xRRGGBBAA, straight alpha, the source's tile size, transparent where there is nothing) instead of fetching a URL; nothing is cached. `InvalidateTiles` keeps the tiles on screen and asks for each again, coarser levels first — for a source whose content changed. `Options.UploadBudgetBytes` bounds what one frame ships; a tile over it is drawn from the texture the host holds and ships on a later frame. `TileSource.PreferFiner` takes the level at or above the view's zoom, so a tile is never drawn larger than it is. With `CRS: portolan.Simple` this is a tiled viewer for a raster: `widgets/imageview` (ADR-0373, ADR-0374) is the consumer, and what to copy — and for showing an image, a renderer's output (`imageview.SourceI`, `SetSource`) or a decoded tile store, use it rather than portolan directly: it adds the samples, the recipe, a sample cache, and the view, overlay and drag in image pixels |
| Draw | `m.Render(w, h, overlay func(portolan.Projector))`, `m.RenderFill(fallbackW, fallbackH, overlay)` | one canvas per frame; `RenderFill` takes the pane's captured size |
| The view | `m.View() *portolan.View` | Leaflet's Map view: `SetView/SetZoom/PanTo/PanBy/FitBounds/FitWorld`, animated `SetViewAnimated/SetZoomAnimated/SetZoomAroundAnimated/PanToAnimated/PanByAnimated/FlyTo/FlyToBounds/FitBoundsAnimated`, `Stop`, `Center/Zoom/Bounds/Size`, `LatLngToContainerPoint/ContainerPointToLatLng`, `SetMaxBounds/SetMinZoom/SetMaxZoom` |
| Readback | `ev := m.Render(...)` / `m.RenderFill(...)` returns `Events` (the `ViewEvents` plus `Clicked`/`ClickedOk`, the released box `Selected`/`SelectedOk`, and the box being dragged `Boxing`/`BoxingOk`); `m.Hover() (LatLng, bool)`, `m.ViewHash()`, `m.Loading()`, `m.Stats()`, `m.Health()`, `m.BytesShipped()`, `m.Reships()` | all from the map itself, one frame behind the host like every canvas register |
| Tiles | `m.SetSource(src)`, `m.Source()`, `m.SetNoTiles(on)` | a source switch restarts the pyramid at the current view and re-uploads under the same ids |
| Overlays (inside the callback) | `p.Marker`, `p.Label`, `p.Polyline`, `p.Polygon`, `p.ConvexPolygon`, `p.Image`; `p.ToCanvas/ToLatLng/View`, `p.Camera/CameraAt` | canvas-pixel painting through `c.Paint*`. A polyline, and a **convex** polygon, are projected, clipped to the padded viewport and simplified per frame (Leaflet's vector pipeline), so a geometry far larger than the view costs its visible part. A **concave** polygon is neither clipped nor simplified, only culled: the fill ear-clips the ring and an ear clipper needs a simple polygon, where Leaflet's canvas fill rule did not — clipping invents edges along the window and simplifying can make a ring cross itself, and both draw triangles the ring does not contain (ADR-0204's 2026-09-12 update). Prefer `ConvexPolygon` when the ring really is convex |
| A camera for a widget drawn over the map | `m.View().CameraAt(refZoom, origin)`, `p.CameraAt(...)`; `Camera(refZoom)` is the origin-less form | the map's transform as a `camera.Camera`, for hosted rendering (ADR-0228 §SD5); prefer the local-origin form |
| Offline geography (no tile server) | [`portolan/landoverlay`](../../../public/thestack/imzero2/egui2/widgets/portolan/landoverlay/): `Layer.Paint(p, atlas, Style)`, `Layer.Drawn()`, `DefaultStyle()` | fills land and strokes country borders from the `worldmap` atlas (vendored Natural Earth 110m admin-0) through the projector, so a `NoTiles` map still shows geography; culled per country against the viewport, buffers reused per frame. Coarse by design — a basemap stand-in at country-and-continent zooms, not a replacement for tiles past about zoom 8. The map does not depend on it |
| H3 cells and regions | [`portolan/h3overlay`](../../../public/thestack/imzero2/egui2/widgets/portolan/h3overlay/): `Layer.Cells`, `Layer.Region`, `ViewportCells`, `ResolutionForZoom` | boundaries and the dissolve come from the `h3` wasm bridge (`public/science/geo/h3`); the caller owns the `h3.Handle` — the map does not depend on the runtime |
| A gridded vector field (wind, currents) as particles | [`portolan/flowoverlay`](../../../public/thestack/imzero2/egui2/widgets/portolan/flowoverlay/): `New(src, Options)`, `Layer.Paint(p)`, `SetTime` / `SetStepPosition`, `At(ll)`, `Stats()`, `Close()` | ADR-0249. Reads a `vectorfield.SourceI` (`public/science/geo/vectorfield`: a windowed, step-indexed contract and an in-memory pyramid) on goroutines of its own and paints every trail in one `paintSegments` opcode. Takes no pointer, so it composes with a hosted graphview guest by call order. The animation shows direction and relative speed, not transport, and a trail is a streamlet, not a trajectory — the package doc leads with that. An animating layer keeps its window from idling (`Opts.Paused`). For a capture set `Opts.Synchronous` and `Opts.FixedTicks`. The recipe, including what a loader must normalise, is [doc/howto/vector-field-on-a-map.md](../../howto/vector-field-on-a-map.md) |

### 16.1a Debugging a painter-lane drawing: let the symptom's shape choose

A flicker in the map's country fills (ADR-0204 Updates) was located by the
shape of the symptom, not by reading the code. Reach for these before reading
the pipeline again.

- **Split the drawing and see which half is wrong.** Fill versus stroke,
  overlay on versus off, one layer at a time. A concave polygon's *fill* and
  its *outline* travel different paths — the fill clips the polygon
  (Sutherland–Hodgman), the stroke clips segment by segment (Cohen–Sutherland)
  — so "only the fills are wrong" names the path on its own. Build the toggle
  first, not fourth; it is usually a `Style` field and a checkbox.
- **Let the extent discriminate.** Garbage bounded by one item's own points
  cannot cross the widget. If a line spans the view, the geometry spans the
  view: look for a vertex far from where it belongs, not for a subtly wrong
  shape.
- **Measure the pipeline, do not read it.** Mirror the stages in a test over
  real data and count what comes out — duplicate vertices, self-intersections,
  extents, how many items survive each stage, and how those counts move with
  the zoom. A count that collapses above zoom 4 says "low zoom only" without
  anyone having to guess.
- **The SVG export serialises the mesh.** A `PaintPolygonFilled(...).Concave()`
  arrives as one `<polygon>` per ear-clipped triangle, so the triangulation is
  inspectable: parse the file and look for slivers, for triangles spanning the
  canvas, for vertices outside the world. It also captures **one frame**, so an
  artefact that changes every frame is easily absent from the one you take —
  a clean export is not an all-clear.
- **Suspect your own last change first.** A "fix" applied on reasoning rather
  than evidence is the likeliest cause of the next symptom.

The underlying trap, worth knowing before it bites: **this lane's concave fill
ear-clips the ring, and an ear clipper is defined only for a simple polygon**,
where the canvas fill rule Leaflet and the browser use asks nothing of it. Any
step that can make a simple ring non-simple — clipping it, simplifying it,
rounding it to whole pixels — is safe in a browser port's source and unsafe
here (ADR-0204's 2026-09-12 update).

### 16.2 Input is read the canvas way — and the map takes keyboard focus itself

The map owns a `PaintCanvas` with a sense region over it: the drag's origin is the sense region's press, positions come from the frame-end pointer (R20), and the view during a drag is the view at the press plus the offset from the origin (never a sum of per-frame deltas — that recipe lost 20 × 10 px of a 240 × 120 px drag). The wheel and the pinch arrive through the canvas's R23 row. None of that needs a `TabNoScroll`: the canvas captures the wheel while hovered, so a map sits under a plain `Tab`.

Arrow keys pan and Escape cancels a box zoom through a key-capturing Frame (ADR-0177) around the canvas. The map asks for focus on a press **and again on the click's release**: egui's default surrenders focus at a click's release when the focused widget is not the clicked one, so a press-time request alone leaves the arrows dead. If you wrap the map in something that takes focus on click, expect to lose the keys.

### 16.3 Overlays are drawn in the callback, with the frame's projector

The `Projector` is valid only inside the `Render` callback for that frame — it closes over the view the tiles were just drawn with. Compute geometry outside (cells, colours, simplification inputs) and only project and paint inside. `p.Image` carries the send-once protocol (pixels ship on a version bump or when the host reports the texture starved; pass the full slice every frame and let it decide) — the play Map panel's raster and the `mapraster` demo are the examples.

### 16.4 Two maps under one host differ by scope key

A map opens its own id scope from the `scopeKey` given at `New` and derives every child id under it (`portolan-canvas`, `portolan-area`, `portolan-keys`, the tile textures under a `tile` scope). Two maps under one stack therefore need only distinct scope keys; no host-side `c.IdScope` is required (ADR-0267 W4).

### 16.5 Headless and export

Tiles are painter images, so a headless PNG capture shows the basemap (unlike the removed binding, whose tiles lived outside the painter). Whether the SVG export mirrors `paintImage` rasters is ADR-0204's Q3, still open — check the output before relying on it. The `drag` trace verb (`{"do":"drag","x":..,"y":..,"toX":..,"toY":..,"steps":..,"durationMs":..}`) pans a map in a headless scene; the demo's readout labels (`centre … zoom … bounds …`, `tiles: …`, `shipped …`) are what a scene asserts on.

### 16.6 Resolution of common errors

| Symptom | Cause | Fix |
|---|---|---|
| Grey map, `tiles: N requested · 0 loaded`, `consecutive fetch failures` rising | the tile server is unreachable or its TLS does not chain | `BOXER_MAP_TILE_URL` / `_CA_FILE` / `_INSECURE_TLS` (doc/env-vars.md); `m.Health()` carries the last error |
| Grey map, `m.Health()` says `no tile fetcher` | the map was built with an empty `LoaderOptions` | hand it `basemap.PortolanLoader(...)`, or set `NoTiles` and draw `landoverlay`; a renderer in a notebook takes `notebookview.Basemap()`, nil where there is none. `m.TilesFailing()` says when to fall back |
| Arrows do nothing | the map never got focus (see §16.2) | click the map first; do not wrap it in a focusable Frame |
| Overlay drawn at the wrong place after a zoom | geometry projected outside the callback, or cached canvas points | project inside the callback every frame |
| Second map inert | two maps built with the same scope key | distinct `scopeKey` at `New` (§16.4) |
| H3 layer empty | the `h3` runtime failed to initialise | check the log for `h3 runtime init failed`; the demo's `ensureH3` pattern |

## 17. Badge / Chip — high-level Frame composition

Companion to [`widgets/badge/badge.go`](../../../public/thestack/imzero2/egui2/widgets/badge/badge.go). Badge is a pure Go composition over existing FFFI2 primitives — `Frame.Fill / Stroke / CornerRadius / InnerMarginSides` wrapping an `Atoms.RichTextColored` `LabelAtoms`. **No IDL or Rust changes** were added to ship it; the wire format is identical to a hand-written Frame+LabelAtoms pair.

Treat it as the canonical recipe for "rounded, padded, coloured text pill" — anywhere you would otherwise reach for a one-off `c.Frame(…).Fill(…).CornerRadius(…)…` block, prefer `badge.New(id, label).Tone(…).Variant(…)` and pick up tone/variant/size/icon/pill/tooltip handling for free.

### 17.1 API at a glance

| Knob                         | Effect |
|------------------------------|--------|
| `Tone(badge.ToneE)`          | Semantic colour family — Neutral / Primary / Success / Warning / Error / Info |
| `Variant(badge.VariantE)`    | Solid (filled) / Soft (translucent) / Outline (border) / Ghost (text-only). `Send` draws Solid and Outline as Soft: they share a button's colours, so they are for clickable badges ([ADR-0273](../../adr/0273-imzero2-ids-button-kinds.md) SD5). |
| `Size(badge.SizeE)`          | Sm (default) / Md / Lg — adjusts inner padding, corner radius, font scale |
| `Icon(string)`               | Prefixes label with a glyph (typically an `icons.Icon*` affordance glyph). The accessibility tree reads the label without it, so a scene waits for the word alone. |
| `Selected(bool)`             | Forces "pressed" look (Solid + tone stroke) regardless of Variant — `SendResp` only, for filter chips; `Send` ignores it |
| `Strong()` / `Monospace()`   | Bold / monospace label. Monospace is recommended for numeric counts. |
| `Pill()`                     | Forces full-rounding (corner = 100 px, egui clamps to half-height). Use for notification dots / status pills. |
| `Tooltip(string)`            | Wraps the chip in a `HoverText` scope — shows on hover via §12 overlay-interact pattern. |
| `Send()` / `SendResp()`      | Display-only / interactive (threads `SenseClick`, returns `ResponseFlagsE`, changes on hover and shows the pointer cursor). |

### 17.2 v1 keeps Badge atomic — close-X is a separate Badge

Dismissible chips (`go ×`) are **not** a built-in. Compose them as two adjacent badges inside a `Horizontal` + `IdScope`:

```go
for range c.IdScope(ids.PrepareSeq(uint64(i))) {
    badge.New(ids.PrepareStr("tag"),  tag).Tone(badge.TonePrimary).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
    if badge.New(ids.PrepareStr("close"), icons.IconClose).
        Tone(badge.TonePrimary).Variant(badge.VariantGhost).Size(badge.SizeSm).
        SendResp().HasPrimaryClicked() {
        removeAt = i
    }
}
```

Why two badges instead of a built-in: the close affordance needs its own widget id for the response, and the colours / variant of the close are application-specific (some chips want a ghost ×, others a solid coloured one). Keeping the primitive minimal lets the compositions stay readable.

### 17.3 Tone colours come from styletokens

`tonePalette` resolves each tone to four colours (base, soft, fgOnSolid, fgOnSoft) from the `styletokens` tone. Change a colour there, not in the badge.

### 17.4 Pill = `corner = 100.0`, not size-dependent

`.Pill()` ignores the size-derived corner and writes 100.0 directly. egui's `CornerRadius` clamps internally to fit the rect, so the result is always a fully-rounded chip regardless of label width or `Size(...)`. Don't try to compute "half height" yourself — Go doesn't know the rendered height.

## 18. lazypane — skip host-discarded region bodies

Companion to [`widgets/lazypane`](../../../public/thestack/imzero2/egui2/widgets/lazypane). lazypane is the **cost-side** complement to the "Lost Sends" pitfall (§12): that pitfall keeps a send-once protocol *correct* when its region is skipped by the host; lazypane lets the Go side *skip building* a region's body in the first place when the host would only discard it. Pure Go over `captureUiRect` + `GetUiRect` — no IDL, Rust, or codegen. See ADR-0012's 2026-07-12 update for how it sits relative to `IsBlockSkipped` and the O4 retained-bodies endgame.

### 18.1 The problem it addresses

Go runs **every** dock-tab body every frame into a detached buffer, but the host interprets only the active tab of each dock leaf and discards the rest (§12 "Lost Sends", §13.4). The discarded body still cost: the render lambda ran, and its opcodes crossed the FFI. For heavy bodies — rasters, plots, etables, force-layout graphs — that wasted work is the dominant per-frame cost of an app whose tabs are mostly hidden (ADR-0049 traced imztop's `TabBody` scope at 405–428 KB/frame; ADR-0012 has the perf framing).

**How to tell an ungated body is costing you.** Frame timings will not show it: the work is spread across the frame rather than attributed to the tab you suspect. Measure allocation instead, and measure it *twice* — once with the region in front, once with it behind a sibling:

```sh
PPROF=http://localhost:6060          # the host's --pprofHttpListenAddress
curl -s -o a1.pprof "$PPROF/debug/pprof/allocs"; sleep 20
curl -s -o a2.pprof "$PPROF/debug/pprof/allocs"
go tool pprof -sample_index=alloc_space -base a1.pprof -nodefraction=0 -top a2.pprof
```

`-nodefraction=0` matters: pprof drops small nodes by default, and "absent from the listing" then reads identically to "costs nothing". **A body that allocates the same hidden as it does open is an ungated body** — that equality is itself the diagnosis, because building a buffer the host discards costs exactly what building a rendered one does. A gated body leaves the hidden profile entirely, and only its probe and placeholder remain. play's Snippets tab read 17.5 MB / 20 s hidden against 18.0 MB open before it was gated, and about a seventieth of that after.

### 18.2 Mechanism — a visibility probe

`captureUiRect(seq)` is interpreted only when a live `Ui` is in scope; an inactive tab's buffer is discarded uninterpreted, and a culled block drains with `u=None`. So the probe's **presence** in last frame's r21 report (`StateManager.GetUiRect(seq)` returning `ok=true`) is a one-frame-lagged "this region reached the screen". lazypane emits the probe as the region's first opcode every frame and reads the previous frame's result:

- **rendered last frame** → run the heavy body.
- **not rendered** (discarded / culled / first frame) → emit a spinner + `"loading …"` placeholder and skip the body.

The one-frame reveal lag is deliberate: a placeholder in a fixed-geometry tab reads as a loading state, not the empty flash that got the structural previous-frame gate removed (ADR-0012 §Decision). The rect *values* are unused — only presence matters — so the degenerate `min_rect` of a probe in an otherwise-empty Ui is fine.

### 18.3 Usage

One persistent `*Pane` per region (it carries the phase state machine across frames), keyed so it survives frame boundaries. Call `Skip()` once, first thing inside the region:

```go
// construct once (e.g. lazily into a map keyed by dock id)
pane := lazypane.New("myapp-dock-tab-"+id, title)

// each frame, inside the tab body:
for range dock.Tab(dockID, title) {
    if pane.Skip() {   // emits probe; emits placeholder + returns true when hidden
        continue
    }
    renderHeavyBody()  // only runs when the host actually showed us last frame
}
```

`New(key, title)` hashes `key` into the probe seq via the widget-id hash (the same derivation the inspector anchors and kanban lanes use), so `key` must be **stable across frames and unique among all r21 probe users in the process** — namespace it (`"play-dock-tab-map"`, not `"tab"`). A colliding seq makes two regions report each other's visibility.

### 18.4 Knobs

| Field | Effect |
|---|---|
| `Title` | Names the region in the default placeholder (`"loading Title…"`). May change between frames — bound/renamed tabs update it. |
| `HoldFrames` | Keeps the placeholder up N extra frames after the region first reports rendered. Anti-flash only; it **delays** the body (and any texture re-ship the body triggers) — it does not overlap warm-up. Default 0. |
| `Placeholder func(title string)` | Replaces the built-in spinner row. Runs on every skipped frame; keep it small (its output is discarded while hidden). Must manage its own ids — the pane has no id-stack access. |
| `JustRevealed() bool` | True on the first body frame after a hidden period — the hook to eagerly re-arm send-once protocols (§12) instead of waiting a starved-report round-trip. |

### 18.5 When *not* to use it

- **Cheap bodies.** A probe + placeholder swap buys nothing over emitting a few labels; gate only bodies that measurably cost — *measurably* being the load-bearing word, per §18.1. In play the Table tab is left eager for this reason. Snippets was too, on the assumption that a markdown book is cheap prose; it was not, because each of its SQL blocks splices a retained `CodeView` into the frame, and once the app's other per-frame costs were paid down it measured as the largest allocation left — hidden as much as open. It is gated now. Deciding a body is cheap without measuring it is the failure this bullet invites, not the one it prevents.
- **Bodies that tether floating `c.Window` children** that must stay visible while the host region is hidden — skipping the body hides them (§12 "c.Window escapes collapse clip" is the related seam).
- **One-shot delivery into a hidden tab.** Pair `DockAreaFluid.ActivateTab` with a pending-op queue instead (the play snippet-insert pattern), so the op rides an activated tab rather than a skipped one.

### 18.6 Composition and correctness

- **Nesting** costs one placeholder frame per level (bounded, visually covered); while an outer region is skipped, inner code — including inner probes — never runs, so the signal composes with block culling automatically.
- **No id drift.** Each tab body is its own capture buffer and the id stack is unaffected by sibling content; egui memory (scroll, collapse) for a hidden body's ids persists and restores on re-show.
- **Send-once protocols** under a revealed body re-arm through the starved-texture report (`StateManager.TextureStarved`, §12) exactly as after an idle-LRU eviction — that r22 fix is what makes skipping a texture-bearing body safe. Use `JustRevealed()` to re-arm eagerly and shave the round-trip.
- **Verify in the real bounded host, not the tour.** The tour starts *on* the tab under test, so it never exercises the hidden→visible edge — walk the tabs interactively ([`doc/howto/verify-dock-tab-walk.md`](../../howto/verify-dock-tab-walk.md)).

## 19. waveform — the audio waveform player

The audio player of ADR-0208 is a Go widget on the painter lane, package
[`widgets/waveform`](../../../public/thestack/imzero2/egui2/widgets/waveform/),
over the audio subtree `public/science/audio/{pcm,wavfile,peaks,sink,track}`.
No opcode, no Rust. The gallery demo `egui2_hl_waveform_demo.go` and the
headless scene `TestSceneWaveformPlayer` (`widgets/waveform`, integration lane) exercise it.

### 19.1 Usage

```go
tr, err := track.Open(ctx, src, track.Options{})        // src: any pcm.SourceI (wavfile.Open, pcm.NewSynthSource, …)
p := waveform.New(ids, tr, waveform.Options{ScopeKey: "my-player"})
// each frame, on the frame goroutine:
p.RenderFillWidth(220, 1000)                               // or p.Render(w, h) / p.RenderFill(fw, fh)
if f, ok := p.Clicked(); ok { /* a click seeked to frame f */ }
```

`track` owns source, peaks pyramid, sink and `TimeBase`; the player owns
only the view. A track opens on whatever sink `Options.NewSink` builds
(`sink.NewNull` by default — silent, headless-safe) and
`track.ReplaceSink(func(src) (sink.SinkI, error))` swaps a device in later;
`sink/pulsesink.Open` is the PulseAudio/PipeWire sink (pure Go, no cgo). Do
not import `pulsesink` into a widget: the swap is the host's decision, and a
headless scene or the tour must keep the null sink. A recording on disk opens
with `track.OpenFile(ctx, path, opts)` — sniffed format, one decoder per
reader, peaks cached under `BOXER_AUDIO_PEAKS_CACHE_DIR`, built in the
background; poll `tr.BuildProgress()` for a progress bar (it carries
`EtaMs`), and where the host has a task API report the build as a keelson
task with `waveform.SpawnBuildTask(ctx, tasks, tr, title)` — the task monitor
then lists it and its cancel calls `tr.CancelBuild()`. Raw windows come
from `tr.Window(from, to)`, which returns `ok=false` on a miss and fetches
off-thread — draw the pyramid that frame and ask again; never call
`ReadWindow` from a frame.

Annotations (SD8) are host-owned: `p.SetLayers(&layers)` with sorted
`Regions` / `Markers` / `Curves`; read the `Events` that `Render` returns and apply a
`RegionEdit` to your own slice (the player never mutates it). Interval and
point lanes are the `timeline` widget on its offset axis (ADR-0043 SD17):
`lanes := waveform.NewLanes(ids, key, tr.TimeBase(), intervals)` with bounds
in `waveform.FrameToLaneUnit` (microseconds), then `lanes.Render(p)` right
after the player so it locks to the view — leave `LaneHint` empty or the
label column shifts the axis off the waveform's origin. `p.RenderMinimap(w, h)`
is its own canvas; `p.SetReadout(waveform.ReadoutAbsolute)` prints the epoch's
wall clock when the track has one. Make region editing a mode: a body drag
and a pan are the same gesture. `Player.TogglePlay / SeekTo / ZoomBy / FitAll / SetView` are
the programmatic controls; `Hover / Clicked / View / Position / FormatOffset`
the readbacks (one frame behind, like every canvas register).

### 19.2 What to know before changing it

- **Two draw paths, no third** (ADR-0208 SD2/SD3): at ≥ 1 frame per column
  each channel is one `PaintRectsFilled` of min/max columns — from
  `peaks.Pyramid.Columns` when a column spans a base bin, reduced from a raw
  window (`track.ReadWindow`) otherwise; below 1 frame per column the raw
  window is a `PaintPolyline` with markers. The per-column colour array
  carries the played/unplayed split, so progress costs no second batch.
- **Input is the portolan recipe** (§16.2): a sense region emitted last owns
  the drag, the canvas senses click + hover and captures wheel and zoom
  (R23), the drag is press-origin plus offset, keys arrive through a
  `CaptureKeys` Frame the canvas focuses on press. `Seek` is `SeekTo` —
  `go vet` rejects a `Seek(int64)` method as a malformed `io.Seeker`.
- **The view is `View{FromFrame, FramesPerPx}` in float64**, clamped to the
  track (`view.go`): never before 0, never past the end unless the whole
  track fits, zoom within [1/64 px⁻¹, fit-all]. Zoom about an anchor keeps
  the anchored frame under the pointer; property-tested.
- **The ruler is a duration ladder** (`ticks.go`), not `timeticks`'s
  calendar ladder; labels truncate rather than round so two ticks never read
  the same. With a `TimeBase` epoch the same ticks label as wall-clock.
- **Headless scene coordinates.** The canvas has no accessibility node. The
  scene dumps the tree, finds the button row above and the readout below,
  and aims at their midpoint; a fixed `10 ms/px` zoom makes a 300 px drag
  exactly `0:03.000`. The `capture` step needs a **raster-capable** client
  (`headless-soft` or the wgpu build) — a mesh-only appliance build passes
  every assertion and then fails the capture.

## 20. graphview — the live graph widget

The force-directed / hierarchical graph is a Go widget on the painter lane
(ADR-0224; package [`widgets/graphview`](../../../public/thestack/imzero2/egui2/widgets/graphview/)).
It replaced the `egui_graphs`-backed `c.Graph` binding, which has been
removed: `c.GraphNode` / `c.GraphEdge` / `c.Graph` and the three
`FetchGraph*` fetchers do not exist any more.

```go
gv := graphview.New(ids, "deps", graphview.Options{
    Layout: graphview.LayoutForceDirectedCG, NodeClicking: true, NodeSelection: true, LabelsAlways: true,
})
// every frame — declare the whole graph, keyed by uint64 ids:
for _, ev := range gv.Render(nodes, edges, w, h) { // or gv.RenderFill(nodes, edges, fallbackW, fallbackH); the input is one frame old
    if ev.Kind == graphview.EventKindNodeDoubleClick { recenter(ev.Node) }
}
if m := gv.Metrics(); m.Steps > 0 && m.LastDisplacement <= eps { gv.Opts.Force.Paused = true }
```

What to know before using it:

- **Go owns topology, the widget owns geometry.** Positions survive as long
  as an id is re-declared; a vanished id drops (and leaves the selection), a
  new one is placed beside a neighbour. `gv.Opts` is read every frame, so
  toggling `Force.Paused` or a layout parameter is an assignment, not a
  rebuild; the hierarchical layout re-runs when its parameters or the
  topology change. `Camera()`/`SetCamera()`/`CanvasToWorld()` read and set
  the view; `Metrics()` carries counts, the pinned count and `Settled`.
- **The fit is a one-shot latch** (ADR-0224 §SD4): the camera frames a fresh
  layout while it settles, then manual pan / zoom stick. `FitNow()` re-arms
  it; `Opts.FitToScreen` forces continuous fit. `FastForward(n)` runs n
  simulation steps before the next paint — the load-frame warm-up for a big
  graph.
- **Parameters mean what they meant in egui_graphs**, with two departures:
  the ideal edge length `k` derives from the canvas area, not the screen, and
  node labels are a fixed screen point size instead of the node radius. A
  consumer that tuned `KScale` against tiny labels will want to revisit it.
- **Input is the canvas recipe** (§16.2): one sense region over the canvas
  owns click and drag, the canvas owns hover and the R23 wheel; picking is
  Go-side by radius (nodes, O(n)) and segment distance (edges). Two views
  under one id stack need distinct keys.
- **Events and selection** (ADR-0224 §SD12). Node and edge click,
  double-click, select, deselect, drag and hover events are gated by the
  `Node*` / `Edge*` options; `NodeSecondaryClick` / `EdgeSecondaryClick`
  (right button or long touch) come with clicking, and
  `BackgroundClicking` adds `Background{Click,DoubleClick,SecondaryClick}`
  with the world position in `Event.X/Y` — the hook for a context menu or
  an "add node here". Edge events carry `Event.Edge`, the `EdgeSpec.Id`.
  `SelectNode` / `SelectEdge` / `DeselectNode` / `DeselectEdge` /
  `ClearSelection` set the selection from code without events;
  `IsNodeSelected` / `IsEdgeSelected` read it. `RectSelection` makes a
  Shift-drag on the background a rectangle over node centres (replacing
  the selection, or adding under `NodeSelectionMulti`); a plain drag still
  pans. `FitNodes(ids)` frames a subset at once; `Positions()` is the bulk
  read for saving a layout, `SetNodePosition` the restore;
  `Opts.ZoomMin/ZoomMax` bound the camera; `Metrics.CameraMoved` says the
  last Render changed it.
- **Edge ids and weights** (ADR-0224 §SD13). `EdgeSpec.Id` tells parallel
  edges apart in hover, click and selection — `EdgeRef{From, To, Id}` is
  the key — and `Length` / `Strength` scale one edge's ideal length and
  pull in the force layout (1 when unset; the static layouts ignore them).
- **Picking** (ADR-0228 §SD6). `layeredgraph/view` hit-tests in Go over its
  one canvas, against the shapes it drew, rather than stamping a sense region
  per node: cheaper at any node count, and the priority rule lives in one
  place instead of an emission order. A consequence for hosts with pan on: a
  drag pans wherever it starts, including on a node. Any widget that picks
  from registers this way can later be hosted in a canvas it does not own.
- **Hosted rendering** (ADR-0228 §SD1–§SD4; the recipe end to end is
  [doc/howto/graph-on-a-map.md](../../howto/graph-on-a-map.md)). To draw a graph inside a canvas
  another widget owns — a graph on a portolan map — call the pair instead of
  `Render`: `claim := gv.HostedInput(graphview.HostCanvas{Canvas, Area, W, H,
  Camera})` *before* the host handles input, then `gv.HostedPaint(nodes,
  edges)` inside the host's paint slot. `m.Handles()` gives portolan's two
  handles and `m.SetPointerVeto(claim.Pointer)` makes it stand down for the
  frame: a gesture starting on a node is the guest's, everything else the
  host's. The guest emits no canvas, no sense region and no background, never
  moves the camera (`SetCamera` / `FitNow` / `FitNodes` are overruled every
  frame), and draws no aura legend — `AuraLegendInside` is overruled, so
  `AuraLegendExternal` is the way to rows at all. Pin nodes to
  `Projector.ToCanvas` layer points with `Camera{Zoom: 1}` and reproject each
  frame; that is exact at every zoom. **Use it only when every node is
  located.** A declaration may mix located and unlocated nodes — pin the ones
  with coordinates, declare the rest with none and the force step places them
  among the pinned (ADR-0224 §SD10 gives this for free) — but as soon as a
  layout runs, take `p.CameraAt(refZoom, origin)` and pin at
  `v.ProjectAt(ll, refZoom) - origin`, with `origin` the projection of
  somewhere near the data — raw projected coordinates are tens of thousands
  of units from the antimeridian, which costs float32 precision at high zoom
  and starts any node that has no placed neighbour in a box at the world
  origin. World units are then a fixed geometry whatever the map shows, so
  the layout settles once; under the identity camera it solves in screen space
  against a geometry that rescales with the view, and the free nodes are flung
  about as you zoom. Cost of the fixed world: divide `Radius` by the camera's
  zoom to keep markers a constant screen size. Call `SetHostCamera` with the
  *current* camera inside the paint slot — the host's view moved since
  `HostedInput` — or the graph slides against it under a pan.
- **Camera** (ADR-0228 §SD5; package `widgets/camera`). The view transform
  `screen = world*Zoom + Pan` is shared, not graphview's: `ToScreen` /
  `ToWorld`, `Fit(box, w, h, pad)`, `ZoomAround(factor, ax, ay)`,
  `Translate`, `Clamp` / `ClampZoom` against `MinZoom` / `MaxZoom` (zero
  takes 0.01 and 100), `SameView` ignoring the limits. `layeredgraph/view`
  composes its fit, user zoom and pan through it. A slippy map is a *source*
  of one, not a consumer: `portolan.View.Camera(refZoom)` and
  `Projector.Camera(refZoom)` hand back the map's transform so a graph can be
  drawn over tiles in the map's own pixels — world units are
  `ProjectAt(ll, refZoom)`. Above about zoom 14 prefer declaring
  `LatLngToLayerPoint` values with an identity camera: the map camera's pan
  is the pixel origin, ~35 million at zoom 18, which quantises to ~2 px in
  float32.
- **Aura legend** (ADR-0224 §SD15). `Opts.Auras.Legend` is a mode, not a
  flag: `AuraLegendOff`, `AuraLegendInside` (drawn in the view's canvas at
  `LegendCorner` with `LegendInset`, clicks taken, `EventKindAuraToggle`
  reported) or `AuraLegendExternal` (nothing drawn — take the rows from
  `AuraLegendItems()`, paint them anywhere with the `legend` package, toggle
  with `HideAura` / `ShowAura`). Rows are built in every mode, so the mode
  picks the painter, not whether they exist; `Enabled: false` is what
  reports none. Use External wherever the view does not own the canvas the
  rows would be clicked in.
- **Fading and inertness** (ADR-0224 §SD14). `NodeSpec.Opacity` and
  `EdgeSpec.Opacity` scale that item's own paint — a node's fill, stroke,
  donut and label, an edge's line, head and label — to a fraction of its
  declared alpha; zero is *unset*, not invisible, and anything at or above
  1 paints as declared. The widget's pin, selection and hover paint never
  fades, so a dimmed item still shows what it is doing. `NoPick` takes an
  item out of hover, click, drag and the rectangle selection while
  `SelectNode` / `SelectEdge` still reach it. Set both for the dimmed and
  inert pair, `NoPick` alone for scaffolding. Nodes at one opacity stay one
  batched marker. `Bounds()` and `BoundsOf(ids)` give the graph's world box
  — what `FitNodes` frames, auras and labels excluded.
- **Resting.** `Opts.Force.PauseOnSettle` stops stepping once the average
  displacement is under `Epsilon` and wakes on a drag, a topology or
  parameter change, a changed `Pull` or edge `Length` / `Strength`, a pin or
  position set, `FastForward` or `ResetLayout`;
  `Metrics.Paused` reports either kind of pause. Prefer it to polling
  `Settled` and flipping `Paused` by hand.
- **Radial layout** (ADR-0225 §SD6). `Layout: graphview.LayoutRadial` with
  `Opts.Radial{Centers, RingDist}` puts every node on the ring of its hop
  distance from the centres — one at the origin, several on ring one —
  with angles by subtree leaf count, so children stay under their parent.
  Static like the hierarchical layout; an unreached component gets its
  own system beside; no centre takes the highest-degree node.
- **Navigation layer** (ADR-0225; package `nav` beneath graphview). For a
  graph larger than the picture: feed `nav.New(opts)` the universe with
  `AddNodes` / `AddEdges` (a `Node.Stub` is one known only as a
  neighbour), drive it with `Show` / `Hide` / `Close`, `Expand` /
  `Collapse`, `Focus` / `Unfocus`, and declare `nv.Declare()` into the
  view every frame. The visible set is derived from that state — collapse
  is the inverse of expand, hide is a wall — in three modes: show-all,
  manual, focus (a bounded focus list with a radius and a relevance that
  decays per hop). `Opts.Style` runs per visible node on every `Declare`
  with a `NodeInfo` — relevance, depth, the "+n" hidden-neighbour count,
  stub, focused — so it needs no call back into the navigator; `Pending`
  lists the stubs the walk wants loaded — answer with `AddNodes` /
  `AddEdges`, never a callback. `Apply(ev)` wires the double-click. Set
  `Opts.Radial.Centers` to `FocusNodes()` for the focus picture.
  `Neighbours`, `Degree`, `Components` and `ShortestPath` answer graph
  questions over the adjacency the derivation already builds — over the
  *universe*, so a hidden node is still a neighbour — each with its own
  scratch, so they are safe inside the `Style` hook and safe to combine
  with `Opacity`: read `HoveredNode`, ask `Neighbours` and fade the rest
  for a highlight on hover. For a selection the widget does it itself, over
  the drawn edges; `Opts.NoSelectionFocus` turns that off. The `scenetest` package beneath graphview is the shared
  headless harness.
- **Headless testing.** `Render` runs without a client under a fffi2
  channel that discards paint commands, and the state manager's `Script*`
  setters (`ScriptResponse`, `ScriptCanvasCursor`, `ScriptCanvasWheel`,
  `ScriptPointer`, `ScriptModifiers`, `ScriptReset` as the frame boundary)
  play one frame of input into the registers exactly as Sync would drain it.
  `scene_test.go` in the package is the pattern: derive the canvas and area
  handles from the same id stack the widget uses, script, render, read the
  events. The same recipe serves any canvas widget.
- **Cost.** One batched marker opcode per (colour, radius), one line or
  Bézier per edge, one polygon per arrow head, one text per visible label.
  The force step is exact O(n²) below a few hundred nodes and Barnes–Hut
  O(n log n) above, both split across cores; a few thousand nodes animate
  at frame rate, tens of thousands at a reduced one (ADR-0224 §SD6).
  `Opts.Force.Theta` trades accuracy for speed; `Exact` forces the pair sum.
- **Determinism.** Random placement hashes the node id, so a demo captures
  stably; the force step is deterministic too because every row is summed by
  one goroutine in a fixed order.
- **Soft pins** (ADR-0224 §SD16). `NodeSpec.Pull{X, Y, StrengthX, StrengthY}`
  draws a node toward a place without holding it: the force step adds
  `(target − position) · strength` per axis, the same term `CenterGravity`
  applies to every node at the canvas centre, so strengths read on that
  knob's scale (0.3-ish). Zero strength on an axis pulls nothing there —
  pull on X alone to hold a column and let the layout settle Y, which is how
  a level is expressed without placing the node. It is a spring: the node
  rests *near* the target, and `Pinned` is what exactly-at means (a pinned or
  dragged node ignores its Pull). With no pull declared the pass is skipped,
  so an unpulled layout is bit-identical. A ring target is not this shape —
  recompute it from `NodePosition` per frame, or use `LayoutRadial`.
- **Pins.** `NodeSpec.Pinned` with `PinX/PinY` fixes a node in world units
  every frame (ADR-0224 §SD10); the force step leaves it alone and a drag
  moves it for the gesture only — `NodeDragEnd` carries the drop position
  in `Event.X/Y`, so the caller decides whether its pin follows.
  `Opts.PinOnDrag` holds dropped nodes widget-side until `UnpinNode`;
  `PinNode` sets such a hold from code; `IsPinned` reads either kind.
- **Donuts.** `NodeSpec.Donut{Values, Colors, Total}` draws a ring of
  proportional slices around the node (ADR-0224 §SD9): colours default to
  the qualitative cycle, a `Total` above the sum leaves a muted track (a
  progress ring), and the ring counts as the node for picking and labels.
  Rings are skipped while the node disc is under two pixels on screen.
- **Auras.** `NodeSpec.Auras` names the groups a node belongs to;
  `Opts.Auras{Enabled: true}` draws one translucent blob per group beneath
  the graph (ADR-0224 §SD11): every member emanates a radial ramp on the
  screen, the ramps accumulate on a `CellSize` grid, and the iso-line at
  `DrawLimit` is traced and filled. `Overlap` off gives each cell to its
  strongest aura. `Styles[id]` sets fill, line, zIndex and legend label;
  `Legend: AuraLegendInside` paints the shared `widgets/legend` in the canvas corner,
  where a click hides the aura (`EventKindAuraToggle`, `Event.Aura`) —
  `HideAura`/`ShowAura`/`AuraHidden`/`AuraIds` are the same state from
  code. Auras are paint only: no layout or picking, and the fit widens by
  their extent. The field is recomputed on a camera, membership or position
  change and once the simulation has drifted a fraction of a cell, reused
  otherwise; the cost per node grows with (aura radius / cell)².

The gallery registers six graphview demos from `egui2_hl_graphview_demo.go`
— ring, force-directed, hierarchical, soft pins, exploration, styling and
weights — so the screenshot tour captures each one whole.

Where graphview departs from the removed `c.Graph` binding, for code ported
from it: the binding's
`zoomSpeed` was a fixed step per wheel event, graphview follows the host's
zoom factor and `Opts.ZoomSpeed` is an exponent on it; `fitPadding` is a
fraction of the canvas per side here, not a scale on the graph's diagonal,
so the same number frames a little tighter; a zero width or height no longer
means "fill" — use `RenderFill` for that. Edge selection and hover are keyed
by `EdgeRef{From, To, Id}`: parallel edges of one pair select together
unless the declaration gives them distinct ids.

## 21. Writing a Go widget — the ADR-0267 contract

This section is the authoring reference for every Go widget under
`widgets/`; [ADR-0267](../../adr/0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md)
records why it is shaped this way. `widgets/conformance` checks the
mechanical rules over every package, and its allowlist is empty: a new
package conforms from its first commit, and one that cannot needs an ADR,
not an allowlist line.

### 21.1 Pick the shape with one question

**Does anything have to survive the frame that cannot be re-derived from the
model?**

| Shape | When | Host writes | Reference |
|---|---|---|---|
| **F — fluid** | the widget *is* one binding widget with one id and no state | `pkg.New(id c.WidgetIdCreatorI, …).Knob(…).SendResp()` | `badge`, `selector`, `regexedit` |
| **IM — immediate** | only a small host-ownable value survives: selection, expansion, cursor, a bound buffer | `res := pkg.Render(pkg.Input{Ids, ScopeKey, Model, State, …})` | `tree`, `chatview`, `kanban`, `markdown` |
| **SR — semi-retained** | a cache, camera, simulation, worker or subscription survives | `w := pkg.New(ids, scopeKey, …, pkg.Options{…})`; per frame `ev := w.Render(…)`; `w.Close()` if it owns workers | `graphview`, `portolan`, `treemap`, `timeline` |

An IM widget embeds only IM and F widgets; the moment it needs an SR child
it is SR (`mappingplanview` owns a pager, so it is SR). A painter helper that
draws into a canvas the host owns takes no ids, is named `Paint`, and carries
its knobs as a `Style` embedded in its `Input` (`boxenplot`, `ecdf`,
`legend`, the portolan overlays).

### 21.2 Names and entry points (W1–W3)

- **Verbs:** `Render` (IM, SR), `Paint` (helper), `Send`/`SendResp` (F). A
  second placeable part is `RenderPart` (`RenderChip`, `RenderMinimap`); a
  size-probing twin is `RenderFill`. `Show` only as the half of a
  `Show`/`Hide` pair.
- **Types:** IM `Input`, `Result`, `State`, `Model`; SR `Options`, `Events`
  and the object named for what it is (`Map`, `View`, `Dialog`, `Monitor`) —
  never `Inst`, `Widget`, `Renderer`. Receivers are `inst`.
- **What `Render` produces, `Render` returns:** a `Result` or `Events`
  struct, never a bool, a tuple or a separate accessor. The one allowed pair
  is `(Events, error)` from an entry that validates its declaration first
  (`graphview.RenderColumns`). Slices in it are the widget's scratch, valid
  until the next `Render`. Sentinels: `-1` for no ordinal, `false` for did
  not happen.

### 21.3 Identity (W4–W7)

- **One scope.** IM: `Ids *c.WidgetIdStack` and `ScopeKey string` on `Input`.
  SR: `ids, scopeKey` as the first two arguments of `New`. Either way, one
  `c.IdScope(ids.PrepareStr(scopeKey))` at the root of every `Render`, empty
  `ScopeKey` meaning a package default. Two instances under one host differ
  by scope key alone; the host adds no `IdScope` of its own.
- **Child ids from the vocabulary:** `PrepareStr("literal")` for a
  singleton, `IdScope(PrepareSeq(uint64(i)))` for a row, `PrepareStr(key)`
  of a stable key when ordinals shift. Never `PrepareStr(a + b)`, a
  `Sprintf` key, a hex seed, or a namespace constant added to an ordinal
  (`rowBase + n`): nest a scope per namespace instead. An id that must
  survive an edit above it is keyed on content, not position (`markdown`
  keys code blocks on a hash of language and text).
- **Absolute ids** only for a floating window, popup or tether the widget
  owns, derived from the scope:
  `c.MakeAbsoluteIdHighEntropy(ids.PrepareStr("window").Derive())`. A
  tethered inspector keys its tether the same way:
  `inspector.NewAnchorTether(ids.PrepareStr("tether").Derive())`, derived
  once and handed to both the toggle and the window.
- **Probe seqs** (`CapturePaneSize`, `CaptureUiRect`, measure ids) are
  `ids.ProbeSeq("role")` called inside the scope. A step that runs before
  `Render` (a `RenderFill` probe, a `Bind`) opens the scope for the
  derivation alone — `for range c.IdScope(ids.PrepareStr(scopeKey)) { … }`
  emits nothing. `c.ProbeSeq(scopeKey, role)` is stack-independent and is
  not for widgets.

### 21.4 Model, state, options, size (W8–W12)

- **The model is the host's data**, passed every frame, columnar where rows
  are iterated. It carries no UI state. `Set*` exists only for expensive
  data the host does not re-declare per frame (`treemap.SetRoot`,
  `timeline.SetIntervals`, `heatmapscroll.PushColumn`).
- **UI state** is a host-owned `State` (IM, zero value usable, passed as
  `*State`, kept at one address) or inside the SR object with getters and
  idempotent setters. Never a package-level map. A table swap resets what
  indexed into it (`schemaview`).
- **Retained state keyed by an id** is the exception the plotting lane and
  the bindings make (`implot`'s per-scope state, `U64Edit`'s drafts): a
  package-level map keyed by a widget or scope id. Each entry records the
  frame it was last touched (`metrics.Current.FrameCounter`), and a cheap
  sweep, at most every few thousand frames, drops entries no frame has
  touched for long; an entry dropped and drawn again starts afresh.
  Without that path a host whose widgets come and go grows the map for the
  life of the process. `widgets/conformance` fails a package-level
  `map[uint64]…` nothing in its package deletes from.
- **Bound values** (`TextEdit`, `DragValue`) live in `State` or the object;
  programmatic writes go through `OverrideDatabinding*`.
- **Options are a struct.** IM: fields on `Input`. SR: `Options` at `New`,
  kept as a public `Opts` the widget re-reads every frame, so a toggle is an
  assignment. No `With*` functions, no copy-returning setters, no `Set*`
  twin of an option. Zero is the default, so booleans take the inverted
  spelling (`HideTicks`, `StartCollapsed`) and enums an `Auto` zero value; a
  knob whose zero used to mean something takes a negative for "none". An
  option that seeds persistent state is read once, and its doc says so.
- **One sizing shape:** canvas `Render(w, h)` plus `RenderFill(fallbackW,
  fallbackH)`; flow `Input.MaxHeight` (a ceiling) and `Input.FillHost`;
  inline, no knob. Never size against a probe emitted after your own
  content.

### 21.5 Interaction, threads, composition (W13–W16)

- **Interaction returns as data** in `Result`/`Events` — clicks, moves,
  navigation, selection, brush, hover. No `OnX(fn)` registration. Callbacks
  remain only for host-drawn content in a slot (`Cell`, `Block`, an overlay
  `func(Projector)`) and pure functions (formatters, filters, predicates).
  Navigation the host itself triggers is reported in the next `Events` too.
- **Render goroutine only** (ADR-0261). A widget whose own methods start
  goroutines drains them at the top of `Render` and exports `Close`, which
  its doc says is required. Work a free function starts under a caller's
  context or task handle is bounded by that, not by a widget.
- **Host-skippable regions:** IM is idempotent per frame; an SR send-once
  protocol re-arms on `TextureStarved` (§12 "Lost Sends").
- **Composition:** embed by passing your `Ids` and a literal sub-scope key;
  an SR widget constructs its SR children in `New` and closes them in
  `Close`. A host with no id stack at construction (a window host, the demo
  registry's `Init`) builds the widget on its first frame.

### 21.6 Errors, docs, tests (W17–W19)

- A structurally broken model or a missing required `State` draws a short
  message in place and sets `Result.Err`; never a panic, never silence.
- The package doc's first paragraph names the shape ("an immediate-mode
  widget (ADR-0267)") and the ADR that decided the widget, and states the
  one-frame lag of its readbacks once.
- Two tests at least: one frame renders under the discard channel from a
  zero `State` or a fresh `New` (`egui2test.Install()`), and a widget that
  reacts to input has one scripted-input test in the
  `egui2test` pattern. A multi-frame test calls
  `StateManager.ScriptReset()` between frames. A test that renders while
  it waits polls with `egui2test.Eventually`, which asks on the test's own
  goroutine — testify's `Eventually` asks on another, where an imzero2 call
  panics. One that asks which calls a table's cells or a tab's body made
  uses `egui2test.InstallTracing`: a recording holds those only as bytes
  of their owner's payload.
