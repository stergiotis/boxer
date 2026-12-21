---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1000x1100
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot log axes — powers of ten, then 2 and 5, then linear ticks

The log plot of the gallery's implot M3 demo. At first its vertical axis is
labelled at powers of ten. Zooming in under the pointer adds labels at 2 and 5
once the view might hold a single power of ten, and a view narrower than a
decade has the even ticks of a linear axis, drawn at their places on the log
scale. Zoomed far out, powers of ten are left out and every second, third or
sixth keeps its label.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"implot M3"}
{"do":"wait","contains":"implot M3","settleMs":400}
{"do":"click","contains":"implot M3"}
{"do":"wait","valueContains":"Last range gesture","settleMs":800}
{"do":"note","text":"the log plot is below the edge: scroll with the pointer beside the plots"}
{"do":"hover","x":800,"y":523}
{"do":"scroll","x":0,"y":-2000,"settleMs":600}
{"do":"hover","x":400,"y":523}
{"do":"capture","text":"implot-log-axes-decades"}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"capture","text":"implot-log-axes-in-1"}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"capture","text":"implot-log-axes-in-2"}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"capture","text":"implot-log-axes-in-3"}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"capture","text":"implot-log-axes-out-1"}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"scroll","x":0,"y":-400,"settleMs":120}
{"do":"capture","text":"implot-log-axes-out-2"}
```
