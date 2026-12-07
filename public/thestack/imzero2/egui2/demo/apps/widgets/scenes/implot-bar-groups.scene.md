---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1000
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot bar groups — grouped and stacked bars

The gallery's implot bar groups demo: side-by-side groups, a vertical
stack whose negative layer stacks below zero, and a horizontal stack on a
category axis. A legend click hides a stacked layer, and the layers above
it close the gap.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"bar groups"}
{"do":"wait","contains":"implot bar groups","settleMs":400}
{"do":"click","contains":"implot bar groups"}
{"do":"wait","name":"view source on GitHub","settleMs":600}
{"do":"capture","text":"implot-bar-groups","sidecars":["tree"]}

{"do":"note","text":"--- the two stacks, below the window's fold ---"}
{"do":"hover","name":"view source on GitHub","comment":"the gallery scrolls under the pointer; one scroll only, since a second would land on a plot and zoom it"}
{"do":"scroll","x":0,"y":-560,"settleMs":600}
{"do":"capture","text":"implot-bar-groups-stacked"}

{"do":"note","text":"--- a legend click hides a stacked layer; the layers above close the gap ---"}
{"do":"click","name":"done","pointer":true,"settleMs":400}
{"do":"capture","text":"implot-bar-groups-hidden"}
```
