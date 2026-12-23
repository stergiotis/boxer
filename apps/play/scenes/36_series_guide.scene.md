---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1920x1200
  stepSettleMs: 350
  env:
    BOXER_PLAY_WINDOW_SIZE: "1888x1100"
    BOXER_PLAY_AUTORUN: "1"
    BOXER_PLAY_FOCUS_SERIES: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# series guide

Series — a plain `DateTime` reaches the pane as a whole number, so nothing in
this result is a time to it. The guide offers the column in the cast that
keeps its type; the person picks it, takes the adapted query and runs it.

```sql
SELECT toDateTime('2026-03-02 00:00:00', 'UTC') + number * 600 AS sampled_at,
       round(40 + 15 * sin(number / 23), 1) AS load
FROM numbers(288)
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","valueContains":"One row is one moment","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"36_series_guide","sidecars":["svg","tree"]}
{"do":"click","value":"choose a column","role":"combo_box"}
{"do":"click","name":"sampled_at","role":"button","pointer":true}
{"do":"wait","name":"Put the adapted query in the editor"}
{"do":"capture","text":"36_series_guide_adapted","sidecars":["svg","tree"]}
{"do":"click","name":"Put the adapted query in the editor"}
{"do":"wait","valueContains":"Press Run to draw it","role":"label"}
{"do":"click","name":"Run","whenEnabled":true}
{"do":"wait","value":"The editor holds the guide's query.","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1500}
{"do":"capture","text":"36_series_guide_drawn"}
```
