---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1000
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot tick labels, turned — names that two lanes do not hold

The gallery's turned tick labels demo: two bar charts with more category
names than two lanes of level text hold. Twenty-six are slanted, each
ending at its tick; thirty-six stand on ticks too close for a slant and
are turned a quarter, the longer ones cut to the depth the band may take.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"labels, turned"}
{"do":"wait","contains":"implot tick labels, turned","settleMs":400}
{"do":"click","contains":"implot tick labels, turned"}
{"do":"wait","name":"view source on GitHub","settleMs":600}
{"do":"capture","text":"implot-tick-labels-slanted","sidecars":["svg","tree"]}

{"do":"note","text":"--- the quarter turn, below the window's fold ---"}
{"do":"hover","x":40,"y":523,"comment":"the gallery scrolls under the pointer; its left margin is no plot, so a scroll there does not zoom one"}
{"do":"scroll","x":0,"y":-300,"settleMs":600}
{"do":"capture","text":"implot-tick-labels-quarter","sidecars":["svg"]}
```
