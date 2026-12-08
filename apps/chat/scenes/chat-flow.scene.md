---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-flow.script.jsonl"
    BOXER_CHAT_SUBRUNS: "true"
    BOXER_CHAT_ADVANCED: "true"
    BOXER_CHAT_DRAFT: "Survey the notes and have the totals checked."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the flow of a turn in the Analytics panel

ADR-0412 §SD11 on the headless host, against the scripted model in
[chat-flow.script.jsonl](./chat-flow.script.jsonl). One turn starts a
working sub-run and then a verifying one, each of which answers within the
call's wait. The Analytics panel's Flow section then draws a row for the
conversation and one per sub-run, with a bar per model call and per round
of tools, and names each sub-run with how it ended under the picture.

The scripted model answers a sub-run from the script's first line, so each
sub-run's first two calls ask for a tool it does not have; the picture
shows them as its tool bars.

```jsonl trace
{"do":"note","text":"ADR-0412 §SD11: who worked when, from the journals"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft"}
{"do":"wait","valueContains":"the check found that they add up","role":"label","settleMs":1000}
{"do":"click","name":"View","role":"button","comment":"the window's View menu"}
{"do":"click","pointer":true,"name":"Analytics","role":"check_box"}
{"do":"wait","valueContains":"2 sub-runs: 1 work, 1 verify","role":"label","settleMs":800,"comment":"the count line"}
{"do":"wait","valueContains":"#1 work · survey the notes · answered","role":"label"}
{"do":"wait","valueContains":"#2 verify · check the totals · answered","role":"label"}
{"do":"wait","valueContains":"Hover a bar for its numbers","role":"label"}
{"do":"capture","text":"chat-flow","sidecars":["tree"]}
{"do":"click","name":"All","role":"button","comment":"the whole conversation, on the clock"}
{"do":"wait","valueContains":"2 sub-runs: 1 work, 1 verify","role":"label","settleMs":800}
{"do":"capture","text":"chat-flow-all"}
```
