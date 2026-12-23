---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1000x800
  stepSettleMs: 350
  env:
    BOXER_PLAY_WINDOW_SIZE: "984x736"
    BOXER_PLAY_AUTORUN: "1"
  requires: ["clickhouse"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# menus at the smallest width

The first screen at 1000 points, the narrowest play is laid out for, and its
menus (ADR-0434 (proposed) §SD7): Query and View. A tool pane opened from View
joins the strip beside the editor, and closes the same way. The form that
publishes the result opens under the top bar.

```sql
SELECT database, count() AS tables FROM system.tables GROUP BY database ORDER BY tables DESC
```

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"wait","contains":"Chart fits","role":"button","timeoutMs":20000,"settleMs":1000}
{"do":"capture","text":"42_first_screen","sidecars":["tree"]}
{"do":"click","name":"Query","role":"button","settleMs":400}
{"do":"wait","contains":"Run subquery","role":"button"}
{"do":"wait","name":"Copy as notebook","role":"button"}
{"do":"capture","text":"42_menu_query"}
{"do":"key","text":"Escape"}
{"do":"click","name":"View","role":"button","settleMs":400}
{"do":"capture","text":"42_menu_view"}
{"do":"click","name":"Passes","role":"check_box"}
{"do":"key","text":"Escape"}
{"do":"wait","name":"Close Passes","role":"button"}
{"do":"capture","text":"42_passes_opened"}
{"do":"click","name":"Close Passes","role":"button"}
{"do":"click","name":"Query","role":"button","settleMs":400}
{"do":"click","name":"Publish the result…","role":"button","settleMs":400}
{"do":"key","text":"Escape"}
{"do":"wait","name":"Bundle name","role":"text_input"}
{"do":"capture","text":"42_publish_form"}
```
