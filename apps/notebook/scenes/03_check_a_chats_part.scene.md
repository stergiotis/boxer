---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1900x1000
  requires: [clickhouse]
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENT_COORDINATORS: "chat"
    BOXER_LLM_SCRIPT: "apps/notebook/scenes/03_check_a_chats_part.script.jsonl"
    BOXER_CHAT_APPS: "true"
    BOXER_CHAT_DRAFT: "Write me a notebook on orders by day."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — check a chat's part

The third task of ADR-0433. A chat writes a notebook in the window with the
scripted model in
[03_check_a_chats_part.script.jsonl](./03_check_a_chats_part.script.jsonl);
a test grant stands in for the person's approval. The model writes the
queries, runs them, writes the prose and a chart over the columns the run
reported, and adds a sentence nobody asked for. Each change carries a mark.
The person goes to the next one, reverts the sentence and keeps the rest.

The queries make their own rows, so the scene needs a ClickHouse server and
nothing on it. Run it against a server that is not somebody's own, since
every run leaves a row in the query log.

```jsonl trace
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button"}
{"do":"wait","valueContains":"The notebook is written and its queries ran","role":"label","settleMs":1500}
{"do":"capture","text":"chat-notebook","settleMs":300}
{"do":"wait","valueContains":"cite · 1 held","role":"label","comment":"the reply's figure, checked against the result on screen"}
{"do":"wait","valueContains":"The busiest of 7 days took 18 orders.","role":"label","comment":"the figures show the run's values"}

{"do":"note","text":"--- the person settles each change ---"}
{"do":"click","contains":"5 changes by an agent","role":"button","settleMs":500,"comment":"the count leads to the next one"}
{"do":"scroll_into_view","value":"Orders will double next week.","role":"label","settleMs":500}
{"do":"click","contains":"Revert","role":"button","nth":4,"settleMs":700,"comment":"the sentence nobody asked for"}
{"do":"wait","contains":"4 changes by an agent","role":"button"}
{"do":"click","name":"Keep all","role":"button","settleMs":500}
{"do":"click","name":"View","role":"button","nth":1,"settleMs":400}
{"do":"click","name":"Changes","settleMs":400}
{"do":"key","text":"Escape","settleMs":600}
{"do":"wait","valueContains":"the finding","role":"label","comment":"the list of changes has the model's notes"}
{"do":"capture","text":"chat-notebook-settled","settleMs":300}
```
