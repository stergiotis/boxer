---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  matrix: {sizes: [1100x900], themes: [dark, light]}
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — work outlives its window

A notebook that was edited and then left for another one is a draft when the
window closes (ADR-0441), and *Open edited* in the next window lists it. The
state store of a scene is held in memory, so the drafts of the person who runs
it are not touched.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","contains":"Add a cell","role":"button","settleMs":400}
{"do":"click","contains":"Query","role":"button","settleMs":600}
{"do":"type","role":"multiline_text_input","text":"SELECT 42 AS answer","settleMs":300}
{"do":"key","text":"Escape","settleMs":600}
{"do":"click","name":"Notebook","role":"button","nth":0,"settleMs":400}
{"do":"hover","contains":"Open sample","role":"button","settleMs":600}
{"do":"click","name":"report","role":"button","nth":0,"settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"report.md","role":"label","settleMs":600}
{"do":"click","name":"Close window","role":"button","settleMs":900}
{"do":"click","name":"Apps","role":"button","settleMs":600}
{"do":"click","contains":"Notebook","role":"button","nth":0,"settleMs":1200}
{"do":"click","name":"Notebook","role":"button","nth":0,"settleMs":500}
{"do":"hover","contains":"Open edited","role":"button","settleMs":600}
{"do":"wait","contains":"minimal.md (edited) · left","role":"button"}
{"do":"capture","text":"notebook-drafts-menu","settleMs":300,"sidecars":["tree"]}
{"do":"click","contains":"minimal.md (edited) · left","role":"button","settleMs":900}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","name":"answer","value":"42","role":"text_input","comment":"the query that was written in the closed window: a row of constants, so a field"}
{"do":"capture","text":"notebook-drafts-back","settleMs":300,"sidecars":["tree"]}
```
