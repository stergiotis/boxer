---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-queue-quick-reply.script.jsonl"
    BOXER_CHAT_QUESTIONS: "true"
    BOXER_CHAT_DRAFT: "Draw the wind above 15 m/s."
    BOXER_ATTENTION_AWAY_IDLE: "3s"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — a question asked of someone who walked away

ADR-0431 §SD1 and §SD2 on the headless host, with the idle interval at three
seconds. The chat keeps the focus while the person is away, and its question
waits in the queue all the same. When they are back in the window, the control
says that the question is there, and no card covers its form.

```jsonl trace
{"do":"note","text":"ADR-0431 SD1, SD2: a question waits in the queue, whoever has the focus"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft"}
{"do":"wait","valueContains":"Threshold on which speed?","role":"label"}
{"do":"hover","x":1000,"y":600,"comment":"they are here: a slow start alone can outlast the idle interval"}
{"do":"wait","contains":"Your turn · 1, in this window","role":"button","comment":"they are here, in that window"}
{"do":"sleep","settleMs":4000,"comment":"nobody there"}
{"do":"wait","contains":"Away · \ue57e Your turn · 1","role":"button"}
{"do":"capture","text":"chat-walkaway-question-away"}
{"do":"hover","x":1100,"y":700,"comment":"input: back"}
{"do":"read","contains":"in this window","role":"button","on":"name","pattern":"^(?P<here>\\S+ Your turn · 1, in this window)$"}
{"do":"capture","text":"chat-walkaway-question"}
```
