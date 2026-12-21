---
type: reference
audience: contributor
status: draft
scene:
  launch: "subject_alias IN ('chat','widgets')"
  size: 1400x900
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-away.script.jsonl"
    BOXER_CHAT_DRAFT: "Draw the wind above 15 m/s."
    BOXER_ATTENTION_AWAY_IDLE: "3s"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — an away log not yet dismissed outlives the next idle spell

ADR-0328 and its update of 2026-12-21 on the headless host, with the idle
interval at three seconds and the scripted model of
[chat-away](./chat-away.scene.md). The watched turn ends while the person is
away, and the log opens when they are back. They leave again without
dismissing it; nothing happens the second time, and on return the log still
says that the turn ended.

```jsonl trace
{"do": "note", "text": "ADR-0328: an undismissed log is kept"}
{"do": "wait", "contains": "Send", "role": "button"}
{"do": "click", "contains": "Send", "role": "button", "comment": "the seeded draft"}
{"do": "click", "name": "Conversation", "role": "button"}
{"do": "click", "pointer": true, "name": " Watch", "role": "check_box"}
{"do": "click", "contains": "Widget gallery", "role": "window", "pointer": true, "comment": "look elsewhere while the model answers"}
{"do": "sleep", "settleMs": 8000, "comment": "idle, and the turn ends"}
{"do": "wait", "contains": "Away · ", "role": "button"}
{"do": "hover", "x": 1100, "y": 700, "comment": "input"}
{"do": "wait", "contains": "While you were away", "role": "window"}
{"do": "wait", "valueContains": "the turn ended", "role": "label"}
{"do": "sleep", "settleMs": 4500, "comment": "idle again, the log not dismissed"}
{"do": "wait", "contains": "Away · ", "role": "button"}
{"do": "hover", "x": 1100, "y": 720, "comment": "input"}
{"do": "wait", "contains": "Nothing waits on you", "role": "button"}
{"do": "wait", "valueContains": "the turn ended", "role": "label", "comment": "still there"}
{"do": "capture", "text": "chat-away-kept"}
{"do": "click", "name": "Dismiss", "role": "button"}
```
