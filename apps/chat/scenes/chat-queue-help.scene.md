---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the queue's list opens its help page

On the headless host. *Help* in the list closes the list and opens the Help
center on the page about the person's queue.

```jsonl trace
{"do":"note","text":"ADR-0431: the queue has a help page, and the list opens it"}
{"do":"wait","contains":"New conversation","role":"button"}
{"do":"click","contains":"Nothing waits on you","role":"button"}
{"do":"click","contains":"Help","role":"button","settleMs":800}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"Help center · how to","role":"label"}
{"do":"wait","valueContains":"Answer the next one","role":"label","nth":1,"comment":"the heading of the page; the first is its line in the contents"}
{"do":"capture","text":"chat-queue-help"}
```
