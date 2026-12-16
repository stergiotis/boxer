---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1000x1100
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot axis units — hertz, seconds and percent

Two plots whose axes are told what their numbers are. The data is in hertz,
seconds and shares of one. The frequency axis reads in MHz, the logarithmic
time axis gives each label the prefix of its magnitude, and a function writes
the percentages. The hover readout and the values beside the line names follow
the axes.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"implot axis units"}
{"do":"wait","contains":"implot axis units","role":"button","settleMs":400}
{"do":"click","contains":"implot axis units","role":"button","settleMs":1000}
{"do":"hover","x":400,"y":430}
{"do":"capture","text":"implot-axis-units-linear"}
{"do":"hover","x":800,"y":500}
{"do":"scroll","x":0,"y":-2000,"settleMs":600}
{"do":"hover","x":300,"y":520}
{"do":"capture","text":"implot-axis-units-log"}
```
