// Package problemview draws an app's problem board (ADR-0413 §SD5) at three
// scopes, all from one problems.Snapshot:
//
//   - RenderChip is the status row's entry: the most severe record (its
//     icon, its word and its message on one line) and how many more there
//     are. A click on the severity, or on the "and N more" (or "Details")
//     button beside it, opens every record in a floating window.
//     An empty board draws nothing, and the app draws its outcome note in
//     its place.
//   - RenderBadge is a pane's count, narrowed to one anchor: a chip in the
//     worst severity's tone with the messages on hover; a click opens that
//     pane's records.
//   - Render is the list itself: worst first, each record with its word and
//     message, the anchor, source, count and time muted beneath, its remedy
//     as a button, its items folded in a bounded list, a dismiss control on
//     an event, and the verbatim cause folded beneath through errorview.
//
// A severity always carries an icon, a word and a tone together, so a
// capture's text reads "Error" as well as red.
//
// The widget is immediate-mode (ADR-0267): the snapshot is the model and a
// host-owned State keeps whether the floating window is open and the causes
// it has walked. A chip and a badge each take a State of their own. Clicks
// return as data: Result.Dismiss names an event the reader dismissed,
// Result.Invoked the remedy the reader asked for; the app calls
// Board.Dismiss and applies the action (usually through
// app.FrameContextI.OperationGesture).
package problemview
