---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1100x720
  requires: [clickhouse]
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# A query that cannot run

One query of a notebook does not parse. Its cell says so and where; the
notebook stays in view and the other queries run (ADR-0433 §SD5). Storing
waits for it.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":800}
{"do":"click","contains":"\ue3d4 Add a cell","role":"button","settleMs":400}
{"do":"click","contains":"Query","role":"button","nth":0,"settleMs":500}
{"do":"type","role":"multiline_text_input","text":"SELECT FROM WHERE (","settleMs":300}
{"do":"key","text":"Escape","settleMs":600}
{"do":"key","text":"Escape","settleMs":600}

{"do":"note","text":"--- its cell says what is wrong, and the row that something is ---"}
{"do":"wait","valueContains":"Cannot run.","role":"label"}
{"do":"wait","valueContains":"does not parse, at line:column 1:19","role":"label"}
{"do":"wait","valueContains":"1 of 3 queries without a current result, 1 cannot run","role":"label"}
{"do":"wait","value":"minimal.md","role":"label"}
{"do":"capture","text":"cannot-run","settleMs":500}

{"do":"note","text":"--- the others run all the same ---"}
{"do":"click","contains":"Run again","role":"button","settleMs":600}
{"do":"wait","valueContains":"24 rows","role":"label"}
{"do":"wait","valueContains":"1 of 3 queries without a current result, 1 cannot run","role":"label"}
{"do":"capture","text":"others-ran","settleMs":500}
```
