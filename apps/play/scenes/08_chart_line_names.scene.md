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

# chart line names

Chart — under the Line mark each line is named where it ends, in place of the legend (ADR-0172, update of 2026-12-13): two names that would overlap are moved apart, and a line whose values stop early is joined to its name by a dotted run. The second capture hides one line by a click on its name.

```sql
SELECT 2014 + number / 4                                                   AS x,
       round(22 + 0.018 * number * number + 2 * sin(number / 3), 1)       AS "North America",
       round(20 + 0.0165 * number * number + 2 * sin(number / 3 + 2), 1)  AS "Europe",
       round(12 + 0.0195 * number * number, 1)                            AS "Asia Pacific",
       if(number < 34, round(8 + 0.02 * number * number, 1), NULL)        AS "Latin America",
       round(9 + 0.005 * number * number + sin(number / 4), 1)            AS "Rest of world"
FROM numbers(48)
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","name":"Latin America","comment":"a line's name is a node, as a legend row was"}
{"do":"wait","name":"Asia Pacific"}
{"do":"capture","text":"08_chart_line_names"}
{"do":"click","name":"Europe","pointer":true,"settleMs":500}
{"do":"capture","text":"08_chart_line_names_hidden"}
```
