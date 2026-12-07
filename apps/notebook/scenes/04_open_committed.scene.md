---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1400x1100
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — the doors of an empty window

The **Open…** panel of ADR-0415 §SD7 in a window that holds no notebook.
It opens on the notebooks committed with the build, each by its title with
its book and path beside it. The samples are not among them: they have
their own items in the Notebook menu, and this build commits no other
notebook, so the list says so and names the menu. A sample opened from the
menu is read with the results it stores, and the check counts no problem.
The other list, *Stored*, asks the lading store, which a scene does not
have, so it is not shown here; **File…** opens the host's file dialog and
is left alone for the same reason. Opening a committed notebook by its
book and path is `open_committed`, tested in Go.

```jsonl trace
{"do":"note","text":"ADR-0415 §SD7 — an empty window, and where a notebook comes from"}
{"do":"wait","contains":"Open…","role":"button","settleMs":400}
{"do":"capture","text":"notebook-empty","settleMs":300}
{"do":"click","contains":"Open…","role":"button","settleMs":400}
{"do":"wait","value":"Open a notebook","role":"label"}
{"do":"wait","name":"Committed","role":"button","comment":"the list shown first: what the build ships"}
{"do":"wait","name":"Stored","role":"button"}
{"do":"wait","contains":"File…","role":"button"}
{"do":"wait","valueContains":"besides the samples, which the Notebook menu opens","role":"label","comment":"the samples are the menu's, and the build commits no other notebook"}
{"do":"capture","text":"notebook-open-committed","settleMs":300}

{"do":"note","text":"--- a sample is opened from the menu with the results it stores ---"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"wait","name":"Open sample report","role":"button"}
{"do":"capture","text":"notebook-menu-samples","settleMs":300}
{"do":"click","name":"Open sample report","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the menu open, where a pointer press would close it"}
{"do":"wait","value":"sealed","role":"label","nth":0,"settleMs":600}
{"do":"wait","value":"sample report.md","role":"label","comment":"the status row says where the notebook was opened from"}
{"do":"wait","value":"5 records","role":"label","comment":"no problem named beside the count"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"wait","contains":"Export…","role":"button","comment":"a notebook that is open can be written to one file"}
{"do":"capture","text":"notebook-sample-read","settleMs":600}
```
