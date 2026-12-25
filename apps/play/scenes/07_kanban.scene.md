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
  requires: ["clickhouse", "table:default.planes_mercator_sample100"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# kanban

Kanban — the result as a board (ADR-0122): the lane/title columns by name, an optional lanes node fixing the column order. A click selects a card and gives the board the arrow keys: down the lane, across to the next, and Detail follows

```sql
WITH lanes AS (
  SELECT arrayJoin(['A320', 'B738', 'A20N']) AS lane
)
SELECT t AS lane, r AS title, any(`desc`) AS subtitle
FROM default.planes_mercator_sample100
WHERE t IN ('A320', 'B738', 'A20N') AND r != ''
GROUP BY t, r
ORDER BY lane, title
LIMIT 20 BY lane
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"sleep","settleMs":1800}
{"do":"capture","text":"07_kanban"}
{"do":"wait","value":"detail · row 1 / 60","role":"label"}
{"do":"click","value":"4X-ABG","role":"label","nth":0,"pointer":true,"comment":"the board's card; Detail repeats its title"}
{"do":"wait","value":"detail · row 21 / 60","role":"label","comment":"the first lane is A320, which the lanes node put before A20N"}
{"do":"key","text":"ArrowDown"}
{"do":"wait","value":"detail · row 22 / 60","role":"label"}
{"do":"key","text":"ArrowRight"}
{"do":"wait","value":"detail · row 42 / 60","role":"label"}
{"do":"key","text":"End"}
{"do":"wait","value":"detail · row 60 / 60","role":"label"}
{"do":"capture","text":"07_kanban_keys","settleMs":900}
```
