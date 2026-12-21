---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x700
  env:
    BOXER_ATTENTION_AWAY_IDLE: "0"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the control stays in reach: levels on a small screen, a window dragged up

ADR-0324 §SD2 on the headless host at 1400×700. The person drags the chat
to the top of the screen; it stops below the menu bar, and the control still
takes a pointer press. The grid of levels, taller than the screen, scrolls
inside it.

```jsonl trace
{"do": "note", "text": "ADR-0324 SD2: no window covers the control"}
{"do": "wait", "contains": "New conversation", "role": "button"}
{"do": "drag", "x": 300, "y": 42, "toX": 300, "toY": 2, "comment": "the chat by its title bar"}
{"do": "click", "x": 230, "y": 11, "comment": "the control, with the pointer"}
{"do": "click", "contains":"Levels", "role": "button"}
{"do": "wait", "contains": "Levels", "role": "window"}
{"do": "capture", "text": "chat-levels-small", "sidecars": ["tree"]}
```
