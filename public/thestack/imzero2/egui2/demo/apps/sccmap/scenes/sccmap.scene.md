---
type: reference
audience: contributor
status: draft
scene:
  launch: sccmap
  matrix: {themes: [dark, light], sizes: [1400x900, 900x600]}
  layoutExceptions:
    - invariant: clipped
      role: label
      reason: a cell cuts a name longer than itself; the hover has it in full
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# sccmap — where a repository's code is

Scans the repository the host runs in, which is this one, and goes through what
the window answers: the map, the largest files beside it, one file's counts,
the languages, and how the measures spread. It then goes into a folder on the
map from a file and colours by another measure, and checks that the list
follows the map and that the folder stays.

```jsonl trace
{"do":"wait","valueContains":" lines of code · ","role":"label","settleMs":800,"comment":"the status row counts the scan"}
{"do":"hover","x":5,"y":5,"settleMs":300}
{"do":"capture","text":"sccmap-open","sidecars":["svg","tree"]}
{"do":"note","text":"--- a file of the list: what was counted in it ---"}
{"do":"click","contains":"interpreter.rs","role":"button","nth":0,"settleMs":600}
{"do":"wait","value":"Selected file","role":"label"}
{"do":"capture","text":"sccmap-file","sidecars":["svg","tree"]}
{"do":"click","name":"Show its folder on the map","role":"button","settleMs":900}
{"do":"hover","x":5,"y":5,"settleMs":300}
{"do":"capture","text":"sccmap-folder","sidecars":["svg","tree"]}
{"do":"click","name":"Languages","role":"button","settleMs":600}
{"do":"wait","name":"Rust","role":"button","nth":0,"comment":"a cell of the table"}
{"do":"capture","text":"sccmap-languages","sidecars":["svg","tree"]}
{"do":"click","name":"Spread","role":"button","settleMs":600}
{"do":"wait","valueContains":"Half of ","role":"label","nth":0}
{"do":"capture","text":"sccmap-spread","sidecars":["svg","tree"]}
{"do":"click","name":"View","role":"button","settleMs":500}
{"do":"capture","text":"sccmap-menu","sidecars":["svg","tree"]}
{"do":"key","text":"Escape","settleMs":400}
{"do":"note","text":"--- another measure keeps the folder ---"}
{"do":"click","role":"combo_box","nth":1,"settleMs":500}
{"do":"click","name":"Complexity","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":400}
{"do":"wait","contains":"imzero2","role":"button","nth":0,"comment":"the bar above the map still has the folder"}
{"do":"capture","text":"sccmap-complexity","sidecars":["svg","tree"]}
```
