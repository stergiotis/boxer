---
type: reference
audience: contributor
status: draft
scene:
  launch: appstate
  requires: [clickhouse]
  matrix:
    sizes: [1400x1000, 900x700]
    themes: [light]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# appstate — what each app keeps

ADR-0185's manager window. A scene's host keeps app state in memory, away from
the state table of the person whose server it uses (ADR-0396 §7), and the
window lists the table. So the scene shows the window with nothing stored: it
reads `keelson('app_state')` through the host without an error, says that
nothing is stored and why that may be, and greys what cannot be cleared. The
lists, the two questions and what a clearing does are covered by the Go tests
over a store, and by the tour's picture. The scene ends with F1 on the window's
own help.

```jsonl trace
{"do":"wait","valueContains":"Nothing stored, read","role":"label"}
{"do":"wait","valueContains":"No app keeps anything.","role":"label"}
{"do":"capture","text":"appstate","sidecars":["svg","tree"]}

{"do":"note","text":"--- the menu lists every command, greyed where it does not apply ---"}
{"do":"click","name":"State","role":"button","settleMs":400}
{"do":"wait","name":"Refresh","role":"button"}
{"do":"capture","text":"appstate-menu"}
{"do":"key","text":"Escape","settleMs":400}

{"do":"note","text":"--- F1 over the window opens the window's help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"App state","role":"label","comment":"the reader shows the overview, not the index"}
{"do":"capture","text":"appstate-help"}
```
