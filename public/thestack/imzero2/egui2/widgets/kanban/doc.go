// Package kanban is an immediate-mode imzero2 widget (ADR-0267) that renders
// a board of columns and the cards in them, and lets the user move a card
// between columns (and reorder it within a column) with per-card controls.
// Those are a drag, and Ctrl with an arrow key. The host owns the data — a
// flat [Model] of [Column]s and [Card]s — and the widget mutates only which
// column a card sits in (and its order), reporting each change as a [Move] in
// [Result.Moves] for the host to persist.
//
// # Shape
//
// The public surface is a single entry point, [Render], taking an [Input]
// that carries the host id stack, the [Model], the host-owned [State] (the
// selected card and an in-progress drag) and the standard FillHost flag (see
// the field doc), and returning a [Result]. Render applies a move to the
// Model on the frame it is made, so the card visibly relocates
// immediately, and reports the Move.
//
// # Layout
//
// Columns lay out left-to-right as lanes, each a panel with a header — title
// and a count badge, whose hover gives the lane's share of the board — over a
// stack of cards. The lanes share the pane where they fit side by side, within
// a least and a greatest width, and otherwise take a default width in a board
// that scrolls sideways; [Input.ColumnWidth] fixes the width instead. Each
// lane scrolls its own cards, so the headers stay and a long lane does not move
// its neighbours. A grouped board scrolls as one, under one row of headers.
//
// Cards that are scrolled away are not drawn: their heights are remembered
// from the frames that drew them, and the space is kept. [Input.Whole] draws
// everything at full height, for a host that captures the board.
//
// The selected card has the accent stroke, whatever the card's own accent,
// and keeps its size. Per-card move buttons exist as a footer under the card
// frame but are switched off in the source until they are styled.
//
// # Sub-items and grouping
//
// A [Card] may carry a ParentID naming another top-level card (one level only):
// its sub-item. Sub-items are scheduled — placed in a column — independently of
// their parent; moving a parent never moves its children. A parent shows a
// rollup pill (◱ k/n) counting how many children sit in a done column
// ([Column.IsDone], or the last column when none is flagged).
//
// How sub-items *present* is an [Input.Group] view mode over this one flat
// model, not a fixed layout — the resolution of what was an open A/B/C question.
// GroupNone lays every card out flat (children as ordinary cards with a
// "sub-item of …" trailer). GroupByParent stacks a swimlane per parent — the
// parent as the lane header (its rollup + own-status chip), its children in the
// columns — plus a Standalone lane for childless top-level cards. GroupByField
// generalizes the swimlane to any caller-supplied key ([Input.GroupField] — an
// owner, priority, label): one lane per distinct value, plus an Unassigned lane.
// The grouping attribute stays caller-side (a closure over the caller's own
// data, keyed by card id), so Card itself stays lean. This mirrors how issue
// trackers model hierarchy and swimlanes: first-class items + a grouping axis +
// a rollup, rather than competing card layouts.
//
// # Dots and legend
//
// A [Card] may also carry up to 3 Dots: [DotTally] entries, each naming a
// [DotKind.ID] in the board's [Model.DotLegend] plus a repeat Count. Rendered
// along the card's bottom edge as a packed tally — Count dots per entry, back
// to back with no gap even where the colour changes. A card with more dots than
// can be counted at a glance draws one dot and the number per entry instead. A
// card's hover says its tally in words. [RenderLegend] draws the vocabulary
// once — a label and an optional hover tooltip per DotKind — as a separate call
// the host places wherever it fits (above the board, a toolbar, a footer); it
// is not drawn automatically by Render. Dots past the third, non-positive counts, and any
// id absent from DotLegend, are silently skipped.
//
// # Dragging
//
// Cards also move by drag-and-drop: grabbing a card body starts a drag (the card
// is accent-stroked and a ghost tracks the pointer), an insertion line marks
// where it will land, and releasing drops it into that column at that position.
// It is pure Go — a drag-sensed card Frame reports the drag flags, GetPointer
// gives the cursor, CaptureUiRect / GetUiRect snapshot the lane and card rects
// (one-frame lag, exact here because the layout is frozen for a drag's
// duration), and the ghost + line paint through PaintAbsoluteOverlay's
// foreground layer. No Rust/IDL codegen was needed. A quick click still selects;
// only a press-and-move starts a drag.
//
// # Keyboard
//
// A click on a card gives the board the keyboard focus (ADR-0177). ↑ and ↓ then
// walk the lane, Page Up, Page Down, Home and End move further in it, and ← and
// → go to the nearest lane with a card. Ctrl (or Command) with an arrow moves
// the card itself, on a flat board that is not read-only. The selection is
// scrolled into view with the least movement; [State.Reveal] asks for the same
// from outside, and [Result.Selected] reports a selection made either way.
//
// # Scope
//
// The grouped modes are read/select views: a card is moved in flat mode, and
// a grouped-mode move (horizontal to re-status, vertical to reparent) is
// deferred. Ordering is by slice position within a column; a fractional-rank
// field is the recommended evolution once order is persisted or shared (O(1)
// inserts, no renumbering).
package kanban
