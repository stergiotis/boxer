---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1500x900
  requires: [clickhouse]
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENT_COORDINATORS: "chat"
    BOXER_LLM_SCRIPT: "apps/notebookcreator/scenes/chat-notebookcreator.script.jsonl"
    BOXER_CHAT_APPS: "true"
    BOXER_CHAT_DRAFT: "Write me a notebook on orders by day."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# chat — the coordinator writes a notebook in the notebook creator

The notebook creator's operations (ADR-0424) on the headless host, called
by the chat as coordinator with the scripted model in
[chat-notebookcreator.script.jsonl](./chat-notebookcreator.script.jsonl). A
test grant stands in for the person's approval; the request for the window
brings the ClickHouse server the records read with it, as the manifest's
launch destinations say.

The model opens a creator, reads the empty draft, writes two records cell
by cell and runs them; the host holds each write to the revision its
writer last saw. It reads what the run computed, writes the prose with its
figures and a chart over the record's columns, names the draft, runs again
and asks for the check. The creator then holds four revisions and shows a
live reading; the scene opens the revision list on the last one.

The records make their own rows, so the scene needs a ClickHouse server
and nothing on it. It reads only; run it against a server that is not
somebody's own, since every run leaves a row in the query log.

```jsonl trace
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button"}
{"do":"wait","valueContains":"The notebook is written and its records ran","role":"label","settleMs":1500}
{"do":"wait","valueContains":"⚙ opened notebookcreator as window 2","role":"label"}
{"do":"wait","valueContains":"⚙ Reading the draft · get draft in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ describe records in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ rename draft in window 2 · done","role":"label"}
{"do":"wait","valueContains":"⚙ check draft in window 2 · done","role":"label"}
{"do":"wait","valueContains":"revision 4 · 17 lines · 4 cells · 2 records","role":"label","comment":"the creator's status row"}
{"do":"wait","value":"orders-by-day","role":"label"}
{"do":"wait","contains":"Run again","role":"button","comment":"a live reading is on screen"}
{"do":"capture","text":"chat-notebookcreator"}
{"do":"click","name":"Revisions (4)","settleMs":500}
{"do":"wait","contains":"r4 · the chart","role":"button"}
{"do":"click","contains":"r4 · the chart","role":"button","settleMs":500}
{"do":"wait","valueContains":"against the revision before it","role":"label"}
{"do":"capture","text":"chat-notebookcreator-revisions"}
{"do":"click","name":"Problems","settleMs":500}
{"do":"wait","value":"Nothing is listed.","role":"label"}
{"do":"capture","text":"chat-notebookcreator-problems"}
```
