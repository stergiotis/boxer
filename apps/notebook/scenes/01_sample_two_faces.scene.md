---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1400x1100
  env:
    BOXER_NOTEBOOK_SAMPLE: report
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — one document, two faces

The notebook window of ADR-0371 §SD10 over the `report` sample. The Read
face draws the notebook from what it stores; the Records face is a play
window whose buffer is the notebook's records. Taking the buffer back
without a change leaves the text as it was, and the status row says so.
The recording in the report is played and paused: its transport shows the
position over the length.
Collection is opened as far as its confirmation, where the person states
the tier, and cancelled: a scene has no store to publish to.

The assertions are on the status row: the badge, and the line that counts
the records and names only the problems, stale records and refused cells
there are.

```jsonl trace
{"do":"note","text":"ADR-0371 §SD10 — the report sample, read"}
{"do":"wait","value":"sealed","role":"label","nth":0,"settleMs":600,"comment":"the stored results were read and the notebook shows what it stores"}
{"do":"wait","value":"5 records","role":"label","comment":"the check counts the records and names nothing else: no problem, no stale record, no refused cell"}
{"do":"wait","valueContains":"519.5 ms","role":"label","comment":"the figure in the sentence, as stored"}
{"do":"capture","text":"notebook-read","settleMs":800}

{"do":"note","text":"--- the recording plays and is paused: the playhead holds, heard or not ---"}
{"do":"click","contains":"Play","role":"button","settleMs":200}
{"do":"wait","contains":"Pause","role":"button","nth":1,"comment":"the transport's Pause, the second: the host draws a Pause of its own in the window chrome first; it plays, and a scene has no listener"}
{"do":"click","contains":"Pause","role":"button","nth":1,"settleMs":300,"comment":"paused inside the recording's three seconds, so what follows does not race its end"}
{"do":"wait","contains":"Play","role":"button"}
{"do":"wait","valueContains":" / 0:03","role":"label","comment":"the position over the length"}
{"do":"capture","text":"notebook-recording","settleMs":300}

{"do":"note","text":"--- the records as a play buffer ---"}
{"do":"click","name":"Records","role":"button","settleMs":800,"comment":"the face's tab"}
{"do":"wait","name":"Take the buffer back","role":"button","settleMs":600}
{"do":"wait","role":"multiline_text_input","valueContains":"p99_by_hour","comment":"the buffer holds the notebook's records as WITH queries"}
{"do":"capture","text":"notebook-records","settleMs":800}

{"do":"note","text":"--- the buffer taken back unchanged ---"}
{"do":"click","name":"Take the buffer back","role":"button","settleMs":500}
{"do":"wait","valueContains":"nothing changed","role":"label"}
{"do":"click","name":"Read","role":"button","settleMs":600}
{"do":"wait","value":"sealed","role":"label","nth":0}

{"do":"note","text":"--- collection asks for the tier before anything runs ---"}
{"do":"click","name":"Notebook","role":"button","settleMs":400,"comment":"the menu that holds the document's commands"}
{"do":"click","name":"Collect…","role":"button","settleMs":500}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the menu open, where a pointer press would close it"}
{"do":"wait","valueContains":"How confidential is what the records read","role":"label"}
{"do":"wait","name":"AMBER"}
{"do":"capture","text":"notebook-collect-confirm","settleMs":600}
{"do":"click","name":"Cancel","role":"button","settleMs":400}

{"do":"note","text":"--- F1 opens the window's own help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"The notebook window","settleMs":400}
{"do":"capture","text":"notebook-help","settleMs":600}
```
