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

The doors of ADR-0415 §SD7 in a window that holds no notebook. The window
opens on the three ways in a person most likely wants, as buttons: a file,
the lading store, and the sample report. The Notebook menu lists every way
in, the same items in every state: **Open file…**, **Open another from the
file…**, **Open from the store…**, **Open committed** and **Open sample**.
This build commits no notebook besides the samples, so **Open committed**
is greyed and says so in its hover; the samples are a submenu. A sample
opened from it is read with the results it stores, and the check counts no
problem.

**Open from the store…** shows the store's list in the window, under a
head that names it. A scene has no store, so what the list comes to is not
asserted here, only that the head is drawn and **Close** puts it away.
**Open file…** opens the host's file dialog and is left alone for the same
reason. Opening a committed notebook by its book and path is
`open_committed`, tested in Go.

```jsonl trace
{"do":"note","text":"ADR-0415 §SD7 — an empty window, and where a notebook comes from"}
{"do":"wait","name":"Open file…","role":"button","settleMs":400,"comment":"the first step, as the window's primary"}
{"do":"wait","name":"Open from the store…","role":"button"}
{"do":"wait","name":"Open the sample report","role":"button"}
{"do":"capture","text":"notebook-empty","settleMs":300}

{"do":"note","text":"--- the store's list is shown in the window, and put away ---"}
{"do":"click","name":"Open from the store…","role":"button","settleMs":400}
{"do":"wait","value":"Notebooks in the lading store","role":"label"}
{"do":"wait","name":"Refresh","role":"button"}
{"do":"click","name":"Close","role":"button","settleMs":400}

{"do":"note","text":"--- the menu lists every way in ---"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"wait","contains":"Open sample","role":"button","comment":"a submenu: its name ends in the arrow"}
{"do":"read","name":"Open another from the file…","role":"button","on":"name","pattern":"^(?P<another>Open another)","comment":"listed, and greyed: no file that holds several notebooks was opened"}
{"do":"read","name":"Open committed","role":"button","on":"name","pattern":"^(?P<committed>Open committed)$","comment":"listed, and greyed: the build commits no notebook besides the samples"}
{"do":"hover","name":"Open committed","role":"button","settleMs":900}
{"do":"wait","valueContains":"commits no notebook besides the samples","role":"label","comment":"a greyed item says why in its hover"}
{"do":"capture","text":"notebook-menu-open","settleMs":300}

{"do":"note","text":"--- a sample is opened from the submenu with the results it stores ---"}
{"do":"hover","contains":"Open sample","role":"button","settleMs":600,"comment":"the pointer over it opens the submenu, and leaves the greyed item"}
{"do":"wait","name":"report","role":"button"}
{"do":"capture","text":"notebook-menu-samples","settleMs":300}
{"do":"click","name":"report","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the menu open, where a pointer press would close it"}
{"do":"wait","value":"sealed","role":"label","nth":0,"settleMs":600}
{"do":"wait","value":"sample report.md","role":"label","comment":"the status row says where the notebook was opened from"}
{"do":"wait","value":"5 records","role":"label","comment":"no problem named beside the count"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"wait","contains":"Export…","role":"button","comment":"a notebook that is open can be written to one file"}
{"do":"capture","text":"notebook-sample-read","settleMs":600}
```
