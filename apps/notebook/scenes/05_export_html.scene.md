---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1400x1100
  env:
    BOXER_NOTEBOOK_SAMPLE: renderers
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — the page a notebook is exported as

The Page tab of ADR-0417 over the `renderers` sample. **Export as HTML…**
opens the tab, which shows the notebook as the page lays it out: plain,
without statements, at the page's width. **Save…** takes the pictures: the
tab draws each cell a renderer draws alone for a few frames, the host
replays what was drawn off the window as SVG, and the save dialog opens
with the page's file name. The dialog is cancelled: a scene has nowhere of
its own to write. That it opened says every picture came back and the page
was put together, since the dialog is asked for only then.

What the file holds is checked in Go (`nbhtml`, `notebookview`'s export
tests, the app's `TestThePageIsSavedAsOneHTMLFile`).

```jsonl trace
{"do":"note","text":"ADR-0417 — the notebook as one HTML page"}
{"do":"wait","value":"sealed","role":"label","nth":0,"settleMs":600}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"wait","name":"Export as HTML…","role":"button"}
{"do":"click","name":"Export as HTML…","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the menu open, where a pointer press would close it"}
{"do":"wait","name":"Save…","role":"button","settleMs":800}
{"do":"wait","valueContains":"The notebook as Save… writes it","role":"label"}
{"do":"capture","text":"notebook-page","settleMs":600}

{"do":"note","text":"--- Save… takes the pictures, cell by cell, and asks where to write ---"}
{"do":"click","name":"Save…","role":"button","settleMs":200}
{"do":"wait","valueContains":"Taking the pictures","role":"label","comment":"each cell a renderer draws is on screen alone while its picture is taken"}
{"do":"capture","text":"notebook-page-taking","settleMs":0}
{"do":"wait","name":"Cancel","role":"button","comment":"the save dialog: the pictures came back and the page was put together"}
{"do":"capture","text":"notebook-page-save","settleMs":300}
{"do":"click","name":"Cancel","role":"button","settleMs":600}
{"do":"wait","valueContains":"The notebook as Save… writes it","role":"label","comment":"nothing was written, and the page can be saved again"}
```
