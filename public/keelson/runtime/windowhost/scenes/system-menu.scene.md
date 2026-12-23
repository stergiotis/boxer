---
type: reference
audience: contributor
status: draft
scene:
  launch: capinspector
  size: 900x700
  stepSettleMs: 350
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# system menu

The desktop at its smallest width. Its bottom row holds the warnings alone;
how the runtime stands is in the System menu (ADR-0435 (proposed)), and so is
the switch that adds the frame times to that row.

```jsonl trace
{"do":"wait","name":"System","role":"button","settleMs":1500}
{"do":"capture","text":"desktop-900","sidecars":["tree"]}
{"do":"click","name":"System","role":"button","settleMs":400}
{"do":"wait","contains":"Facts: ","role":"button"}
{"do":"wait","contains":"App state: ","role":"button"}
{"do":"capture","text":"system-menu"}
{"do":"click","name":"Show frame times","role":"check_box"}
{"do":"key","text":"Escape"}
{"do":"wait","valueContains":"vsync","role":"label"}
{"do":"capture","text":"frame-times"}
```
