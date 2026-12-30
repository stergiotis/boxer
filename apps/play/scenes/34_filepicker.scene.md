---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1100x800
  stepSettleMs: 350
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# filepicker

The file dialog by keys alone (ADR-0200): it opens with the keyboard where the work starts, Enter commits a name, Escape cancels. The gallery demo reads the home directory of whoever runs the scene and writes nothing, so the scene names no file it expects to be there, takes no picture, and asserts the footer and the demo's readout line.

```jsonl trace
{"do":"wait","role":"text_input","comment":"the gallery has mounted"}
{"do":"sleep","settleMs":200}
{"do":"focus","role":"text_input"}
{"do":"type","role":"text_input","text":"filepicker","comment":"narrow the gallery to the one demo"}
{"do":"wait","contains":"filepicker","settleMs":400}
{"do":"click","contains":"filepicker","comment":"expand the demo's section"}
{"do":"wait","name":"Save file as…","role":"button","settleMs":400}
{"do":"note","text":"--- a save: the footer says where the file goes, Enter in the name saves ---"}
{"do":"click","name":"Save file as…","role":"button"}
{"do":"wait","name":"File name","role":"text_input"}
{"do":"wait","valueContains":"Saves to","role":"label","comment":"the name offered is a new one"}
{"do":"type","name":"File name","role":"text_input","text":"no-such-directory/scene","comment":"typed over the stem, which the dialog has selected"}
{"do":"wait","valueContains":"There is no folder","role":"label","comment":"the reason Save is off, before the press"}
{"do":"key","text":"Escape"}
{"do":"wait","value":"last: action=cancel n=0","role":"label","comment":"Escape in the name field cancels"}
{"do":"click","name":"Save file as…","role":"button"}
{"do":"type","name":"File name","role":"text_input","text":"scene-file-that-is-not-there"}
{"do":"wait","valueContains":"scene-file-that-is-not-there","role":"label","comment":"the footer has the new name"}
{"do":"key","text":"Enter"}
{"do":"wait","value":"last: action=save n=1","role":"label"}
{"do":"note","text":"--- a folder pick: the keyboard is in the filter, and Escape there cancels ---"}
{"do":"click","name":"Pick folder…","role":"button"}
{"do":"wait","value":"only folders","role":"label"}
{"do":"wait","valueContains":"Picks ","role":"label"}
{"do":"key","text":"Escape"}
{"do":"wait","value":"last: action=cancel n=0","role":"label"}
```
