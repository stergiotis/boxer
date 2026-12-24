---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1440x900
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — a pixel capture of one granted window

ADR-0281 on the headless host. The console opens the operations demo, takes
a test grant over it and asks for a PNG capture. The host records the next
frame's stream, replays only the demo window's span into a capture context
and rasterizes it: the PNG shows the demo window and nothing of the console
or the shell.

```jsonl trace
{"do":"click","name":"Open a window","role":"button","whenEnabled":true,"settleMs":2500,"comment":"the operations demo is the app chosen at first; a window's first frame reports its controls disabled"}
{"do":"read","valueContains":"opened window","role":"label","pattern":"opened window (?P<ops>\\d+)"}
{"do":"click","name":"Request grant","role":"button"}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"click","name":"Task","role":"button","settleMs":400,"comment":"the window's Task menu"}
{"do":"click","name":"Capture the window as PNG","role":"button"}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the popup open"}
{"do":"wait","valueContains":"capture png · completed","role":"label","settleMs":1500}
{"do":"capture","text":"agentconsole-png","settleMs":500}
```
