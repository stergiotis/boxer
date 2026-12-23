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
    BOXER_PLAY_FOCUS_WORLD: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# world guide

World — a result with a text and a number, and no country in the text. Only
the values tell, so the pane reads them first and then draws its guide with
that reason.

```sql
SELECT engine, count() AS tables FROM system.tables GROUP BY engine
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","valueContains":"One row is one country","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"13_world_guide","sidecars":["svg","tree"]}
{"do":"click","name":"Show an example"}
{"do":"click","name":"Put the example in the editor"}
{"do":"wait","valueContains":"Press Run to draw it","role":"label"}
{"do":"click","name":"Run","whenEnabled":true}
{"do":"wait","value":"The editor holds the guide's query.","role":"label","timeoutMs":20000}
{"do":"sleep","settleMs":1500}
{"do":"capture","text":"13_world_guide_drawn"}
```
