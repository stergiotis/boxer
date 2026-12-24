---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  matrix: {sizes: [1100x720, 720x600], themes: [dark, light]}
  requires: [clickhouse]
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
  layoutExceptions:
    - invariant: outside
      role: multiline_text_input
      valueContains: "SELECT count()"
      reason: the query's editor scrolls sideways to the caret; its text runs past the window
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

# Notebook — correct a query and see what it moves

The second task of ADR-0433. A query two others read is changed in place:
their results stay on screen, dimmed, and each query says why. Run computes
the queries that need it, and the figure in the sentence follows. Undo then
takes the change back.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","name":"View","role":"button","settleMs":400}
{"do":"click","name":"Show every query","settleMs":300}
{"do":"key","text":"Escape","settleMs":300}
{"do":"scroll_into_view","valueContains":"SELECT count() AS hours","role":"label","settleMs":300}
{"do":"click","valueContains":"SELECT count() AS hours","role":"label","pointer":true,"settleMs":400,"comment":"a click selects the query"}
{"do":"click","valueContains":"SELECT count() AS hours","role":"label","pointer":true,"settleMs":600,"comment":"a second one opens it where it stands"}
{"do":"key","text":"End","modifiers":18,"settleMs":200}
{"do":"type","role":"multiline_text_input","text":" WHERE lag_ms < 300","settleMs":300}
{"do":"capture","text":"notebook-query-open","settleMs":300,"sidecars":["svg","tree"]}
{"do":"key","text":"Escape","settleMs":600}
{"do":"wait","value":"needs running","role":"label"}
{"do":"wait","value":"1 of 2 queries without a current result","role":"label"}
{"do":"capture","text":"notebook-query-edited","settleMs":300,"sidecars":["svg","tree"]}
{"do":"click","contains":"Run 1","role":"button","settleMs":300,"comment":"the button counts what it computes"}
{"do":"wait","value":"not stored","role":"label"}
{"do":"capture","text":"notebook-query-run","settleMs":300,"sidecars":["svg","tree"]}
{"do":"note","text":"--- undo is the person's own ---"}
{"do":"click","name":"Edit","role":"button","settleMs":400}
{"do":"click","contains":"Undo","role":"button","settleMs":400}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"needs running","role":"label","comment":"the query is as it was, and its result on screen is of the other one"}
```
