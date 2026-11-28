---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1000
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# problemview — the chip, the badge and the list of a problem board

The gallery's problemview demo (ADR-0413 §SD5) over a board holding:

- an error condition with a wrapped cause;
- a warning anchored to the table pane, with values and a remedy;
- an event that recurred three times;
- an info condition.

The chip shows the error with its word, its message and an "and 3 more"
button. Clicking the button opens the floating list. The badge counts the one record about
the table.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"problemview"}
{"do":"wait","contains":"problemview","settleMs":400}
{"do":"click","contains":"problemview"}
{"do":"wait","name":"and 3 more","role":"button","settleMs":600}
{"do":"wait","valueContains":"37 of 1000 rows were skipped","role":"label"}
{"do":"wait","valueContains":"3 times","role":"label"}
{"do":"capture","text":"problemview","sidecars":["tree"]}

{"do":"note","text":"--- the chip opens every record in a window of its own ---"}
{"do":"click","name":"and 3 more","role":"button","comment":"the named control beside the chip"}
{"do":"wait","contains":"Problems · 4","role":"window","settleMs":600}
{"do":"capture","text":"problemview-open"}
```
