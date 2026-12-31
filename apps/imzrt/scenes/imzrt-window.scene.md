---
type: reference
audience: contributor
status: draft
scene:
  launch: imzrt
  matrix:
    sizes: [1400x1000, 900x700]
    themes: [light, dark]
  settleMs: 2500
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# imzrt — the window, its tabs and its menus

The window at its own size and at the smallest one, in both themes. The scene
opens every tab, captures the heap, which gives its row a figure and makes its
Open in play available, and then sets the interval to two seconds from the Time
menu and reads it back from the status row. The figures are those of the process
the scene runs in.

```jsonl trace
{"do":"wait","valueContains":" · every ","role":"label"}
{"do":"sleep","settleMs":1500}
{"do":"capture","text":"imzrt-window","sidecars":["tree"]}
{"do":"click","name":"Garbage collection","role":"button","settleMs":700}
{"do":"capture","text":"imzrt-gc","sidecars":["tree"]}
{"do":"click","name":"Scheduler","role":"button","settleMs":700}
{"do":"capture","text":"imzrt-scheduler","sidecars":["tree"]}
{"do":"click","name":"Profiles","role":"button","settleMs":700}
{"do":"click","name":"Capture heap","role":"button"}
{"do":"wait","valueContains":"rows as pprof_heap","role":"label"}
{"do":"capture","text":"imzrt-profiles","sidecars":["tree"]}
{"do":"click","name":"Time","role":"button","settleMs":500}
{"do":"wait","name":"Measure every 2 s","role":"radio_button"}
{"do":"capture","text":"imzrt-time-menu","sidecars":["tree"]}
{"do":"click","name":"Measure every 2 s","role":"radio_button"}
{"do":"wait","valueContains":" · every 2s · ","role":"label"}
```
