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
    BOXER_PLAY_FOCUS_TABLE: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# view list

The list of views beside the result (ADR-0436 (proposed) §SD6): every view,
under the question it answers, with whether it fits the result or what it
needs. The strip holds the views that are open. Choosing one that fits opens
it; choosing one that does not opens it on its guide; its tab closes it again.

```sql
SELECT engine, count() AS tables FROM system.tables GROUP BY engine ORDER BY tables DESC
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","contains":"Chart fits","role":"button","timeoutMs":20000}
{"do":"wait","contains":"Kanban needs lane, title","role":"button"}
{"do":"wait","contains":"Sankey needs a CTE flows","role":"button"}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"25_view_list","sidecars":["svg","tree"]}
{"do":"click","contains":"Chart fits","role":"button"}
{"do":"wait","name":"Close Chart","role":"button"}
{"do":"sleep","settleMs":1000}
{"do":"capture","text":"25_view_list_chart"}
{"do":"click","contains":"Kanban needs","role":"button"}
{"do":"wait","valueContains":"One row is one card","role":"label","timeoutMs":10000}
{"do":"capture","text":"25_view_list_guide"}
{"do":"click","name":"Close Kanban","role":"button","pointer":true}
{"do":"click","name":"Close Table","role":"button","pointer":true}
{"do":"click","name":"Close Chart","role":"button","pointer":true}
{"do":"sleep","settleMs":600}
{"do":"capture","text":"25_view_list_none"}
{"do":"click","contains":"Chart fits","role":"button","comment":"it comes back to its place"}
{"do":"wait","name":"Close Chart","role":"button"}
{"do":"sleep","settleMs":600}
{"do":"capture","text":"25_view_list_closed"}
```
