---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  requires: [clickhouse]
  matrix: {sizes: [1100x900], themes: [dark, light]}
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — a value is set, and what reads it runs

A query that is a row of constants is a line of fields (ADR-0442). Changing
one writes the statement and runs it with the queries that read it.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","contains":"Add a cell","role":"button","settleMs":400}
{"do":"click","contains":"Values to set","role":"button","settleMs":600}
{"do":"key","text":"A","modifiers":18,"settleMs":200}
{"do":"type","role":"multiline_text_input","text":"SELECT 250 AS most, true AS rounded","settleMs":300}
{"do":"key","text":"Enter","modifiers":18,"settleMs":600}
{"do":"key","text":"Escape","settleMs":500}
{"do":"click","contains":"Add a cell","role":"button","settleMs":400}
{"do":"click","contains":"Query","role":"button","settleMs":600}
{"do":"type","role":"multiline_text_input","text":"SELECT count() AS below, any((SELECT most FROM settings)) AS most FROM readings WHERE lag_ms < (SELECT most FROM settings)","settleMs":300}
{"do":"key","text":"Escape","settleMs":300}
{"do":"key","text":"Enter","modifiers":18,"settleMs":600}
{"do":"click","contains":"Run 2","role":"button","settleMs":900}
{"do":"click","name":"most","role":"text_input","pointer":true,"settleMs":300}
{"do":"capture","text":"notebook-values-before","settleMs":300,"sidecars":["tree"]}
{"do":"key","text":"A","modifiers":18,"settleMs":200}
{"do":"type","name":"most","role":"text_input","text":"400","settleMs":300}
{"do":"wait","name":"most","value":"400","role":"text_input"}
{"do":"key","text":"Enter","settleMs":1500,"comment":"the field is left: the statement has the value, and what reads it runs"}
{"do":"scroll_into_view","valueContains":"SELECT count() AS below","role":"label","settleMs":300}
{"do":"capture","text":"notebook-values-after","settleMs":300,"sidecars":["tree"]}
```
