---
type: reference
audience: contributor
status: draft
scene:
  launch: agentconsole
  size: 1440x900
  env:
    BOXER_AGENT_COORDINATORS: "agentconsole"
    BOXER_ATTENTION_OPEN_OWN: "false"
    BOXER_ATTENTION_AWAY_IDLE: "0"
    BOXER_ATTENTION_ESCALATE: "5s"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# agentconsole — the card's cross, Later and Bring back

ADR-0431 §SD8 on the headless host, with the escalation interval at five
seconds. The person closes the card by its cross. Past the interval the item is
in the list, marked seen and counted; the capture shows that no card opened.
*Later* takes it out of the count, *Bring back* returns it.

```jsonl trace
{"do":"note","text":"ADR-0431 SD8: a card closed by its cross does not open by itself again"}
{"do":"click","name":"Open operations demo","role":"button","whenEnabled":true,"settleMs":1500}
{"do":"click","name":"Request grant","role":"button","settleMs":800}
{"do":"wait","contains":"Your turn","role":"button"}
{"do":"key","text":"F8","comment":"its card"}
{"do":"wait","name":"Approve","role":"button"}
{"do":"sleep","settleMs":700,"comment":"the card settles"}
{"do":"click","id":5293837280446062759,"settleMs":600,"comment":"seen"}
{"do":"sleep","settleMs":6500,"comment":"past the escalation interval"}
{"do":"wait","contains":"Your turn · 1","role":"button","comment":"still counted"}
{"do":"click","contains":"Your turn · 1","role":"button","comment":"the list"}
{"do":"wait","value":"seen","role":"label"}
{"do":"capture","text":"agentconsole-seen"}
{"do":"click","name":"Later","role":"button","settleMs":500}
{"do":"wait","value":"for later","role":"label"}
{"do":"wait","contains":"Nothing waits on you","role":"button","comment":"out of the count"}
{"do":"click","name":"Bring back","role":"button"}
{"do":"wait","contains":"Your turn · 1","role":"button"}
```
