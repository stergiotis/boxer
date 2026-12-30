---
type: reference
audience: contributor
status: draft
scene:
  launch: watchbill
  size: 1400x900
  requires: [clickhouse, durable-host]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# watchbill — Auto-refresh turns off

The management window's Auto-refresh check box, on at start, turned off by
a click: the two captures show it checked, then not. The tree does not
carry a check box's state, so the captures are the evidence; the scene
fails only if the box is gone. The box once wrote its value into a
variable that did not outlive the frame, and stayed checked.

Before the click the scene waits for the first list to land and reads the
status row at the foot, asserting that the counts it carries are numbers and
that the shown rows do not exceed the held ones. After it, the List menu
filters to what went wrong and clears the filters again, and F1 opens the
window's own help.

```jsonl trace
{"do":"wait","name":"Auto-refresh","role":"check_box"}
{"do":"read","valueContains":"shown, read","role":"label","pattern":"(?P<shown>\\d+) of (?P<held>\\d+) jobs? shown","settleMs":6000}
{"do":"expect","of":"shown","min":0}
{"do":"expect","of":"held","minus":"shown","min":0,"comment":"the filter shows a subset of the held rows"}
{"do":"capture","text":"watchbill-auto-refresh-on","sidecars":["tree"]}
{"do":"click","name":"Auto-refresh","role":"check_box"}
{"do":"capture","text":"watchbill-auto-refresh-off","settleMs":800}

{"do":"note","text":"--- one gesture filters to the jobs that failed, one clears ---"}
{"do":"click","name":"List","role":"button","pointer":true,"settleMs":400}
{"do":"click","name":"Show only what went wrong","role":"check_box","pointer":true,"settleMs":1500}
{"do":"key","text":"Escape","settleMs":300}
{"do":"read","valueContains":"shown, read","role":"label","pattern":"(?P<wrong>\\d+) of (?P<read>\\d+) jobs? shown"}
{"do":"expect","of":"held","minus":"wrong","min":0}
{"do":"capture","text":"watchbill-went-wrong","sidecars":["tree"]}
{"do":"click","name":"Clear filters","role":"button","whenEnabled":true,"settleMs":800}

{"do":"note","text":"--- F1 over the window opens the window's help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"The Watchbill window","role":"label","comment":"the reader shows the overview, not the index"}
{"do":"capture","text":"watchbill-help"}
```
