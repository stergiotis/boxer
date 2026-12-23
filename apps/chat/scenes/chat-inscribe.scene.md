---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1400x900
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENT_COORDINATORS: "chat"
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-inscribe.script.jsonl"
    BOXER_CHAT_APPS: "true"
    BOXER_CHAT_DRAFT: "Where do I clear the note?"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the coordinator points out the demo's Clear button

ADR-0297 against the scripted model in
[chat-inscribe.script.jsonl](./chat-inscribe.script.jsonl): the chat opens
the operations demo under a test grant, reads its window tree, puts a
callout on the demo's Clear button by its tree part and a numbered step on
the whole window. The captures show the marks; the marks following the
window after the person cascades the windows; the outlines dashed once the
chat is raised over the demo; and the overlay empty after the person clears
it from the menu bar, which says how many there are while there are any.

The cascade widens the demo window, its text wraps onto fewer lines, and
the callout keeps the place the button had before: a mark follows its
window, not a widget moving inside it (ADR-0297 §SD4). The script names the
button by its role and name, and the callout's line in the transcript says
which part of the tree the mark was put on; the scene reads that it is the
button.

```jsonl trace
{"do":"note","text":"chat: the coordinator points out the demo's Clear button"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button"}
{"do":"wait","valueContains":"I marked the Clear button","role":"label","settleMs":1500}
{"do":"read","valueContains":"Pointing at Clear","role":"label","pattern":"(?P<call>callout \"clear\" on button \"Clear\")$","comment":"the callout completed, on the button and not on the label beside it: a refusal would add its phase"}
{"do":"wait","contains":"2 agent marks","role":"button","comment":"the menu bar says marks are up; its menu clears them"}
{"do":"capture","text":"chat-inscribe-marks","settleMs":800}
{"do":"click","name":"Window","role":"button","nth":0,"comment":"the desktop's Window menu; the chat window has one of its own after it"}
{"do":"click","name":"Cascade","role":"button","settleMs":1500}
{"do":"key","text":"Escape"}
{"do":"capture","text":"chat-inscribe-cascaded","settleMs":800}
{"do":"click","x":620,"y":34,"settleMs":800,"comment":"raise the chat by the strip of its title bar the cascade leaves uncovered"}
{"do":"capture","text":"chat-inscribe-behind","settleMs":800}
{"do":"click","contains":"2 agent marks","role":"button","pointer":true}
{"do":"wait","name":"Clear agent marks","role":"button"}
{"do":"capture","text":"chat-inscribe-menu","settleMs":400}
{"do":"click","name":"Clear agent marks","role":"button","pointer":true,"settleMs":600}
{"do":"capture","text":"chat-inscribe-cleared","settleMs":800}
```
