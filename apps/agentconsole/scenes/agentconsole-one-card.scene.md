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

# agentconsole — two confirmations, one card

ADR-0431 §SD5, §SD6 and §SD8 on the headless host. Two consequential calls
wait. One card shows the older; the newer changes only the count. A double
press on *Confirm* decides the first alone, since the buttons are off for a
moment after the card changes. The card's cross means seen: the item stays in
the count, and F8 brings it back.

```jsonl trace
{"do":"note","text":"ADR-0431 SD5, SD6, SD8: one card, in order; it settles; the cross is seen"}
{"do":"click","name":"Open operations demo","role":"button","whenEnabled":true,"settleMs":1500}
{"do":"click","name":"Request grant","role":"button","settleMs":800}
{"do":"wait","contains":"Your turn","role":"button"}
{"do":"key","text":"F8","comment":"its card"}
{"do":"click","name":"Approve","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"grant task-","role":"label"}
{"do":"click","name":"Call","role":"button","comment":"k1: get_state"}
{"do":"wait","valueContains":"k1 · get_state · completed","role":"label"}
{"do":"focus","name":"Operation","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Operation","role":"text_input","text":"copy_note"}
{"do":"focus","name":"Arguments","role":"multiline_text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","name":"Arguments","role":"multiline_text_input","text":"{}"}
{"do":"click","name":"Call","role":"button","comment":"k2: a copy to the clipboard writes outside the app"}
{"do":"wait","contains":"Your turn — critical","role":"window","comment":"opens by itself"}
{"do":"click","name":"Call","role":"button","comment":"k3"}
{"do":"wait","contains":"critical · 1 of 2","role":"window","comment":"the second changes the count, not the card"}
{"do":"capture","text":"agentconsole-one-card"}
{"do":"click","x":45,"y":685,"settleMs":60,"comment":"Confirm k2, by position: the second press lands where the first did"}
{"do":"click","x":45,"y":685,"settleMs":700,"comment":"a double press: k3 took the card, and its buttons are off"}
{"do":"wait","valueContains":"k2 · copy_note · rendered","role":"label"}
{"do":"wait","value":"k3  copy_note: proposed","role":"label","comment":"the Result pane shows the newest call"}
{"do":"wait","contains":"Your turn — critical","role":"window","comment":"k3 would have opened by itself, so it is shown next"}
{"do":"capture","text":"agentconsole-one-card-next"}
{"do":"click","id":5293837280446062759,"settleMs":600,"comment":"the card's cross: seen"}
{"do":"wait","contains":"Your turn · 1","role":"button","comment":"still counted"}
{"do":"key","text":"F8","comment":"the person asks for it again"}
{"do":"click","name":"Confirm","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"k3 · copy_note · rendered","role":"label"}
```
