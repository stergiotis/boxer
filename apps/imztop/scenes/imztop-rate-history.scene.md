---
type: reference
audience: contributor
status: draft
scene:
  launch: imztop
  size: 1400x900
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# imztop — the axis of a rate

The network panel's history plot after a few samples. Its vertical axis starts
at zero and ends on a labelled tick above the highest rate, so the top of the
plot can be read. The rates are those of the machine the scene runs on.

```jsonl trace
{"do":"wait","name":"Network","role":"button"}
{"do":"sleep","settleMs":6000}
{"do":"hover","x":700,"y":320}
{"do":"scroll","x":0,"y":-2000,"settleMs":800}
{"do":"capture","text":"imztop-rate-history"}
```
