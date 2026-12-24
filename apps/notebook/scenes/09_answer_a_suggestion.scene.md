---
type: reference
audience: contributor
status: draft
scene:
  launch: chat
  size: 1900x1000
  env:
    BOXER_AGENT_TEST_GRANTS: "true"
    BOXER_AGENT_COORDINATORS: "chat"
    BOXER_LLM_SCRIPT: "apps/notebook/scenes/09_answer_a_suggestion.script.jsonl"
    BOXER_CHAT_APPS: "true"
    BOXER_CHAT_DRAFT: "Look over the lag notebook."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — answer a suggestion

A chat works in the window and the person lowers it to suggest (ADR-0433 SD7).
What it then writes is drawn at the cell it would change, as a difference with
Accept and Reject. The host opens no card meanwhile. The person accepts one and rejects the
other, then takes the accepted one back with undo. A new name is not a change of a cell: the host asks about
it in its card. The scripted model is in
[09_answer_a_suggestion.script.jsonl](./09_answer_a_suggestion.script.jsonl);
a test grant stands in for the person's approval.

```jsonl trace
{"do":"wait","contains":"Send","role":"button"}
{"do":"click","contains":"Send","role":"button"}
{"do":"wait","valueContains":"Tell me what to look over","role":"label","settleMs":800}
{"do":"click","contains":"agent · act","role":"button","settleMs":500}
{"do":"click","name":"suggest","settleMs":500}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","contains":"agent · suggest","role":"button"}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Use a figure that outliers do not move."}
{"do":"click","contains":"Send","role":"button","whenEnabled":true}
{"do":"wait","contains":"1 suggested change","role":"button","comment":"the status row counts what waits and leads to it"}
{"do":"wait","contains":"in this window","role":"button","comment":"the host opens no card over a window that shows the question"}
{"do":"wait","valueContains":"suggests this change","role":"label"}
{"do":"wait","valueContains":"the median, which outliers do not move","role":"label","comment":"the model's own note, quoted"}
{"do":"capture","text":"suggested-on-the-cell","settleMs":300}

{"do":"note","text":"--- accept the first: the next one arrives at the end of the notebook ---"}
{"do":"click","contains":"Accept","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"round(median(lag_ms), 1)","role":"label","comment":"written into the cell"}
{"do":"wait","valueContains":"Accepted. Undo takes it back.","role":"label"}
{"do":"wait","valueContains":"suggests adding this here","role":"label"}
{"do":"click","contains":"1 suggested change","role":"button","settleMs":900}
{"do":"capture","text":"suggested-at-the-end","settleMs":300}
{"do":"click","contains":"Reject","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"Rejected. The notebook is as it was.","role":"label"}
{"do":"wait","valueContains":"Accept or reject each at its cell","role":"label"}

{"do":"note","text":"--- the accepted change is the person's to undo ---"}
{"do":"click","name":"Edit","role":"button","nth":0,"settleMs":400}
{"do":"click","contains":"Undo","role":"button","settleMs":500}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","valueContains":"round(avg(lag_ms), 1)","role":"label"}

{"do":"note","text":"--- a new name is no change of a cell: the host's card asks ---"}
{"do":"type","name":"Message","role":"multiline_text_input","text":"Name it."}
{"do":"click","contains":"Send","role":"button","whenEnabled":true}
{"do":"wait","contains":"Your turn","role":"button"}
{"do":"click","contains":"Your turn","role":"button","settleMs":400}
{"do":"click","contains":"Next","role":"button","settleMs":400}
{"do":"wait","valueContains":"a name that says what it holds","role":"label"}
{"do":"capture","text":"suggested-in-the-card","settleMs":300}
{"do":"click","contains":"Accept","role":"button","whenEnabled":true}
{"do":"wait","valueContains":"lag-by-hour.md","role":"label"}
```
