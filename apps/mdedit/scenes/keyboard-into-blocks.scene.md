---
type: reference
audience: contributor
status: draft
scene:
  launch: mdedit
  size: 1400x1000
  env:
    BOXER_MDEDIT_DOC: "Intro.\n\n| name | n |\n| --- | --- |\n| beta | 2 |\n\nAfter.\n\n```go\nx := 1\n```\n"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# mdedit — the keyboard follows into a table and a code block

ADR-0334 §SD4: an arrow at a block's edge moves into the neighbour. A table
and a fence are several fields, and one of them has to take the keyboard, or
the arrow that left the paragraph leaves the person with none. The scene
opens one paragraph with the pointer and from there uses keys alone — no
`focus` step and no `type`, which would focus for it. Ctrl+B and Tab act only
in the field that has the focus, so what they change says where it was.

```jsonl trace
{"do":"note","text":"ADR-0334 — the keyboard follows into a sub-editor"}
{"do":"wait","role":"multiline_text_input","settleMs":600}
{"do":"click","contains":"Blocks","role":"button","settleMs":500}
{"do":"click","value":"Intro.","role":"label","pointer":true,"settleMs":500}
{"do":"key","text":"ArrowDown","settleMs":500,"comment":"into the table: its first cell, the caret at its start"}
{"do":"key","text":"B","modifiers":18,"settleMs":500}
{"do":"wait","role":"multiline_text_input","value":"**bold**name","settleMs":200}
{"do":"key","text":"Escape","settleMs":400,"comment":"the table is selected"}
{"do":"key","text":"Enter","settleMs":500,"comment":"and opened again, the caret in its last cell"}
{"do":"key","text":"Tab","settleMs":500,"comment":"Tab past the last cell adds a row"}
{"do":"key","text":"Z","modifiers":18,"settleMs":500,"comment":"undo takes the row the caret is in; the row above has it now"}
{"do":"key","text":"B","modifiers":18,"settleMs":500}
{"do":"wait","role":"multiline_text_input","value":"beta**bold**","settleMs":200}
{"do":"capture","text":"keyboard-into-table"}
{"do":"key","text":"ArrowDown","settleMs":500,"comment":"past the last row, into the paragraph below"}
{"do":"wait","role":"multiline_text_input","value":"After.","settleMs":200}
{"do":"key","text":"ArrowDown","settleMs":500,"comment":"and on into the code block's body"}
{"do":"key","text":"Tab","settleMs":500}
{"do":"wait","role":"multiline_text_input","value":"\tx := 1","settleMs":200}
{"do":"click","contains":"Source","role":"button","settleMs":500}
{"do":"wait","role":"multiline_text_input","value":"Intro.\n\n| **bold**name | n |\n| --- | --- |\n| beta**bold** | 2 |\n\nAfter.\n\n```go\n\tx := 1\n```\n","settleMs":300}
```
