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
    BOXER_PLAY_FOCUS_TREEMAP: "1"
  requires: ["clickhouse", "table:default.planes_mercator_sample100"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# treemap

Treemap — the same population the Icicle scene draws, read as nested areas (ADR-0166): area is the position count, colour is the typical altitude, and the drill navigation replaces the depth axis. The scene drills into the largest operator by its cell's name and asserts what the summary line says of it

```sql
WITH
  ops AS (
    SELECT ownOp
    FROM default.planes_mercator_sample100
    WHERE ownOp != '' AND t != '' AND desc != '' AND altitude > 0
    GROUP BY ownOp
    ORDER BY count() DESC
    LIMIT 8
  ),
  legs AS (
    SELECT ownOp AS op,
           splitByChar(' ', desc)[1] AS maker,
           t AS model,
           altitude AS alt
    FROM default.planes_mercator_sample100
    WHERE ownOp IN (SELECT ownOp FROM ops)
      AND t != '' AND desc != '' AND altitude > 0
  )
SELECT [op, maker, model] AS stack,
       count()            AS value,
       round(avg(alt))    AS color,
       'positions'        AS unit
FROM legs
GROUP BY stack
ORDER BY value DESC
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"sleep","settleMs":2500}
{"do":"capture","text":"08_treemap","settleMs":600}
{"do":"click","name":"4 deep"}
{"do":"capture","text":"08_treemap_deep","settleMs":600}
{"do":"click","name":"full"}
{"do":"capture","text":"08_treemap_all","settleMs":600}
{"do":"click","name":"drill"}
{"do":"click","value":"DELTA AIR LINES INC","role":"label","pointer":true,"comment":"the operator with the most positions; its name label sits over the cell Frame that senses the click, so the press lands where it is drawn"}
{"do":"wait","name":"all","role":"button","comment":"the root is a breadcrumb button only once the view has drilled below it"}
{"do":"read","valueContains":" children","role":"label","pattern":"— (?P<positions>\\d+) positions \\([\\d.]+%\\) · (?P<children>\\d+) child","comment":"the summary line now describes the drilled cell"}
{"do":"expect","of":"children","min":2,"comment":"the makers under the operator; how many is the sample's"}
{"do":"expect","of":"positions","min":2}
{"do":"capture","text":"08_treemap_drill","settleMs":600}
```
