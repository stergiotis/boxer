---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1400x1100
  env:
    BOXER_NOTEBOOK_SAMPLE: minimal
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — an edit outlives the next notebook opened

A query of the `minimal` sample is changed on the Records face and taken
back into the text. Another sample is then opened over it. The status row
says the edited notebook is kept, and **Open edited** in the Notebook menu
brings it back with the change in it.

```jsonl trace
{"do":"wait","value":"sealed","role":"label","nth":0,"settleMs":600}

{"do":"note","text":"--- change the last query and take the buffer back ---"}
{"do":"click","name":"Records","role":"button","settleMs":800}
{"do":"wait","name":"Take the buffer back","role":"button","settleMs":600}
{"do":"focus","role":"multiline_text_input","valueContains":"readings","settleMs":300}
{"do":"key","text":"End","modifiers":18,"settleMs":300,"comment":"the end of the buffer, which is the last query's"}
{"do":"type","role":"multiline_text_input","valueContains":"readings","text":" LIMIT 7","settleMs":500}
{"do":"wait","role":"multiline_text_input","valueContains":"LIMIT 7"}
{"do":"click","name":"Take the buffer back","role":"button","settleMs":500}
{"do":"click","name":"Read","role":"button","settleMs":600}
{"do":"wait","valueContains":"edited","role":"label","nth":0}

{"do":"note","text":"--- nothing is kept yet; another sample is opened over the edit ---"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"tree","text":"Open edited"}
{"do":"click","contains":"Open sample","role":"button","settleMs":400}
{"do":"click","name":"report","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"5 records","role":"label"}
{"do":"wait","valueContains":"minimal.md is kept while this window is open","role":"label"}

{"do":"note","text":"--- the menu holds it, and brings it back as it was left ---"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"click","contains":"Open edited","role":"button","settleMs":400}
{"do":"capture","text":"notebook-edited-kept","settleMs":400,"sidecars":["svg","tree"]}
{"do":"click","contains":"minimal.md (edited)","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","valueContains":"1 stale","role":"label"}
{"do":"click","name":"Records","role":"button","settleMs":800}
{"do":"wait","role":"multiline_text_input","valueContains":"LIMIT 7","comment":"the change is in it"}
{"do":"capture","text":"notebook-edited-back","settleMs":400}
```
