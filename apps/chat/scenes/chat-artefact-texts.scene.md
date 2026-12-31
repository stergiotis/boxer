---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1600x1000
  env:
    BOXER_LLM_SCRIPT: "apps/chat/scenes/chat-artefact-texts.script.jsonl"
    BOXER_CHAT_ARTEFACT: "true"
    BOXER_CHAT_SAMPLE_TEXT: "true"
    BOXER_CHAT_DRAFT: "Check the note I added."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — a text the person added, read and linted by the model

ADR-0422 on the headless host, against the scripted model in
[chat-artefact-texts.script.jsonl](./chat-artefact-texts.script.jsonl). The
artefact's texts hold one note, seeded as a file the person added would be:
the host's file dialog starts in the home directory and takes no typed
path, so a scene cannot reach a fixture through it. The Texts tab shows the
note under the name the chat gave it, the name of the file it came from and
its lint findings; its row opens onto the findings and the source. The
model lists the texts and lints the note, and the bar then says that the
conversation read untrusted content.

The scripted model answers from the conversation's position, not from what
it was sent, so this scene shows the window's side. What the tools return,
and that the file's name is in none of it, is checked in `apps/chat`'s
tests; so is the dialog's path, against the file broker.

```jsonl trace
{"do":"note","text":"ADR-0422: a markdown file the person added beside the artefact, which the model reads and lints"}
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Attachments (1)","role":"button"}
{"do":"wait","valueContains":"1 of 16 texts","role":"label"}
{"do":"wait","contains":"a file you added: site visit.md · lint: 3 findings","role":"button","comment":"the row's second line"}
{"do":"click","contains":"text-1.md, 11 lines","role":"button","comment":"the row opens onto the findings and the source"}
{"do":"wait","valueContains":"ML002","role":"label"}
{"do":"capture","text":"chat-artefact-texts-tab","settleMs":500}
{"do":"click","contains":"Send","role":"button"}
{"do":"wait","valueContains":"Your note has three findings","role":"label","settleMs":500}
{"do":"wait","valueContains":"read a text you added · text-1.md · lint · 3 findings","role":"label","comment":"the transcript's tool line"}
{"do":"wait","valueContains":"read untrusted content","role":"label","comment":"a file's content is content from outside the person's own words"}
{"do":"capture","text":"chat-artefact-texts","settleMs":500}
```
