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
figures and a chart over the record's columns, names the draft and asks
for the check. Those writes leave the records as they ran, so the window
draws the new text over the run's results and the check answers ready
without a second run. It scrolls the Notebook tab to the first record
with `show_cell`, which answers once the scroll has come to rest. The
model then cites the figure of its reply, which
the window's `check` reads from the record. The creator holds four
revisions and shows a live reading; the scene opens the revision list on
the last one. It ends
in the Notebook menu: the records ran, so the exports are offered, and
Export as HTML… shows the page and takes its pictures up to the save
dialog, which the scene closes.

The first record names a column's format with play's `gloss(…)`, which
no server knows: that the run answers shows the record went through the
stage a play window applies (ADR-0425).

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
{"do":"wait","valueContains":"⚙ Showing the first record · show cell in window 2 · done","role":"label","comment":"the scroll came to rest: the call settles only then"}
{"do":"wait","valueContains":"cite · 1 held","role":"label","comment":"the reply's figure, checked against the record stats"}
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

{"do":"note","text":"--- the Notebook menu: the records ran, so every export is offered ---"}
{"do":"click","name":"Notebook","role":"button","nth":0,"settleMs":400,"comment":"the menu; the tab of the same name is the second"}
{"do":"wait","name":"Export…","role":"button"}
{"do":"wait","name":"Export text…","role":"button"}
{"do":"capture","text":"chat-notebookcreator-menu"}
{"do":"click","name":"Export as HTML…","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the menu open, where a pointer press would close it"}
{"do":"wait","name":"Save…","role":"button","settleMs":800}
{"do":"wait","valueContains":"The notebook as Save… writes it","role":"label"}
{"do":"capture","text":"chat-notebookcreator-page"}
{"do":"click","name":"Save…","role":"button","settleMs":200}
{"do":"wait","name":"Cancel","role":"button","comment":"the save dialog: the chart's picture came back and the page was put together"}
{"do":"capture","text":"chat-notebookcreator-page-save"}
{"do":"click","name":"Cancel","role":"button","settleMs":600}
```
