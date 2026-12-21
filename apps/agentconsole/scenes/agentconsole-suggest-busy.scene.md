---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1400x900
  env:
    BOXER_AGENT_COORDINATORS: "agentconsole"
    BOXER_ATTENTION_OPEN_OWN: "false"
    BOXER_ATTENTION_AWAY_IDLE: "0"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — a task's suggestions are one item, and wait while the person is Busy

ADR-0431 §SD7 and §SD9, with ADR-0323 §SD6, on the headless host. A task in
suggest mode proposes two changes while the person is Busy. No card opens: a
suggestion runs inside the app and can be undone there. The control counts one
item. The Window menu opens its card, which holds both changes, each with its
own answer. Both change the note, and accepting both applies both.

```jsonl trace
{"do":"note","text":"ADR-0431 SD7, SD9: a task's suggestions are one item and wait while Busy"}
{"do":"click","name":"Open operations demo","role":"button","whenEnabled":true,"settleMs":1500}
{"do":"click","name":"Request grant","role":"button","settleMs":800}
{"do":"wait","contains":"Your turn","role":"button"}
{"do":"key","text":"F8","comment":"its card"}
{"do":"click","name":"Approve","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"click","name":"Call","role":"button","comment":"k1: get_state"}
{"do":"wait","valueContains":"k1 · get_state · completed","role":"label"}
{"do":"click","contains":"agent · act","role":"button","settleMs":500}
{"do":"click","name":"suggest","settleMs":500,"comment":"the person lowers the task to suggest"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","contains":"Nothing waits on you","role":"button"}
{"do":"click","contains":"Busy"}
{"do":"click","id":15197989850896659782,"comment":"the list's title-bar cross, by id, since every window has one"}
{"do":"wait","contains":"Busy · ","role":"button"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"set_note"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"text\": \"first\"}"}
{"do":"click","name":"Call","role":"button"}
{"do":"wait","valueContains":"k2 · set_note · proposed","role":"label"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{\"text\": \"second\"}"}
{"do":"click","name":"Call","role":"button"}
{"do":"wait","valueContains":"k3 · set_note · proposed","role":"label"}
{"do":"wait","name":"\ue3de Busy · \ue57e Your turn · 1","role":"button","comment":"one item, and the hand, not the warning sign: nothing critical waits"}
{"do":"capture","text":"agentconsole-suggest-busy"}
{"do":"click","contains":"proposals 2","role":"button","settleMs":500,"comment":"the demo's Window menu"}
{"do":"click","name":"Review 2 changes it suggests","role":"button","comment":"has no Accept of its own"}
{"do":"wait","contains":"Your turn","role":"window"}
{"do":"wait","valueContains":"suggests 2 changes in Operations demo","role":"label"}
{"do":"wait","name":"Accept","role":"button","nth":1,"comment":"each change has its answer"}
{"do":"capture","text":"agentconsole-suggest-busy-card"}
{"do":"click","name":"Accept","role":"button","nth":0,"whenEnabled":true}
{"do":"wait","valueContains":"Accepted and applied.","role":"label","nth":0,"comment":"the row stays, with its result"}
{"do":"wait","valueContains":"1 of 2 still to answer","role":"label"}
{"do":"capture","text":"agentconsole-suggest-busy-answered"}
{"do":"click","name":"Accept","role":"button","whenEnabled":true,"comment":"the second change of the same note, which the first moved"}
{"do":"wait","valueContains":"k3 · set_note · rendered","role":"label"}
{"do":"wait","contains":"Nothing waits on you","role":"button"}
{"do":"read","name":"Note","role":"multiline_text_input","pattern":"^(?P<both>second)$"}
```
