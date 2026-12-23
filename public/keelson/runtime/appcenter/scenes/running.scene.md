---
type: reference
audience: contributor
status: draft
scene:
  launch: "subject_alias IN ('appcenter','play')"
  size: 1600x1000
  env:
    BOXER_PLAY_AUTORUN: "1"
  requires: [clickhouse]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# appcenter — the Running tab

ADR-0348's Running tab, which the app center opens on: every open window
of the host, its frame time against the render loop, and the tasks it owns.
play opens beside it on a query that takes about forty seconds, so the tab
lists play's window with its query run among its tasks. The scene filters by
the task's title, which leaves play's window alone, so the task is
attributed to play's row; the app column is read rather than the task's, so
column widths a person stored cannot move the anchor off screen. Before
that it measures CPU (ADR-0351): five seconds of sampling, split by the
window each goroutine works for, summed in a line under the window count.
Then it closes what the filter shows: Close all asks first, naming the
window, and the tab lists the app center alone. Explore, last, opens play
on the measurement's profile, which the closed window's samples are still
part of.

```sql
SELECT number FROM numbers(80) WHERE sleepEachRow(0.5) = 0 SETTINGS max_block_size = 1
```

```jsonl trace
{"do":"read","valueContains":"windows shown","role":"label","pattern":"^\\d+ of (?P<windows>\\d+) windows shown","settleMs":2500}
{"do":"expect","of":"windows","min":2}
{"do":"wait","value":"Select a window or a service in the lists to see what it is doing, and to pause, stop or close it.","role":"label"}
{"do":"capture","text":"appcenter-running","settleMs":500,"sidecars":["svg","tree"]}
{"do":"click","name":"Measure CPU","role":"button"}
{"do":"read","valueContains":"CPU over","role":"label","pattern":"^CPU over (?P<secs>\\d+) s, ended [\\d:]+: (?P<all>[\\d.]+)% of one core in all","timeoutMs":15000,"comment":"five seconds of sampling"}
{"do":"expect","of":"secs","min":4,"max":6}
{"do":"capture","text":"appcenter-running-cpu","settleMs":500}
{"do":"type","name":"Filter what is running","text":"run.the query","comment":"by a task's title, one pattern an expression"}
{"do":"read","valueContains":"shown, read","role":"label","pattern":"^(?P<shown>1) of \\d+ windows shown","comment":"one window owns the query run"}
{"do":"click","name":"SQL playground","role":"button","comment":"the row, by its app column"}
{"do":"read","valueContains":"run the query, for","role":"label","pattern":"^(?P<task>run the query), for \\d+ s$","comment":"the pane lists what the window has under way"}
{"do":"capture","text":"appcenter-running-selected","settleMs":500,"sidecars":["svg","tree"]}
{"do":"click","name":"Close window…","role":"button"}
{"do":"wait","value":"Close 1 window?","role":"label"}
{"do":"capture","text":"appcenter-running-close","settleMs":500}
{"do":"click","name":"Close 1 window","role":"button"}
{"do":"read","valueContains":"shown, read","role":"label","pattern":"^(?P<left>0) of 1 window shown","comment":"play's window went through its closing edge"}
{"do":"wait","value":"This window has closed.","role":"label"}
{"do":"capture","text":"appcenter-running-closed","settleMs":500}
{"do":"click","name":"Open CPU profile in play","role":"button"}
{"do":"read","valueContains":"shown, read","role":"label","pattern":"^\\d+ of (?P<total>2) windows shown","comment":"play opened on the profile"}
{"do":"capture","text":"appcenter-running-explore","settleMs":4000}
```
