---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1280x900
  env:
    BOXER_NOTEBOOK_SAMPLE: "renderers"
  layoutExceptions:
    - invariant: outside
      role: button
      contains: "\ue182"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
    - invariant: outside
      role: button
      contains: ":"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
    - invariant: hit-size
      role: button
      contains: "\ue08e"
      reason: the dock's own close button on the Page tab, which egui_dock draws smaller than the minimum
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — give it to someone, as a page

The fourth task of ADR-0433 over the `renderers` sample. **Export as HTML…**
opens the Page view (ADR-0417), the notebook as a browser shows it.
**Save…** draws each cell a renderer draws alone for a few frames, the host
replays what was drawn as SVG, and the save dialog opens. The dialog is
cancelled: a scene has nowhere of its own to write. That it opened says
every picture came back and the page was put together. **Store results…**
then asks its question, which is cancelled too.

What the file holds is checked in Go (`nbhtml`, `notebookview`'s export
tests, the app's `TestThePageIsSavedAsOneHTMLFile`), and so is storing.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","name":"Notebook","role":"button","nth":0,"settleMs":400}
{"do":"wait","name":"Export…","role":"button"}
{"do":"click","name":"Export as HTML…","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":300,"comment":"an accessibility click leaves the menu open, where a pointer press would close it"}
{"do":"wait","name":"Save…","role":"button","settleMs":800}
{"do":"wait","valueContains":"The notebook as Save… writes it","role":"label"}
{"do":"capture","text":"notebook-page","settleMs":600}
{"do":"click","name":"Save…","role":"button","settleMs":200}
{"do":"wait","valueContains":"Taking the pictures","role":"label","comment":"each cell a renderer draws is on screen alone while its picture is taken"}
{"do":"wait","name":"Cancel","role":"button","comment":"the save dialog: the pictures came back and the page was put together"}
{"do":"capture","text":"notebook-page-save","settleMs":300}
{"do":"click","name":"Cancel","role":"button","settleMs":600}
{"do":"wait","valueContains":"The notebook as Save… writes it","role":"label","comment":"nothing was written, and the page can be saved again"}

{"do":"note","text":"--- the store asks how confidential the results are ---"}
{"do":"click","name":"Notebook","role":"button","nth":0,"settleMs":400}
{"do":"click","name":"Store results…","role":"button","settleMs":500}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"How confidential are these results?","role":"label"}
{"do":"wait","name":"AMBER"}
{"do":"capture","text":"notebook-store","settleMs":300,"sidecars":["svg","tree"]}
{"do":"click","name":"Cancel","role":"button","settleMs":400}
```
