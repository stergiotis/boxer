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
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# treemap gloss

Treemap — amounts written by the columns' glosses (ADR-0186): `value@gloss/bytes` and `color@gloss/percent;unit=share`, in the cells, on the colour scale and in the tooltip, as the Table writes them; the Icicle's axis is in bytes too

```sql
SELECT [kind, name] AS stack,
       size AS `value@gloss/bytes`,
       ratio AS `color@gloss/percent;unit=share`
FROM values('kind String, name String, size UInt64, ratio Float64',
            ('events', 'body', 5368709120, 0.21),
            ('events', 'when', 1610612736, 0.034),
            ('events', 'id', 1073741824, 0.9996),
            ('users', 'name', 805306368, 0.42),
            ('users', 'mail', 536870912, 0.5))
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","valueContains":"8.8 GiB total","role":"label"}
{"do":"hover","name":"events","role":"unknown"}
{"do":"capture","text":"08_treemap_gloss","settleMs":600}
{"do":"click","contains":"Icicle, fits","role":"button"}
{"do":"wait","name":"events","role":"unknown"}
{"do":"capture","text":"08_treemap_gloss_icicle","settleMs":900}
{"do":"click","name":"Table","role":"button","nth":0}
{"do":"capture","text":"08_treemap_gloss_table","settleMs":900}
```
