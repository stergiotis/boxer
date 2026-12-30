---
type: reference
audience: contributor
status: draft
scene:
  launch: imztop
  matrix:
    sizes: [1400x1000, 900x700]
    themes: [light, dark]
  settleMs: 2500
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# imztop — the window, its tabs and its menus

The window at its own size and at the smallest one, in both themes. The vital
figures stay in the top row while the tabs change; the scene opens every tab a
machine always has figures for, and the process map. Then it freezes live data,
which turns the button into Go live and shows a badge with the time of the
sample, and lets it run again. The View menu
is captured open, with the smoothing steps greyed while smoothing is off. The
figures are those of the machine the scene runs on; process names are cut in the
narrow boxes of the process map.

```jsonl trace
{"do":"wait","contains":"CPU avg %","role":"button","nth":0}
{"do":"wait","valueContains":"sampled ","role":"label"}
{"do":"capture","text":"imztop-window","sidecars":["tree"]}
{"do":"click","name":"Memory","role":"button","settleMs":700}
{"do":"wait","valueContains":"file cache","role":"label"}
{"do":"capture","text":"imztop-memory","sidecars":["tree"]}
{"do":"click","name":"Disk","role":"button","settleMs":700}
{"do":"wait","value":"Space","role":"label"}
{"do":"capture","text":"imztop-disk","sidecars":["tree"]}
{"do":"click","name":"Topology","role":"button","settleMs":700}
{"do":"capture","text":"imztop-topology","sidecars":["tree"]}
{"do":"click","name":"Process map","role":"button","settleMs":700}
{"do":"wait","valueContains":"under their parents;","role":"label"}
{"do":"capture","text":"imztop-process-map","sidecars":["tree"]}
{"do":"click","name":"Freeze","role":"button"}
{"do":"wait","name":"Go live","role":"button"}
{"do":"capture","text":"imztop-frozen","sidecars":["tree"]}
{"do":"click","name":"Go live","role":"button"}
{"do":"wait","name":"Freeze","role":"button"}
{"do":"click","name":"View","role":"button","settleMs":500}
{"do":"wait","name":"Smooth the history plots","role":"check_box"}
{"do":"capture","text":"imztop-view-menu","sidecars":["tree"]}
```
