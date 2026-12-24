---
type: reference
audience: contributor
status: draft
scene:
  launch: "subject_alias IN ('chat','widgets')"
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-queue-quick-reply.script.jsonl"
    BOXER_CHAT_QUESTIONS: "true"
    BOXER_CHAT_DRAFT: "Draw the wind above 15 m/s."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — Open window leaves one form

ADR-0431 §SD8 on the headless host. The person is in another window when the
chat asks, and opens the question's card. *Open window* raises the chat and closes the
card, so the question has one form, in the chat.

```jsonl trace
{"do":"note","text":"ADR-0431 SD8: Open window closes the card"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button","comment":"the seeded draft"}
{"do":"wait","valueContains":"Threshold on which speed?","role":"label"}
{"do":"click","contains":"Widget gallery","role":"window","pointer":true,"comment":"look elsewhere"}
{"do":"read","contains":"Your turn · 1","role":"button","on":"name","pattern":"^(?P<elsewhere>\\S+ Your turn · 1)$","comment":"not in this window"}
{"do":"key","text":"F8"}
{"do":"wait","name":"Open window","role":"button"}
{"do":"click","name":"Open window","role":"button","whenEnabled":true,"settleMs":600}
{"do":"wait","contains":"Your turn · 1, in this window","role":"button"}
{"do":"wait","valueContains":"Threshold on which speed?","role":"label","comment":"without an index: two forms would be ambiguous"}
{"do":"capture","text":"chat-open-from-card"}
```
