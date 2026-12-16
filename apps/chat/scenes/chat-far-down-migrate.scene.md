---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x1000
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-migrate.script.jsonl"
    BOXER_LLM_CONTEXT_TOKENS: "32000"
    BOXER_LLM_FAR_ENDPOINT: "https://far.invalid/v1"
    BOXER_LLM_FAR_MODEL: "big"
    BOXER_LLM_FAR_CONTEXT_TOKENS: "200000"
    BOXER_CHAT_FAR_DOWN: "migrate"
    BOXER_CHAT_DRAFT: "Which tables hold the orders?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the far lane goes down, and the conversation migrates by itself

ADR-0428 (proposed) §SD6 under *Migrate to near*, with the lanes of
[chat-migrate](./chat-migrate.scene.md): far is a host name that does not
resolve. After the third failure the service calls far down; the conversation
migrates and the message is answered on near with nothing clicked. The line
above it says the setting did it.

```jsonl trace
{"do":"note","text":"ADR-0428 §SD6: the setting migrates, nobody clicks"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Model:","role":"button","comment":"the bar's words open Settings"}
{"do":"click","name":"Far — big","role":"radio_button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft, to far"}
{"do":"wait","valueContains":"Not answered","role":"label","settleMs":1000}
{"do":"click","contains":"Retry","role":"button","comment":"the second failure"}
{"do":"wait","valueContains":"Not answered","role":"label","settleMs":1500}
{"do":"click","contains":"Retry","role":"button","comment":"the third; what follows is the harness"}
{"do":"wait","valueContains":"by your setting, since far was not answering","role":"label","settleMs":1000}
{"do":"wait","valueContains":"Three tables hold the orders","role":"label"}
{"do":"capture","text":"chat-far-down-migrate","sidecars":["tree"]}
```
