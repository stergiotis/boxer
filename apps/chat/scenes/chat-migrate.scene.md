---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-migrate.script.jsonl"
    BOXER_LLM_CONTEXT_TOKENS: "32000"
    BOXER_LLM_FAR_ENDPOINT: "https://far.invalid/v1"
    BOXER_LLM_FAR_MODEL: "big"
    BOXER_LLM_FAR_CONTEXT_TOKENS: "200000"
    BOXER_CHAT_DRAFT: "Which tables hold the orders?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — migrating a conversation to the near lane

ADR-0428 (proposed) §SD3, §SD4 and §SD7 on the headless host. The near lane
is the scripted model in
[chat-migrate.script.jsonl](./chat-migrate.script.jsonl); the far lane is a
host name that does not resolve, so a turn there fails as it does in an
outage.

- The person picks the far lane in Settings and sends. The turn is not
  answered. The bar says the conversation's tier.
- Migrate to near, in the Conversation menu, opens the panel: from where to
  where, what near may receive, and whether the history fits.
- Migrate and send again answers the message on near. The line above the
  message says what happened.
- The same panel for the way back to far, with a history to send, and the
  line under the bar once it is chosen.

```jsonl trace
{"do":"note","text":"ADR-0428: far fails, and the conversation migrates to near"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Model:","role":"button","comment":"the bar's words open Settings"}
{"do":"click","name":"Far — big","role":"radio_button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft, to far"}
{"do":"wait","valueContains":"Not answered","role":"label","settleMs":800}
{"do":"wait","valueContains":"TLP:CLEAR","role":"label","comment":"the tier, from the first message on"}
{"do":"click","name":"Conversation","role":"button","comment":"the window's menu"}
{"do":"capture","text":"chat-migrate-menu"}
{"do":"click","pointer":true,"contains":"Migrate to near","role":"button"}
{"do":"wait","valueContains":"Migrate this conversation to near?","role":"label","settleMs":800}
{"do":"wait","valueContains":"near — may receive this conversation (on this machine)","role":"label"}
{"do":"capture","text":"chat-migrate-panel","sidecars":["tree"]}
{"do":"click","contains":"Migrate and send again","role":"button"}
{"do":"wait","valueContains":"Three tables hold the orders","role":"label","settleMs":800}
{"do":"wait","valueContains":"Migrated to near (scripted)","role":"label"}
{"do":"capture","text":"chat-migrate-done"}
{"do":"click","name":"Conversation","role":"button","comment":"the menu again: the way back to far, now with a history"}
{"do":"click","pointer":true,"contains":"Migrate to far","role":"button"}
{"do":"wait","valueContains":"Migrate this conversation to far?","role":"label","settleMs":800}
{"do":"wait","valueContains":"The history is about","role":"label"}
{"do":"capture","text":"chat-migrate-panel-history"}
{"do":"click","contains":"Migrate","role":"button","nth":0}
{"do":"wait","valueContains":"Your next message migrates this conversation to far","role":"label","settleMs":500}
{"do":"capture","text":"chat-migrate-pending"}
```
