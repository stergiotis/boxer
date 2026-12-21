---
type: reference
audience: contributor
status: draft
scene:
  launch: imzrt
  size: 1400x900
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# imzrt — history over the time of day

A history plot after a few samples, with the pointer on it. The axis reads in
local time with the date in a row below, and the readout names the instant.

```jsonl trace
{"do":"wait","name":"Freeze","role":"button"}
{"do":"sleep","settleMs":6000}
{"do":"hover","x":400,"y":473}
{"do":"capture","text":"imzrt-history"}
```
