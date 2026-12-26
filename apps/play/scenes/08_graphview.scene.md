---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1920x1200
  stepSettleMs: 350
  matrix: {themes: [dark, light]}
  env:
    BOXER_PLAY_WINDOW_SIZE: "1888x1100"
    BOXER_PLAY_AUTORUN: "1"
    BOXER_PLAY_FOCUS_GRAPHVIEW: "1"
  requires: ["clickhouse", "table:default.planes_mercator_sample100"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# graphview

Graphview — the same two CTEs as the Network scene, read live (ADR-0227): a force layout with centre gravity, each group drawn as a translucent aura with a clickable legend. A click on a node, or the arrow keys and Space, selects it with its neighbours

```sql
WITH
  top_ops AS (
    SELECT ownOp
    FROM default.planes_mercator_sample100
    WHERE ownOp != '' AND t != ''
    GROUP BY ownOp
    ORDER BY uniq(icao) DESC
    LIMIT 6
  ),
  fleets AS (
    SELECT ownOp, t
    FROM default.planes_mercator_sample100
    WHERE t != '' AND ownOp IN (SELECT ownOp FROM top_ops)
    GROUP BY ownOp, t
  ),
  vertices AS (
    SELECT DISTINCT ownOp AS id, ownOp AS label, 'operator' AS `group` FROM fleets
    UNION ALL
    SELECT DISTINCT t, t, 'aircraft type' FROM fleets
  ),
  edges AS (
    SELECT ownOp AS source, t AS target FROM fleets
  )
SELECT * FROM edges
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"sleep","settleMs":6000}
{"do":"capture","text":"08_graphview","settleMs":600}
{"do":"click","name":"B738","pointer":true,"comment":"a node is named by its label; the selection keeps its edges and neighbours, the rest recedes"}
{"do":"hover","x":5,"y":5}
{"do":"capture","text":"08_graphview_selected","settleMs":900}
{"do":"key","text":"ArrowRight","comment":"the click gave the pane the keyboard"}
{"do":"key","text":"Space"}
{"do":"capture","text":"08_graphview_keyboard","settleMs":900}
{"do":"key","text":"Escape"}
{"do":"click","name":"auras by group","role":"check_box"}
{"do":"capture","text":"08_graphview_auras","settleMs":1200}
```
