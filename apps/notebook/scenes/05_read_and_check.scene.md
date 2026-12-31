---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  matrix: {sizes: [1100x720, 720x600], themes: [dark, light]}
  env:
    BOXER_NOTEBOOK_SAMPLE: "report"
  layoutExceptions:
    - invariant: clipped
      role: button
      contains: "How the figures"
      reason: a heading of the outline is cut in a small window; its hover has the whole of it
    - invariant: outside
      role: button
      contains: "\ue182"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
    - invariant: outside
      role: button
      contains: ":"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — check a number while reading

The fifth task of ADR-0433: a reader of the `report` sample wants to know
where a number comes from. The page reads as a report; the queries are
shown with one menu item, and the outline leads to a part of it. The
recording plays and is paused. F1 opens the window's help.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600,"comment":"the stored results were read"}
{"do":"wait","valueContains":"519.5 ms","role":"label","comment":"the figure in the sentence, as stored"}
{"do":"capture","text":"notebook-report","settleMs":600,"sidecars":["svg","tree"]}
{"do":"click","contains":"Play","role":"button","settleMs":200}
{"do":"click","contains":"Pause","role":"button","settleMs":300,"comment":"inside the recording's three seconds"}
{"do":"wait","valueContains":" / 0:03","role":"label"}

{"do":"note","text":"--- where the number comes from ---"}
{"do":"click","name":"View","role":"button","settleMs":400}
{"do":"click","name":"Outline","settleMs":300}
{"do":"click","name":"Show every query","settleMs":300}
{"do":"key","text":"Escape","settleMs":500}
{"do":"click","contains":"How the figures","role":"button","settleMs":600,"comment":"the outline leads there"}
{"do":"wait","value":"How the figures were computed","role":"label"}
{"do":"click","name":"stats","role":"button","settleMs":600,"comment":"and to the query the figure names"}
{"do":"wait","valueContains":"AS worst_ms","role":"label","comment":"the query the figure names"}
{"do":"capture","text":"notebook-queries-shown","settleMs":400,"sidecars":["svg","tree"]}

{"do":"note","text":"--- F1 opens the window's own help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","value":"The notebook window","role":"label","settleMs":400}
{"do":"capture","text":"notebook-help","settleMs":600}
```
