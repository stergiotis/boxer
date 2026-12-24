---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1280x900
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
  layoutExceptions:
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

# Notebook — an edit outlives the next notebook opened

A sentence of the `minimal` sample is changed, and another sample is opened
over it. The status row says the edited notebook is kept, and **Open
edited** brings it back with the change in it.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","valueContains":"The first record stands in for a table","role":"label","pointer":true,"settleMs":500}
{"do":"click","valueContains":"The first record stands in for a table","role":"label","pointer":true,"settleMs":500}
{"do":"key","text":"End","modifiers":18,"settleMs":200}
{"do":"type","role":"multiline_text_input","text":" Mine.","settleMs":300}
{"do":"key","text":"Escape","settleMs":500}
{"do":"wait","value":"not stored","role":"label"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"click","contains":"Open sample","role":"button","settleMs":400}
{"do":"click","name":"report","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"report.md","role":"label"}
{"do":"wait","valueContains":"minimal.md is kept while this window is open","role":"label"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"click","contains":"Open edited","role":"button","settleMs":400}
{"do":"capture","text":"notebook-edited-kept","settleMs":300}
{"do":"click","contains":"minimal.md","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","valueContains":"Mine.","role":"label","comment":"the change is in it"}
```
