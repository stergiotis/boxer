---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1300
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot point labels — callouts in a crowd

The gallery's implot point labels demo: a named scatter, a crowd of 140
named points and peaks named on a line. A label sits beside its point
where there is room and moves to free space on a leader line where there
is none. The second capture turns the leaders off, which leaves each
label the slots beside its point.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"point labels"}
{"do":"wait","contains":"implot point labels","settleMs":400}
{"do":"click","contains":"implot point labels"}
{"do":"wait","name":"Leader lines","settleMs":600}
{"do":"hover","x":40,"y":500,"comment":"the strip left of the plots: the wheel scrolls the gallery there and zooms no plot"}
{"do":"scroll","x":0,"y":-150,"settleMs":600}
{"do":"capture","text":"implot-point-labels-cars","sidecars":["tree"]}
{"do":"scroll","x":0,"y":-345,"settleMs":600}
{"do":"capture","text":"implot-point-labels-crowd"}
{"do":"scroll","x":0,"y":-345,"settleMs":600}
{"do":"capture","text":"implot-point-labels-line"}

{"do":"note","text":"--- without leaders: the slots beside each point only ---"}
{"do":"scroll","x":0,"y":345,"settleMs":600}
{"do":"scroll","x":0,"y":345,"settleMs":600}
{"do":"scroll","x":0,"y":150,"settleMs":600}
{"do":"click","name":"Leader lines","settleMs":400}
{"do":"scroll","x":0,"y":-150,"settleMs":600}
{"do":"scroll","x":0,"y":-345,"settleMs":600}
{"do":"capture","text":"implot-point-labels-crowd-beside"}
```
