---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1400x1000
  stepSettleMs: 350
  env:
    BOXER_PLAY_WINDOW_SIZE: "1368x940"
    BOXER_PLAY_AUTORUN: "1"
    BOXER_PLAY_FOCUS_TIMELINE: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# timeline_gestures

The Timeline pane worked by hand on rows made in the query: a bar clicked by its
name and the arrow keys going on from it, two overlapping bars of one lane on
half the height each, a range on the strip under the axis, a view panned off the
events and the double-click that brings it back.

```sql
SELECT
  toDateTime64('2026-05-15 08:00:00', 3, 'UTC') + toIntervalMinute(c1) AS _tl_time,
  _tl_time + toIntervalMinute(c2)                                      AS _tl_time_end,
  c3                                                                   AS _tl_lane
FROM values((0, 45, 'ingest'), (30, 70, 'ingest'), (150, 20, 'ingest'),
            (60, 95, 'backup'), (200, 15, 'backup'), (90, 0, 'deploy'))
```

```jsonl trace
{"do":"wait","name":"ingest · 1 h 10 min","comment":"the bars are drawn, each under its lane and length"}
{"do":"click","name":"ingest · 1 h 10 min","pointer":true}
{"do":"wait","valueContains":"row 2 / 6","role":"label","comment":"the click wrote the selection; the Detail pane follows"}
{"do":"key","text":"ArrowRight"}
{"do":"wait","valueContains":"row 3 / 6","role":"label"}
{"do":"key","text":"ArrowDown"}
{"do":"wait","valueContains":"row 5 / 6","role":"label","comment":"the nearest in time on the lane below"}
{"do":"hover","name":"backup · 1 h 35 min"}
{"do":"capture","text":"04_timeline_selected"}
{"do":"drag","name":"Range","x":160,"y":0}
{"do":"wait","contains":"Range: 2026-05-15 "}
{"do":"capture","text":"04_timeline_range"}
{"do":"drag","name":"backup · 1 h 35 min","x":900,"y":0}
{"do":"wait","name":"Show all","comment":"the view was moved"}
{"do":"capture","text":"04_timeline_panned"}
{"do":"click","name":"backup","pointer":true,"count":2,"comment":"a double-click on the pane's canvas takes the view back"}
{"do":"wait","name":"backup · 1 h 35 min"}
```
