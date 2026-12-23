---
type: reference
audience: contributor
status: draft
scene:
  launch: mdedit
  size: 1400x1000
  env:
    BOXER_MDEDIT_DOC: "# Data\n\n| name | n |\n| --- | --- |\n| beta | 2 |\n| alpha | 10 |\n\nAfter.\n"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# mdedit — a table edited in place

ADR-0437: an open table looks as it renders. The cell with the caret is a
field, and a handle before its row and one above its column open the menus:
insert, move, delete, align, sort. The two + at the edges add a row and a
column. A handle drags its row or column to another place, and Ctrl+↑/↓
moves the row the caret is in. The source pane at the end shows the bytes:
the rows in their new order, the delimiter row carrying the alignment, the
heading untouched; the Read mode before it shows the rendered table
honouring that alignment.

The handles carry their names in the accessibility tree with no role of
their own, hence `unknown`. They and the menus' items are pressed with
`pointer`: a menu opens on a press and closes on a click, and neither is the
accessibility click.

```jsonl trace
{"do":"note","text":"ADR-0437 — a table edited in place: handles, menus, drag and keys"}
{"do":"wait","role":"multiline_text_input","settleMs":600}
{"do":"click","contains":"Blocks","role":"button","settleMs":500}
{"do":"wait","value":"beta","role":"label","settleMs":400}
{"do":"click","value":"beta","role":"label","pointer":true,"settleMs":600,"comment":"opens the table with this cell current"}
{"do":"wait","role":"multiline_text_input","value":"beta","settleMs":300}
{"do":"wait","value":"alpha","role":"label","settleMs":100,"comment":"the other cells stay as they render"}
{"do":"click","name":"Row menu","role":"unknown","pointer":true,"settleMs":500}
{"do":"capture","text":"tables-row-menu"}
{"do":"click","name":"Insert row below","role":"button","pointer":true,"settleMs":500}
{"do":"type","role":"multiline_text_input","text":"gamma","settleMs":400,"comment":"the new row's first cell is the current one"}
{"do":"wait","role":"multiline_text_input","value":"gamma","settleMs":300}
{"do":"key","text":"ArrowDown","modifiers":18,"settleMs":500,"comment":"Ctrl+↓ moves the gamma row below alpha"}
{"do":"wait","role":"multiline_text_input","value":"gamma","settleMs":300}
{"do":"key","text":"Tab","settleMs":400,"comment":"Tab past the last row's first cell: the n column is current"}
{"do":"click","name":"Column menu","role":"unknown","pointer":true,"settleMs":500}
{"do":"capture","text":"tables-column-menu"}
{"do":"click","name":"Sort rows descending","role":"button","pointer":true,"settleMs":500}
{"do":"capture","text":"tables-sorted","comment":"the body sorted by n, the empty cell last"}
{"do":"click","value":"beta","role":"label","pointer":true,"settleMs":500}
{"do":"drag","name":"Row menu","role":"unknown","x":0,"y":-34,"steps":10,"durationMs":400,"settleMs":600,"comment":"the handle drags the beta row above alpha"}
{"do":"click","name":"Add column","role":"unknown","pointer":true,"settleMs":500}
{"do":"click","value":"10","role":"label","pointer":true,"settleMs":500}
{"do":"click","name":"Column menu","role":"unknown","pointer":true,"settleMs":500}
{"do":"click","name":"Align right","role":"button","pointer":true,"settleMs":500}
{"do":"capture","text":"tables-reshaped"}
{"do":"click","contains":"Read","role":"button","settleMs":500}
{"do":"capture","text":"tables-rendered","comment":"the rendered table honours the delimiter row: the n column right-aligned"}
{"do":"click","contains":"Source","role":"button","settleMs":500}
{"do":"wait","role":"multiline_text_input","value":"# Data\n\n| name | n |  |\n| --- | --: | --- |\n| beta | 2 |  |\n| alpha | 10 |  |\n| gamma |  |  |\n\nAfter.\n","settleMs":400,"comment":"the bytes: every row re-emitted since the column was added, the delimiter row aligned, the heading and the paragraph untouched"}
```
