---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1440x900
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — no grant yet, and the help

The console as it opens, before anything is asked of the host: it says what
it is for and the three steps to a first call, offers the operations demo as
the window to start with, and says beside the greyed *Request grant* what is
missing. The status row reads `no grant`. The scene asserts that state,
captures it, and ends with F1 on the console's own help. The grant
and call paths are the other console scenes, which need ClickHouse and a
test grant.

```jsonl trace
{"do":"note","text":"--- the console before a grant ---"}
{"do":"wait","name":"Open operations demo","role":"button","settleMs":1000}
{"do":"wait","value":"Open a window first, or give the key of one that is open.","role":"label","comment":"why a grant cannot be asked for, beside its button"}
{"do":"read","value":"no grant","role":"label","pattern":"^(?P<grant>.*)$","comment":"the status row's chip"}
{"do":"expect","of":"grant","is":"no grant"}
{"do":"capture","text":"agentconsole-no-grant"}

{"do":"note","text":"--- F1 opens the console's help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"The agent console","role":"label","comment":"the reader shows the console's overview"}
{"do":"capture","text":"agentconsole-no-grant-help"}
```
