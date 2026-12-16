---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1100x1300
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Colour scale ticks — one notation for every ticker

The gallery's colour scale demo, with each of its three tick searches on a log
range and on a linear one. The searches place their ticks differently; the
labels are written in one way, with thousands as "k" from five digits on, and
no tick stands outside the range.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"colorscale legend"}
{"do":"wait","contains":"colorscale legend","role":"button","settleMs":400}
{"do":"click","contains":"colorscale legend","role":"button","settleMs":1200}
{"do":"capture","text":"colorscale-ticks-log-talbot"}
{"do":"click","name":"Heckbert","role":"button","settleMs":600}
{"do":"capture","text":"colorscale-ticks-log-heckbert"}
{"do":"click","contains":"Log scale","role":"check_box","settleMs":600}
{"do":"capture","text":"colorscale-ticks-linear-heckbert"}
{"do":"click","name":"Nelder","role":"button","settleMs":600}
{"do":"capture","text":"colorscale-ticks-linear-nelder"}
{"do":"click","contains":"Talbot","role":"button","settleMs":600}
{"do":"capture","text":"colorscale-ticks-linear-talbot"}
```
