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
    BOXER_PLAY_FOCUS_KANBAN: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# kanban guide

Kanban — a result without `lane` and `title`. The guide lists both as
needed and asks which of the result's columns they are; the query it writes
only renames, so every other column is still there.

```sql
SELECT name, engine, database
FROM system.tables
WHERE database = 'system'
ORDER BY engine, name
LIMIT 60
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","valueContains":"One row is one card.","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"07_kanban_guide","sidecars":["svg","tree"]}
{"do":"click","value":"choose a column","role":"combo_box","nth":0}
{"do":"click","name":"engine","role":"button","pointer":true}
{"do":"click","value":"choose a column","role":"combo_box"}
{"do":"click","name":"name","role":"button","pointer":true}
{"do":"capture","text":"07_kanban_guide_adapted"}
{"do":"click","name":"Put the adapted query in the editor"}
{"do":"wait","valueContains":"Press Run to draw it","role":"label"}
{"do":"click","name":"Run","whenEnabled":true}
{"do":"wait","value":"The editor holds the guide's query.","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1500}
{"do":"capture","text":"07_kanban_guide_drawn"}
```
