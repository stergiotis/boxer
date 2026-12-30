---
type: reference
audience: contributor
status: draft
scene:
  launch: "subject_alias IN ('logdemo','logviewer')"
  requires: [clickhouse]
  stepSettleMs: 400
  env: {BOXER_LOG_FACTS: "1", BOXER_LOGVIEWER_REFRESH: "1s"}
  matrix:
    sizes: [1400x1000, 900x700]
  layoutExceptions:
    - invariant: clipped
      role: button
      contains: ": "
      reason: a message longer than its column, which only messages with a colon are here; the hover and the pane under the table have it in full
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# logviewer — finding the line that explains a fault

The log emitter writes lines of several levels, and the log viewer reads them
back from ClickHouse. The scene opens a failed request, reads its error and one
of its fields in the pane under the table, narrows the table to the app that
wrote it, shows the menu, filters until nothing matches, clears the filters from
the empty table, and ends on the viewer's own help. The host writes warnings and
above under the scene runner, so the table has no quieter lines.

```jsonl trace
{"do":"wait","name":"Burst (one of each)","role":"button","settleMs":800}
{"do":"click","name":"Burst (one of each)","role":"button"}
{"do":"click","name":"Burst (one of each)","role":"button"}
{"do":"click","name":"Spread (one each)","role":"button"}
{"do":"click","name":"Close window","role":"button","nth":1}
{"do":"wait","contains":"GET /api/v1/health","role":"button","timeoutMs":30000,"comment":"the bridge writes in batches"}
{"do":"wait","name":"spread: error","role":"button","timeoutMs":30000}
{"do":"read","valueContains":" shown, read ","role":"label","pattern":"^(?P<all>\\d+) lines shown"}
{"do":"expect","of":"all","min":6}
{"do":"capture","text":"logviewer","sidecars":["svg","tree"]}

{"do":"note","text":"--- the failed request in full ---"}
{"do":"click","contains":"GET /api/v1/health","role":"button","nth":0,"settleMs":800}
{"do":"wait","value":"upstream failed: connection refused","role":"label"}
{"do":"wait","value":"Written by","role":"label"}
{"do":"capture","text":"logviewer-line","sidecars":["svg","tree"]}

{"do":"note","text":"--- only the app that wrote it: the host's own lines go ---"}
{"do":"click","name":"Only this app","role":"button","settleMs":800}
{"do":"read","role":"text_input","name":"App","pattern":"(?P<app>\\S+)"}
{"do":"expect","of":"app","is":"/logdemo$"}
{"do":"click","name":"Close Selected line","role":"button"}
{"do":"click","name":"List","role":"button"}
{"do":"wait","name":"Show only warnings and errors","role":"check_box"}
{"do":"capture","text":"logviewer-menu","sidecars":["svg","tree"]}
{"do":"key","text":"Escape"}

{"do":"note","text":"--- a filter nothing matches, and the way back ---"}
{"do":"type","name":"Message","role":"text_input","text":"^nothing$","settleMs":1200}
{"do":"wait","value":"No line matches the filters.","role":"label"}
{"do":"capture","text":"logviewer-none","sidecars":["svg","tree"]}
{"do":"click","name":"Clear filters","role":"button","nth":1,"settleMs":1500}
{"do":"wait","contains":"GET /api/v1/health","role":"button","nth":0}

{"do":"note","text":"--- F1 opens the viewer's own help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","valueContains":"Reading the log","role":"label","nth":0}
```
