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
    BOXER_PLAY_FOCUS_CHART: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chart reject

Chart — a result with no number in it. The pane shows its guide
(ADR-0436 (proposed) §SD3): what it draws, the columns it reads against the
ones the result has, and the query adapted to fit. Here the person picks
`engine`, takes the counted query, runs it and gets bars, then puts their own
query back.

```sql
SELECT database, name, engine
FROM system.tables
WHERE database NOT IN ('INFORMATION_SCHEMA', 'information_schema')
ORDER BY database, name
LIMIT 20
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","value":"count the rows by","role":"combo_box","timeoutMs":20000}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"08_chart_reject","sidecars":["svg","tree"]}
{"do":"click","value":"count the rows by","role":"combo_box"}
{"do":"click","name":"engine","role":"button","pointer":true}
{"do":"wait","name":"Put the adapted query in the editor"}
{"do":"capture","text":"08_chart_reject_adapted"}
{"do":"click","name":"Put the adapted query in the editor"}
{"do":"wait","valueContains":"Press Run to draw it","role":"label"}
{"do":"click","name":"Run","whenEnabled":true}
{"do":"wait","value":"The editor holds the guide's query.","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1500}
{"do":"capture","text":"08_chart_reject_drawn"}
{"do":"click","name":"Put my query back"}
{"do":"sleep","settleMs":500}
{"do":"capture","text":"08_chart_reject_back"}
```
