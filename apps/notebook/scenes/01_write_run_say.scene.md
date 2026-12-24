---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  matrix: {sizes: [1100x720, 720x600], themes: [dark, light]}
  requires: [clickhouse]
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

# Notebook — write a query, run it, say what it shows

The first of the five tasks of ADR-0433: from an empty window to a sentence
with a figure in it. The query makes its own rows, so any ClickHouse server
answers it and nothing on it is read; run the scene against a server that
is not somebody's own, since a run leaves a row in the query log.

```jsonl trace
{"do":"wait","value":"What do you want to find out?","role":"label","settleMs":400,"comment":"an empty window asks for the first step"}
{"do":"capture","text":"notebook-first","settleMs":300,"sidecars":["svg","tree"]}
{"do":"click","name":"Start with a query","role":"button","settleMs":500}
{"do":"type","role":"multiline_text_input","text":"SELECT max(number) AS most, count() AS days FROM numbers(7)","settleMs":300}
{"do":"capture","text":"notebook-writing","settleMs":300,"sidecars":["svg","tree"]}
{"do":"click","contains":"Run","role":"button","nth":0,"settleMs":300,"comment":"Run takes the open cell in, then computes"}
{"do":"wait","valueContains":"1 row","role":"label","comment":"the run answered: the query says how many rows it has, beside it"}
{"do":"wait","value":"not stored","role":"label"}

{"do":"note","text":"--- say what it shows, with the number read from the query ---"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","contains":"Add a cell","role":"button","settleMs":400}
{"do":"click","contains":"Text","role":"button","settleMs":500}
{"do":"type","role":"multiline_text_input","text":"Over […](val:query_1.days) days, at most […](val:query_1.most).","settleMs":300}
{"do":"key","text":"Escape","settleMs":600}
{"do":"wait","valueContains":"Over 7 days, at most 6.","role":"label","comment":"each figure shows the query's value, whatever stood in its place"}
{"do":"capture","text":"notebook-said","settleMs":300,"sidecars":["svg","tree"]}
```
