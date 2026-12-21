---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1200x1100
  matrix: {themes: [dark, light]}
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# A notebook's cells edited where they stand

The prototype of editing in place, a gallery entry that no window uses. A
click on a chart's own control reaches the control and selects the cell. A
query is opened with two clicks and typed into while a scripted agent writes
to the cells around it; the open cell ends where it was and holds what was
typed. Escape closes it, and the arrow keys and Enter open the text above.

The way to the query is by the arrow keys: a cell far from the view stands in
as space and is not in the accessibility tree.

The drag at the start enlarges the gallery's window by coordinates: its
corner has no name.

```jsonl trace
{"do":"wait","role":"text_input"}
{"do":"focus","role":"text_input"}
{"do":"key","text":"A","modifiers":16}
{"do":"type","role":"text_input","text":"notebook cells edited"}
{"do":"wait","contains":"Notebook cells edited","settleMs":400}
{"do":"drag","x":907,"y":647,"toX":1188,"toY":1090,"steps":8,"settleMs":600}
{"do":"click","contains":"Notebook cells edited","settleMs":800}
{"do":"wait","valueContains":"selected: none, open: none","role":"label"}
{"do":"scroll_into_view","value":"By hour","role":"label","settleMs":600}
{"do":"click","name":"Bar","role":"button","nth":0,"pointer":true,"settleMs":500}
{"do":"wait","valueContains":"selected: 3, open: none","role":"label"}
{"do":"capture","text":"notebook-edit-chart"}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"key","text":"ArrowDown","settleMs":120}
{"do":"wait","valueContains":"selected: 10, open: none","role":"label","settleMs":300}
{"do":"click","valueContains":"SELECT max(p99) AS worst_ms, round(avg(p99), 1) AS mean_ms","role":"label","nth":0,"pointer":true,"settleMs":400}
{"do":"wait","valueContains":"selected: 11, open: none","role":"label"}
{"do":"click","valueContains":"SELECT max(p99) AS worst_ms, round(avg(p99), 1) AS mean_ms","role":"label","nth":0,"pointer":true,"settleMs":400}
{"do":"wait","valueContains":"selected: 11, open: 11","role":"label"}
{"do":"wait","role":"multiline_text_input"}
{"do":"click","name":"Measure from now","pointer":true,"settleMs":200}
{"do":"click","name":"Start the agent","pointer":true,"settleMs":50}
{"do":"type","role":"multiline_text_input","text":" -- the","settleMs":50}
{"do":"type","role":"multiline_text_input","text":" person","settleMs":50}
{"do":"type","role":"multiline_text_input","text":" and","settleMs":50}
{"do":"type","role":"multiline_text_input","text":" the","settleMs":50}
{"do":"type","role":"multiline_text_input","text":" agent","settleMs":50}
{"do":"wait","valueContains":"agent: 16 writes","role":"label","timeoutMs":20000,"settleMs":600}
{"do":"wait","valueContains":"-- the person and the agent","role":"label"}
{"do":"read","valueContains":"place:","role":"label","pattern":"off by (?P<off>-?[\\d.]+)"}
{"do":"expect","of":"off","approx":0,"tol":1.5}
{"do":"capture","text":"notebook-edit-query"}
{"do":"key","text":"Escape","settleMs":400}
{"do":"wait","valueContains":"selected: 15, open: none","role":"label"}
{"do":"key","text":"ArrowUp","settleMs":300}
{"do":"key","text":"Enter","settleMs":400}
{"do":"wait","valueContains":"selected: 14, open: 14","role":"label"}
{"do":"type","role":"multiline_text_input","text":" So is this.","settleMs":200}
{"do":"wait","valueContains":"So is this.","role":"label"}
{"do":"capture","text":"notebook-edit-text"}
{"do":"key","text":"Escape","settleMs":400}
{"do":"wait","valueContains":"selected: 14, open: none","role":"label"}
{"do":"wait","valueContains":"So is this.","role":"label"}
```
