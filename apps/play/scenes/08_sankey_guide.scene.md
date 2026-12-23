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
    BOXER_PLAY_FOCUS_SANKEY: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# sankey guide

Sankey — a query with no `flows` CTE. The guide names the CTE and its
columns; here the person opens the example instead, puts it in the editor and
runs it. The example brings its own rows.

```sql
SELECT database, engine, count() AS tables
FROM system.tables
GROUP BY database, engine
ORDER BY tables DESC
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","valueContains":"One row is one flow","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"08_sankey_guide","sidecars":["svg","tree"]}
{"do":"click","name":"Show an example"}
{"do":"capture","text":"08_sankey_guide_example"}
{"do":"click","name":"Put the example in the editor"}
{"do":"wait","valueContains":"Press Run to draw it","role":"label"}
{"do":"click","name":"Run","whenEnabled":true}
{"do":"wait","value":"The editor holds the guide's query.","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1500}
{"do":"capture","text":"08_sankey_guide_drawn"}
```
