---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1100x1300
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Spectrum display axes — frequency, power and age

The gallery's spectrum display: a waterfall with a frequency axis in MHz below
it, the age of a row in seconds and the power in dB on its left, and a colour
scale on its right. Every tick lies inside its axis, and the labels of an axis
carry one unit.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"spectrumdisplay"}
{"do":"wait","contains":"spectrumdisplay","role":"button","settleMs":400}
{"do":"click","contains":"spectrumdisplay","role":"button","settleMs":1500}
{"do":"note","text":"the lower axes are below the edge: scroll with the pointer beside the display"}
{"do":"hover","x":899,"y":300}
{"do":"capture","text":"spectrumdisplay-axes-top"}
{"do":"scroll","x":0,"y":-2000,"settleMs":600}
{"do":"capture","text":"spectrumdisplay-axes"}
```
