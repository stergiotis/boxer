---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1200x900
  matrix: {themes: [dark, light]}
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# cmdwidget — menu items, a setting in a menu, and toolbar buttons

The gallery's cmdwidget demo. No job is selected at first, so *Retry job* and
*Follow the log* are greyed; the captures hold the pointer on each, and on the
greyed *Retry* button, to show that the hover gives the reason. The tree does
not carry tooltips or a check box's state, so those are read from the
pictures. With the job selected the same commands work, and the count under
the buttons says that each click was reported once.

```jsonl trace
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"cmdwidget"}
{"do":"wait","contains":"cmdwidget","settleMs":400}
{"do":"click","contains":" cmdwidget","nth":0}
{"do":"wait","name":"Select or deselect the job","role":"button","settleMs":600}
{"do":"hover","name":"Retry","role":"button"}
{"do":"capture","text":"cmdwidget-button-greyed","sidecars":["tree"],"settleMs":900}
{"do":"click","name":"Job","role":"button","pointer":true,"settleMs":400}
{"do":"hover","name":"Retry job","role":"button"}
{"do":"capture","text":"cmdwidget-item-greyed","sidecars":["tree"],"settleMs":900}
{"do":"hover","name":"Follow the log","role":"check_box"}
{"do":"capture","text":"cmdwidget-check-greyed","sidecars":["tree"],"settleMs":900}
{"do":"key","text":"Escape","settleMs":300}

{"do":"note","text":"--- with a job selected the commands apply ---"}
{"do":"click","name":"Select or deselect the job","role":"button","settleMs":400}
{"do":"click","name":"Job","role":"button","pointer":true,"settleMs":400}
{"do":"click","name":"Follow the log","role":"check_box","pointer":true}
{"do":"wait","value":"given: 1 follow","role":"label"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","name":"Retry","role":"button"}
{"do":"wait","value":"given: 2 retry","role":"label"}
{"do":"click","name":"Job","role":"button","pointer":true,"settleMs":400}
{"do":"hover","name":"Follow the log","role":"check_box"}
{"do":"capture","text":"cmdwidget-check-on","sidecars":["tree"],"settleMs":900}
```
