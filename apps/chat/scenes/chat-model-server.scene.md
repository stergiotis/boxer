---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-model-server.script.jsonl"
    BOXER_LLM_STATES: "2"
    BOXER_CHAT_DRAFT: "Which tables hold the orders?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the Model server view

ADR-0420 §SD5 on the headless host, against the scripted model in
[chat-model-server.script.jsonl](./chat-model-server.script.jsonl). Three
turns: the second reply says the server continued the conversation's state,
the third that it had given the state up, waited for a place and read the
prompt again. The Model server view then says how much was read again and
that the state was lost, describes the lane, and lists the one call that
cost, with the server's own words under it.

The first reply reports no usage, and the title call reads it as well, so
the view counts four calls.

```jsonl trace
{"do":"note","text":"ADR-0420 §SD5: what the model's server did for this conversation's calls"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"turn 1, the seeded draft"}
{"do":"wait","valueContains":"Three tables hold the orders","role":"label","settleMs":800}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Which of them is the largest?"}
{"do":"click","contains":"Send","role":"button","comment":"turn 2: the server continues the state"}
{"do":"wait","valueContains":"order_lines is the largest","role":"label","settleMs":800}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Is it still growing?"}
{"do":"click","contains":"Send","role":"button","comment":"turn 3: the server had given the state up"}
{"do":"wait","valueContains":"It grew by 2 million rows","role":"label","settleMs":800}
{"do":"click","name":"View","role":"button","comment":"the window's View menu"}
{"do":"click","pointer":true,"name":"Model server","role":"check_box"}
{"do":"read","valueContains":"read again (","role":"label","pattern":"(?P<calls>\\d+) model calls · .* prompt tokens · (?P<again>[0-9.]+)k read again"}
{"do":"expect","of":"calls","eq":4,"comment":"three turns and the title"}
{"do":"wait","valueContains":"State lost: 13.1k tokens in 1 call","role":"label"}
{"do":"wait","valueContains":"Request changed: none","role":"label"}
{"do":"wait","valueContains":"The server gave up another state for 1 call (9.2k tokens)","role":"label"}
{"do":"wait","valueContains":"Names: sent in X-Boxer-Session","role":"label"}
{"do":"wait","valueContains":"States: 2, set by BOXER_LLM_STATES","role":"label"}
{"do":"wait","valueContains":"In use now: this conversation — 1 of 2","role":"label","comment":"the service's count: no other conversation"}
{"do":"wait","valueContains":"13.1k read again, state lost","role":"label"}
{"do":"wait","valueContains":"server: read · place evict · gave up 9.2k · waited 2.6 s · prompt in after 14.1 s","role":"label"}
{"do":"capture","text":"chat-model-server","sidecars":["tree"]}
```
