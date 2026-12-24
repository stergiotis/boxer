---
type: reference
audience: contributor
status: draft
scene:
  launch: capinspector
  stepSettleMs: 400
  matrix:
    sizes: [1400x1000, 900x700]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# capinspector — the capability inspector

A tour of the window: a plain open on the first capability of the list, a
System menu item retargeting the open window, who uses a capability with the
way to the app center, a capability every app has, how one works, its stored
table, the wiring diagram with a click on a card, a System menu item reopening
a closed window, and F1 opening the inspector's own help. The implementation
line of the facts store is read and asserted, so a capability whose backend was
rewired fails the scene rather than captures a different picture.

The diagram is painter-only, so the click on a card is by coordinates, a point
on the same card at both sizes; the step after it asserts which capability
became selected, so a layout change fails the scene. The schema's
glyph-legend toggle has no accessibility node, so the scene does not open it.

```jsonl trace
{"do":"note","text":"--- a plain open shows the first capability and who uses it ---"}
{"do":"wait","value":"Keeps an app's settings and drafts from one session to the next.","role":"label","settleMs":1500}
{"do":"wait","value":"Select an app in the table.","role":"label"}
{"do":"capture","text":"capinspector","sidecars":["svg","tree"]}

{"do":"note","text":"--- an entry of the desktop's System menu retargets the open window (the raise path) ---"}
{"do":"click","name":"System","role":"button"}
{"do":"click","contains":"Data sets: ","role":"button","pointer":true,"comment":"a press closes the menu, as a person's does"}
{"do":"wait","valueContains":"Hands a table one app computed to another","role":"label"}
{"do":"hover","x":600,"y":160,"comment":"off the list, where a line under the pointer looks like the selected one"}

{"do":"note","text":"--- a capability with long reasons; an app selected in the table ---"}
{"do":"click","contains":"File access","role":"button","settleMs":800}
{"do":"wait","valueContains":"apps can ask for it, on ","role":"label"}
{"do":"click","name":"Capability broker","role":"button","nth":0}
{"do":"wait","value":"Capability broker may use runtime.fs.dialog.read","role":"label"}
{"do":"capture","text":"capinspector-files","sidecars":["svg","tree"]}

{"do":"note","text":"--- every app has the facts store; its implementation is asserted ---"}
{"do":"click","contains":"Facts store","role":"button"}
{"do":"wait","valueContains":"No app asks for it:","role":"label"}
{"do":"click","name":"How it works","role":"button"}
{"do":"read","valueContains":"Implemented by ","role":"label","pattern":"Implemented by (?P<backend>\\S+)"}
{"do":"expect","of":"backend","is":"runtime/factsstore"}
{"do":"capture","text":"capinspector-facts-how","sidecars":["svg","tree"]}
{"do":"click","name":"Storage","role":"button","settleMs":1000}
{"do":"wait","valueContains":"boxer.facts. This is its schema","role":"label"}
{"do":"wait","name":"structure","role":"button","comment":"the schema widget's navigator tab: the TableDesc built"}
{"do":"capture","text":"capinspector-facts-storage","sidecars":["svg","tree"]}
{"do":"click","contains":"Durable jobs","role":"button","settleMs":800}
{"do":"wait","valueContains":"boxer.watchbill","role":"label"}
{"do":"click","contains":"Web requests","role":"button"}
{"do":"wait","valueContains":"This capability keeps no table of its own.","role":"label"}

{"do":"note","text":"--- the diagram; a click on a card selects its capability ---"}
{"do":"click","name":"Wiring","role":"button","settleMs":1200,"comment":"the first frame lays the graph out; give it a moment"}
{"do":"wait","value":" not running ","role":"label"}
{"do":"capture","text":"capinspector-wiring","sidecars":["svg","tree"]}
{"do":"click","x":600,"y":617,"pointer":true,"comment":"the Durable jobs card; coordinates because the diagram has no accessibility nodes"}
{"do":"wait","valueContains":"Runs work that outlives the window","role":"label"}

{"do":"note","text":"--- a System menu item opens a closed inspector on its capability (the fresh-open path) ---"}
{"do":"click","name":"Close window","role":"button","settleMs":600}
{"do":"click","name":"System","role":"button"}
{"do":"click","contains":"Facts: ","role":"button","pointer":true,"settleMs":1200}
{"do":"wait","valueContains":"No app asks for it:","role":"label"}

{"do":"note","text":"--- the app selected in the table opens in the app center ---"}
{"do":"click","contains":"File access","role":"button","settleMs":800}
{"do":"click","name":"Capability broker","role":"button","nth":0}
{"do":"click","name":"Show in app center","role":"button","whenEnabled":true,"settleMs":1500}
{"do":"wait","contains":"App center","role":"window"}
{"do":"capture","text":"capinspector-center"}

{"do":"note","text":"--- F1 opens the inspector's help ---"}
{"do":"click","contains":"Close window","role":"button","nth":1,"settleMs":600}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"Inspecting capabilities","role":"label","comment":"the reader shows the inspector's overview, not the index"}
{"do":"capture","text":"capinspector-help"}
```
