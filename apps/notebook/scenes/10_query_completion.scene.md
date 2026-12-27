---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  matrix: {sizes: [1100x720], themes: [dark, light]}
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — a query is written with completion

The open query has play's list at the caret (ADR-0432). It offers the queries
above it with the columns of their results beside what the server has. Escape
closes the list first and the cell second.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","name":"View","role":"button","settleMs":400}
{"do":"click","name":"Show every query","settleMs":300}
{"do":"key","text":"Escape","settleMs":300}
{"do":"scroll_into_view","valueContains":"SELECT count() AS hours","role":"label","settleMs":300}
{"do":"click","valueContains":"SELECT count() AS hours","role":"label","pointer":true,"settleMs":400}
{"do":"click","valueContains":"SELECT count() AS hours","role":"label","pointer":true,"settleMs":600}
{"do":"key","text":"End","modifiers":18,"settleMs":200}
{"do":"type","role":"multiline_text_input","text":" WHERE la","settleMs":900}
{"do":"wait","valueContains":"lag_ms","role":"label","nth":0}
{"do":"capture","text":"notebook-completion-list","settleMs":300,"sidecars":["tree"]}
{"do":"key","text":"Tab","settleMs":500}
{"do":"wait","valueContains":"WHERE lag_ms","role":"multiline_text_input","comment":"the candidate is written over the letters"}
{"do":"type","role":"multiline_text_input","text":" > 100 AND la","settleMs":600}
{"do":"key","text":"Escape","settleMs":400,"comment":"closes the list"}
{"do":"wait","valueContains":"AND la","role":"multiline_text_input","comment":"and not the cell"}
{"do":"key","text":"Escape","settleMs":600}
{"do":"wait","value":"needs running","role":"label","comment":"the second one closes the cell"}
```
