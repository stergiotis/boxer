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

# chart opts

Chart — the query names the mark and the orientation in a `chart_opts` CTE
(ADR-0172, update of 2026-12-07): a stacked bar chart on its side, the first
category at the top. The horizontal box then stands it upright, and the Bar
chip sets the series side by side, still upright; the box lays those on
their side as well.

```sql
WITH chart_opts AS (SELECT 'stacked' AS mark, 'horizontal' AS orientation)
SELECT x, done, review, open
FROM values('x String, done Float64, review Float64, open Float64',
            ('api', 12, 3, 6), ('web', 8, 5, 2), ('data', 5, 2, 7),
            ('infra', 9, 1, 3), ('ml', 3, 4, -2))
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","name":"horizontal","settleMs":1500,"comment":"the box is drawn only under a bar mark, so chart_opts has arrived"}
{"do":"capture","text":"08_chart_opts_stacked_horizontal"}
{"do":"click","name":"horizontal","pointer":true,"settleMs":600}
{"do":"capture","text":"08_chart_opts_stacked_vertical"}
{"do":"click","name":"Bar","pointer":true,"settleMs":600}
{"do":"capture","text":"08_chart_opts_bar_vertical"}
{"do":"click","name":"horizontal","pointer":true,"settleMs":600}
{"do":"capture","text":"08_chart_opts_bar_horizontal"}
```
