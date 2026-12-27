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

# Notebook — a chart is changed without writing SQL

What is picked in the form of an open chart, or with the controls above its
picture, is written into the cell's statement.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","contains":"Add a cell","role":"button","settleMs":400}
{"do":"click","contains":"Shown as chart","role":"button","settleMs":900}
{"do":"wait","valueContains":"SELECT hours, mean_ms FROM totals","role":"multiline_text_input","comment":"it starts from the columns the query above has"}
{"do":"capture","text":"notebook-chart-form-start","settleMs":300,"sidecars":["tree"]}
{"do":"click","value":"totals","role":"combo_box","settleMs":500}
{"do":"click","name":"readings","role":"button","settleMs":900}
{"do":"wait","value":"SELECT t AS x, lag_ms FROM readings","role":"multiline_text_input","comment":"none of the columns is in the other query, so it starts from that one's"}
{"do":"scroll_into_view","name":"Bar","role":"button","settleMs":500}
{"do":"click","name":"Bar","role":"button","settleMs":700}
{"do":"wait","valueContains":"WITH chart_opts AS (SELECT 'bar' AS mark)","role":"multiline_text_input","comment":"a pick above the picture is in the text"}
{"do":"click","name":"Chart caption","role":"text_input","pointer":true,"settleMs":300}
{"do":"type","name":"Chart caption","role":"text_input","text":"Lag by the hour","settleMs":300}
{"do":"wait","valueContains":"SELECT 'Lag by the hour' AS caption","role":"multiline_text_input"}
{"do":"key","text":"Enter","settleMs":700,"comment":"the field is left, and the cell has the caption"}
{"do":"wait","value":"Lag by the hour","role":"label"}
{"do":"capture","text":"notebook-chart-form-picked","settleMs":300,"sidecars":["tree"]}
{"do":"click","value":"nothing","role":"combo_box","settleMs":500}
{"do":"capture","text":"notebook-chart-form-menu","settleMs":300,"sidecars":["tree"]}
{"do":"click","name":"nothing","role":"button","settleMs":600,"comment":"the keyboard is back in the statement after a pick"}
{"do":"key","text":"Escape","settleMs":700,"comment":"so Escape closes the cell"}
{"do":"wait","value":"Lag by the hour","role":"label"}
{"do":"capture","text":"notebook-chart-form-closed","settleMs":300,"sidecars":["tree"]}
```
