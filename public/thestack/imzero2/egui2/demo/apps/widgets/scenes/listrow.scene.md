---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1200
  matrix: {themes: [dark, light]}
  layoutExceptions:
    - invariant: clipped
      role: button
      contains: Distribution of the residuals
      reason: the row is there to show a label being cut; the whole of it is in the tooltip
    - invariant: clipped
      role: button
      contains: SELECT station
      reason: the second line is there to be cut at the row's edge; the whole of it is in the tooltip
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# listrow — the rows of a navigation list

The gallery's listrow demo: two groups of rows, once in a pane wide enough for
their texts and once in a narrow one. The rows under *Runs* have a second line, which
is part of the row, and a caret, since they open in the list. *Timeline* and *Results* are marked. The
captures hold the pointer on the row above a marked one, on the marked one and
on the one below it, then on a long label the narrow pane cuts. In each no row
moves, a highlight stays inside its row, and the tooltip opens beside the
list. The layout checks do not see highlights or tooltips; those are read from
the pictures.

```jsonl trace
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"listrow"}
{"do":"wait","contains":"listrow","settleMs":400}
{"do":"click","contains":"listrow"}
{"do":"wait","name":"Timeline, needs a time","role":"button","nth":0,"settleMs":600}
{"do":"capture","text":"listrow-rest","sidecars":["svg","tree"]}
{"do":"hover","name":"Table, 1,204","role":"button","nth":0}
{"do":"capture","text":"listrow-above","sidecars":["svg","tree"],"settleMs":900}
{"do":"hover","name":"Timeline, needs a time","role":"button","nth":0}
{"do":"capture","text":"listrow-marked","sidecars":["svg","tree"],"settleMs":900}
{"do":"hover","name":"Map, no tiles, 2 layers","role":"button","nth":0}
{"do":"capture","text":"listrow-below","sidecars":["svg","tree"],"settleMs":900}
{"do":"hover","contains":"Distribution of the residuals","role":"button","nth":1}
{"do":"capture","text":"listrow-cut","sidecars":["svg","tree"],"settleMs":900}

{"do":"note","text":"--- a click marks a second row, and the arrow key moves on from it ---"}
{"do":"click","name":"Table, 1,204","role":"button","nth":0,"pointer":true}
{"do":"wait","value":"clicks: 1","role":"label"}
{"do":"focus","name":"Table, 1,204","role":"button","nth":0}
{"do":"key","text":"ArrowDown"}
{"do":"key","text":"Enter"}
{"do":"wait","value":"clicks: 2","role":"label"}
{"do":"capture","text":"listrow-keys","sidecars":["svg","tree"]}

{"do":"note","text":"--- a click opens the run under its row; the narrow pane cuts the second line ---"}
{"do":"scroll_into_view","value":"clicks: 2","role":"label","settleMs":600}
{"do":"click","contains":"Gusts by station","role":"button","nth":0,"pointer":true}
{"do":"wait","value":"What the run read and returned.","role":"label","nth":0,"settleMs":600}
{"do":"hover","contains":"Gusts by station","role":"button","nth":1}
{"do":"capture","text":"listrow-open","sidecars":["svg","tree"],"settleMs":900}
```
