---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-away.script.jsonl"
    BOXER_CHAT_DRAFT: "Draw the wind above 15 m/s."
    BOXER_ATTENTION_AWAY_IDLE: "2s"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — a watched turn that ends while the person is away from a focused chat

ADR-0431 §SD3 on the headless host, with the idle interval at two seconds.
The chat has the focus and nobody is there when the watched turn ends. The away
log says so on return; the highlight itself goes, since the window is in front
of the person again.

```jsonl trace
{"do":"note","text":"ADR-0431 SD3: the host, not the window, says whether a turn's end was seen"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft"}
{"do":"click","name":"Conversation","role":"button"}
{"do":"click","pointer":true,"name":"\ue0d0 Watch","role":"check_box"}
{"do":"key","text":"Escape"}
{"do":"sleep","settleMs":8000,"comment":"away, and the turn ends"}
{"do":"wait","contains":"Away · ","role":"button"}
{"do":"hover","x":1100,"y":700,"comment":"input: back"}
{"do":"wait","contains":"While you were away","role":"window"}
{"do":"wait","valueContains":"the turn ended","role":"label"}
{"do":"read","contains":"Nothing waits on you","role":"button","on":"name","pattern":"^(?P<cleared>\\S+ Nothing waits on you)$","comment":"no star: seen"}
{"do":"capture","text":"chat-walkaway-watch"}
```
