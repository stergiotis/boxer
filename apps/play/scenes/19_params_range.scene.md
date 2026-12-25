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
    BOXER_PLAY_FOCUS_TABLE: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# params range

Parameters — two DateTime parameters become one time range. A quick range sets
both, the fields take a time as a person writes it, a range that runs backwards
or cannot be read is refused with the reason, and the line under the control says the instants the
query gets.

```sql
SELECT {from:DateTime64(3, 'UTC')} AS lo, {to:DateTime64(3, 'UTC')} AS hi, dateDiff('minute', lo, hi) AS minutes
```

```jsonl trace
{"do":"wait","contains":"Last 1 hour","role":"button","comment":"the picker, on the last hour until told otherwise"}
{"do":"capture","text":"19_params_range_start"}
{"do":"click","contains":"Last 1 hour","role":"button"}
{"do":"wait","value":"now-1h","role":"text_input"}
{"do":"capture","text":"19_params_range_open"}
{"do":"focus","value":"now-1h","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","value":"now-1h","role":"text_input","text":"2026-05-15"}
{"do":"focus","value":"now","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","value":"now","role":"text_input","text":"2026-05-16"}
{"do":"click","name":"Apply time range"}
{"do":"wait","valueContains":"2026-05-15 00:00:00 – 2026-05-17 00:00:00 UTC · 2 d","role":"label","comment":"both days, the second one whole"}
{"do":"capture","text":"19_params_range_days"}
{"do":"click","contains":"2026-05-15 00:00","role":"button"}
{"do":"focus","value":"2026-05-16","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","value":"2026-05-16","role":"text_input","text":"2026-05-01"}
{"do":"click","name":"Apply time range"}
{"do":"wait","valueContains":"is not before To","role":"label"}
{"do":"capture","text":"19_params_range_refused"}
{"do":"click","contains":"2026-05-15 00:00","role":"button"}
{"do":"focus","value":"2026-05-01","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","value":"2026-05-01","role":"text_input","text":"soon"}
{"do":"click","name":"Apply time range"}
{"do":"wait","valueContains":"This range could not be read","role":"label"}
{"do":"capture","text":"19_params_range_unread"}
```
