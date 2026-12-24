---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1440x900
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENT_COORDINATORS: agentconsole
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — an operation picked from the list

The console's first task without typing a name. Once there is a grant, the
operations the window offers are listed; picking `set_level` fills in the
operation and a blank value for the argument it requires, and says what that
argument is. The call goes out with the value given, and its outcome, the
log and the demo's own level agree. Picking the older call in the log brings
its result back.

```jsonl trace
{"do":"click","name":"Open operations demo","role":"button","whenEnabled":true,"settleMs":1500}
{"do":"click","name":"Request grant","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"click","name":"Call","role":"button","whenEnabled":true,"comment":"k1: get_state, the operation the form starts with"}
{"do":"wait","valueContains":"k1 · get_state · completed","role":"label"}
{"do":"click","name":"set_level","role":"button","settleMs":600,"comment":"its row in the Operations list"}
{"do":"wait","value":"set_level","role":"text_input"}
{"do":"wait","valueContains":"level · number","role":"label","comment":"what the argument is"}
{"do":"read","name":"Arguments","role":"multiline_text_input","pattern":"\"level\": (?P<blank>\\d+)","comment":"the argument it requires, blank"}
{"do":"expect","of":"blank","eq":0}
{"do":"capture","text":"agentconsole-pick","sidecars":["svg","tree"]}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"level\":72}"}
{"do":"click","name":"Call","role":"button","comment":"k2"}
{"do":"wait","valueContains":"k2 · set_level · rendered","role":"label"}
{"do":"read","valueContains":"level 72.0","role":"label","pattern":"level (?P<level>[\\d.]+)"}
{"do":"expect","of":"level","eq":72}
{"do":"click","name":"k1","role":"button","settleMs":400,"comment":"the older call, in the log"}
{"do":"wait","value":"k1  get_state: completed","role":"label"}
{"do":"wait","valueContains":"\"level\": 50","role":"label","comment":"what it returned then"}
{"do":"capture","text":"agentconsole-pick-result","sidecars":["svg","tree"]}
```
