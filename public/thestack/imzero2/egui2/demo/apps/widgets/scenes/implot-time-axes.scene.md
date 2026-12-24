---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1000x1100
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot time axes — a row of dates under the times

The gallery's implot M3 demo: two linked plots over 48 hours. The labels
under the ticks leave out the date, and a row below them names it once, under
the first tick of each day. The later captures zoom in under the pointer: the
steps go down to minutes, seconds and thousandths of a second, and the row
keeps saying which day it is.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"implot M3"}
{"do":"wait","contains":"implot M3","settleMs":400}
{"do":"click","contains":"implot M3"}
{"do":"wait","valueContains":"Last range gesture","settleMs":800}
{"do":"capture","text":"implot-time-axes-days"}
{"do":"hover","x":400,"y":463}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"capture","text":"implot-time-axes-zoom-1"}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"capture","text":"implot-time-axes-zoom-2"}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"scroll","x":0,"y":400,"settleMs":120}
{"do":"capture","text":"implot-time-axes-zoom-3"}
```
