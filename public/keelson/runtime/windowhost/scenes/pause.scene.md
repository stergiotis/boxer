---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1400x900
  requires: [clickhouse]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# windowhost — pausing a window

ADR-0354 on the headless host. Pause, in the Window menu the host puts in
play's menu bar, replaces the body with the paused state: since when, that
play's background work continues because play does not stop it, and Resume.
Resume from the paused state brings play's body back. The scene needs the
Window menu's items shown: `KEELSON_WINDOW_PAUSE_BUTTON` not false.

```jsonl trace
{"do":"wait","name":"Run","role":"button"}
{"do":"click","name":"Window","role":"button","nth":1,"settleMs":300,"comment":"the window's; the desktop's menu bar has the first"}
{"do":"click","name":"Pause","role":"button","pointer":true,"comment":"a pointer press closes the menu; an accessibility click leaves it open"}
{"do":"read","valueContains":"Paused for","role":"label","pattern":"^\\S+ Paused for (?P<secs>\\d+) s$"}
{"do":"wait","valueContains":"Its background work continues","role":"label","comment":"play does not implement app.PausableAppI"}
{"do":"capture","text":"windowhost-paused","settleMs":500}
{"do":"click","name":" Resume","role":"button","comment":"the paused state's; the menu's Resume is behind the closed Window menu"}
{"do":"wait","name":"Run","role":"button","comment":"play's body is back"}
{"do":"click","name":"Window","role":"button","nth":1,"settleMs":300,"comment":"the window's; the desktop's menu bar has the first"}
{"do":"wait","name":"Pause","role":"button","comment":"the menu offers Pause again"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"capture","text":"windowhost-resumed","settleMs":500}
```
