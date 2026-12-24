---
type: reference
audience: contributor
status: draft
scene:
  launch: mdedit
  size: 1400x1000
  env:
    BOXER_MDEDIT_DOC: "# Title\n\nFirst para.\n\nLast."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# mdedit — the menus reach the text in every view

ADR-0437: the window's commands are in its menu bar. Insert and Format act
where the caret is: in Split and Source on the source pane, whose field takes
the edit in its own undo, and in Blocks on the block editor. A block goes
below the one the caret is in, never into it. In Read there is nothing to
edit, and the items say so instead of going away. The source at each step
shows what the command wrote, and typing after it where the caret went.

```jsonl trace
{"do":"note","text":"ADR-0437 — the menus of the markdown editor"}
{"do":"wait","role":"multiline_text_input","settleMs":800}
{"do":"focus","role":"multiline_text_input"}
{"do":"key","text":"Home","modifiers":18,"settleMs":300}
{"do":"click","name":"Insert","role":"button","pointer":true,"settleMs":500}
{"do":"capture","text":"menus-insert"}
{"do":"click","name":"Bulleted list","role":"button","pointer":true,"settleMs":600}
{"do":"wait","role":"multiline_text_input","value":"# Title\n\n- \n\nFirst para.\n\nLast.","settleMs":300,"comment":"below the heading the caret was in"}
{"do":"key","text":"B","modifiers":18,"settleMs":500,"comment":"the pane has the keyboard, the caret in the new item"}
{"do":"wait","role":"multiline_text_input","value":"# Title\n\n- **bold**\n\nFirst para.\n\nLast.","settleMs":300}
{"do":"key","text":"Z","modifiers":18,"settleMs":400}
{"do":"key","text":"Z","modifiers":18,"settleMs":400,"comment":"both are in the field's own undo"}
{"do":"wait","role":"multiline_text_input","value":"# Title\n\nFirst para.\n\nLast.","settleMs":300}
{"do":"click","name":"File","role":"button","pointer":true,"settleMs":400}
{"do":"click","contains":"Open…","role":"button","pointer":true,"settleMs":500,"comment":"the seeded document is unsaved: a row under the bar asks first"}
{"do":"click","name":"Edit","role":"button","pointer":true,"settleMs":400}
{"do":"click","name":"Replace","role":"check_box","pointer":true,"settleMs":500}
{"do":"key","text":"Escape","settleMs":300}
{"do":"capture","text":"menus-rows","comment":"three rows of the bar's own height, the panes below them"}
{"do":"click","name":"Keep them","role":"button","pointer":true,"settleMs":500}
{"do":"click","contains":"Blocks","role":"button","settleMs":500}
{"do":"click","value":"First para.","role":"label","pointer":true,"settleMs":500}
{"do":"click","name":"Insert","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Table","role":"button","pointer":true,"settleMs":600}
{"do":"wait","role":"multiline_text_input","value":"a","settleMs":300,"comment":"a table below the paragraph, its first cell open"}
{"do":"key","text":"B","modifiers":18,"settleMs":500}
{"do":"click","name":"Edit","role":"button","pointer":true,"settleMs":500}
{"do":"capture","text":"menus-edit"}
{"do":"click","contains":"Undo","role":"button","pointer":true,"settleMs":500}
{"do":"click","contains":"Read","role":"button","settleMs":500}
{"do":"click","name":"File","role":"button","pointer":true,"settleMs":500}
{"do":"capture","text":"menus-file"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","name":"View","role":"button","pointer":true,"settleMs":500}
{"do":"capture","text":"menus-view"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","contains":"Source","role":"button","settleMs":500}
{"do":"wait","role":"multiline_text_input","value":"# Title\n\nFirst para.\n\n| a | b |\n| --- | --- |\n|  |  |\n\nLast.","settleMs":300}
```
