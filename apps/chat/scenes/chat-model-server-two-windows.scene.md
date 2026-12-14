---
type: reference
audience: contributor
status: draft
scene:
  launch: "subject_alias IN ('chat','launcher')"
  size: 1600x1000
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-model-server.script.jsonl"
    BOXER_LLM_STATES: "1"
    BOXER_CHAT_DRAFT: "Which tables hold the orders?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the Model server view counts another window's conversation

ADR-0420 §SD4 and §SD5 on the headless host, against the scripted model of
[chat-model-server](./chat-model-server.scene.md), on a lane set to one
state. The first chat window sends a turn. A second window, before its own
first message, already shows the first window's conversation in use on the
lane; once it has sent, two conversations want the one state and the lane's
row says one is short.

```jsonl trace
{"do":"note","text":"ADR-0420 §SD4: the lane's states as two windows of one host see them"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"the first window's turn"}
{"do":"wait","valueContains":"Three tables hold the orders","role":"label","settleMs":800}
{"do":"type","role":"text_input","nth":0,"text":"chat","settleMs":500,"comment":"the launcher's search field"}
{"do":"click","contains":"New window","role":"button","comment":"a second chat window"}
{"do":"wait","name":"View","role":"button","nth":1}
{"do":"click","pointer":true,"name":"View","role":"button","nth":1,"comment":"the second window's View menu"}
{"do":"click","pointer":true,"name":"Model server","role":"check_box"}
{"do":"wait","valueContains":"No model call yet","role":"label"}
{"do":"wait","valueContains":"In use now: 1 other conversation — 1 of 1","role":"label","comment":"asked of the model service before this window's first turn"}
{"do":"click","contains":"Send","role":"button","nth":1,"comment":"the second window's turn"}
{"do":"wait","valueContains":"In use now: this conversation, 1 other conversation — 2 of 1","role":"label"}
{"do":"wait","value":"1 state short","role":"label","comment":"the verdict beside the lane's name"}
{"do":"wait","valueContains":"What was read again shows from a conversation's second call.","role":"label","comment":"a first call and a title: nothing to tell yet"}
{"do":"capture","text":"chat-model-server-two-windows","sidecars":["tree"]}
```
