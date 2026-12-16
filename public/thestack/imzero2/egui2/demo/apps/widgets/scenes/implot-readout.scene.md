---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1000x1100
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot hover readout — clear of the legend

Two plots with the legend pinned to the corner the hover readout stands in by
default. In the first the readout takes the bottom-left corner. In the second
the pointer is beside the legend, and the box of series values is drawn over
it.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"hover readout beside"}
{"do":"wait","contains":"implot hover readout","role":"button","settleMs":400}
{"do":"click","contains":"implot hover readout","role":"button","settleMs":1000}
{"do":"hover","x":400,"y":430}
{"do":"capture","text":"implot-readout-corner"}
{"do":"hover","x":800,"y":500}
{"do":"scroll","x":0,"y":-2000,"settleMs":600}
{"do":"hover","x":530,"y":560}
{"do":"capture","text":"implot-readout-box"}
```
