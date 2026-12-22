---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1280x900
  layoutExceptions:
    - invariant: outside
      role: button
      contains: "\ue182"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
    - invariant: outside
      role: button
      contains: ":"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — the ways into an empty window

The doors of ADR-0415 §SD7 in a window that holds no notebook: the buttons
of the first page, and the Notebook menu, which lists every way in, the same
items in every state. This build commits no notebook besides the samples, so
**Open committed** is greyed and says so in its hover.

**Open from the store…** shows the store's list in the window. A scene has
no store, so what the list comes to is not asserted, only that it is drawn
and **Close** puts it away. **Open file…** opens the host's file dialog and
is left alone. Opening a committed notebook is tested in Go.

```jsonl trace
{"do":"wait","name":"Start with a query","role":"button","settleMs":400}
{"do":"wait","name":"Ask a chat…","role":"button"}
{"do":"wait","name":"Open file…","role":"button"}
{"do":"wait","name":"Open from the store…","role":"button"}
{"do":"click","name":"Open from the store…","role":"button","settleMs":400}
{"do":"wait","value":"Notebooks in the lading store","role":"label"}
{"do":"wait","name":"Refresh","role":"button"}
{"do":"capture","text":"notebook-store-list","settleMs":300}
{"do":"click","name":"Close","role":"button","settleMs":400}

{"do":"note","text":"--- the menu lists every way in ---"}
{"do":"click","name":"Notebook","role":"button","settleMs":400}
{"do":"wait","contains":"Open sample","role":"button","comment":"a submenu: its name ends in the arrow"}
{"do":"read","name":"Open from the file","role":"button","on":"name","pattern":"^(?P<fromfile>Open from the file)$","comment":"listed, and greyed: no file that holds several notebooks was opened"}
{"do":"hover","name":"Open committed","role":"button","settleMs":900}
{"do":"wait","valueContains":"commits no notebook besides the samples","role":"label","comment":"a greyed item says why in its hover"}
{"do":"capture","text":"notebook-menu-open","settleMs":300}
{"do":"hover","contains":"Open sample","role":"button","settleMs":600,"comment":"the pointer over it opens the submenu"}
{"do":"click","name":"report","role":"button","nth":0,"settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"wait","value":"report.md","role":"label"}
```
