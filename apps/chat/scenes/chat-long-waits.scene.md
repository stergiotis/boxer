---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_AGENT_COORDINATORS: "chat"
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-long-waits.script.jsonl"
    BOXER_CHAT_DRAFT: "Which windows are open?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — a long wait says what it was, and a loop is named

Against the scripted model in
[chat-long-waits.script.jsonl](./chat-long-waits.script.jsonl). In the first
turn the model makes the same call three times and gets the same answer each
time, which the third step's line says. The call after it takes eleven
seconds, most of them the server reading, at 3.5 times the conversation's
usual time per token: the line under the answer says both. In the second turn
the model's reasoning repeats one sentence, and the waiting line says so
while it runs.

```jsonl trace
{"do":"note","text":"chat: what a long wait went to, and a model going in circles"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"turn 1, the seeded draft"}
{"do":"wait","contains":"same call and answer 3 times, may be going in circles","role":"button"}
{"do":"capture","text":"chat-long-waits-running","sidecars":["tree"]}
{"do":"wait","valueContains":"One window is open","role":"label","settleMs":800}
{"do":"wait","valueContains":"s · mostly reading · slow for its size","role":"label"}
{"do":"capture","text":"chat-long-waits-answer","sidecars":["tree"]}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Anything else?"}
{"do":"click","contains":"Send","role":"button","comment":"turn 2: the reasoning repeats itself"}
{"do":"wait","valueContains":"repeating itself, may be going in circles","role":"label"}
{"do":"capture","text":"chat-long-waits-circles","sidecars":["tree"]}
{"do":"wait","valueContains":"Nothing else is open.","role":"label","settleMs":800}
```
