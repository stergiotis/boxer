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
    BOXER_CHAT_ADVANCED: "true"
    BOXER_CHAT_DRAFT: "Which tables hold the orders?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the far lane goes down, and the window offers near

ADR-0428 (proposed) §SD6 and §SD7 on the headless host, with the lanes of
[chat-migrate](./chat-migrate.scene.md): far is a host name that does not
resolve.

- Three sends to far fail. After the third the service calls the lane down,
  and the bar says so with the offer to migrate; so does the message.
- The setting *When far is down* is under the lanes in Settings.
- The migration is made from the notice, and the Flow picture in Analytics
  marks it.

```jsonl trace
{"do":"note","text":"ADR-0428 §SD6: far is down, the window says so and offers near"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Model:","role":"button","comment":"the bar's words open Settings"}
{"do":"click","name":"Far — big","role":"radio_button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft, to far"}
{"do":"wait","valueContains":"Not answered","role":"label","settleMs":1000}
{"do":"click","contains":"Retry","role":"button","comment":"the second failure"}
{"do":"wait","valueContains":"Not answered","role":"label","settleMs":1500}
{"do":"click","contains":"Retry","role":"button","comment":"the third"}
{"do":"wait","valueContains":"Far is not answering since","role":"label","settleMs":1000}
{"do":"capture","text":"chat-far-down-notice","sidecars":["tree"]}
{"do":"scroll_into_view","name":"Stay","role":"radio_button","settleMs":500,"comment":"the setting, under the lanes"}
{"do":"capture","text":"chat-far-down-setting"}
{"do":"click","contains":"Migrate to near","role":"button","nth":0}
{"do":"wait","valueContains":"Migrate this conversation to near?","role":"label","settleMs":800}
{"do":"click","contains":"Migrate and send again","role":"button"}
{"do":"wait","valueContains":"you chose it while far was not answering","role":"label","settleMs":800}
{"do":"click","name":"View","role":"button","comment":"the window's View menu"}
{"do":"click","pointer":true,"name":"Analytics","role":"check_box"}
{"do":"wait","valueContains":"migrated once","role":"label","settleMs":1500}
{"do":"wait","valueContains":"#1 at","role":"label"}
{"do":"capture","text":"chat-far-down-flow","sidecars":["tree"]}
```
