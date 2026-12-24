---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1300
  matrix: {themes: [dark, light]}
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot series labels — lines named where they end

The gallery's implot series labels demo: six lines whose ends lie close
together, lines beside a series the legend keeps, and fourteen lines in a
plot with rows for fewer, which draws its legend. Each line's name sits in a gutter beside the
plot at the height the line ends at, moved apart from its neighbours where
they would overlap; the line whose data stops early is named beside its
end, inside the plot. The second capture hides one series by a click on its
name, which stays in place, greyed. The last two turn the values on: each
line's name is followed by the value the line is last seen at.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"series labels"}
{"do":"wait","contains":"implot series labels","settleMs":400}
{"do":"click","contains":"implot series labels"}
{"do":"wait","name":"Keep the legend","settleMs":600}
{"do":"hover","x":40,"y":523,"comment":"the strip left of the plots: the wheel scrolls the gallery there and zooms no plot"}
{"do":"scroll","x":0,"y":-150,"settleMs":600}
{"do":"read","valueContains":"Series labels:","role":"label","pattern":"Series labels: (?P<s1>\\d+) shown, (?P<b1>\\d+) beside, (?P<l1>\\d+) left · (?P<s2>\\d+) shown, (?P<l2>\\d+) left · (?P<third>\\w+)"}
{"do":"expect","of":"s1","eq":6}
{"do":"expect","of":"b1","eq":1,"comment":"the line whose data stops early is named beside its end"}
{"do":"expect","of":"l1","eq":0}
{"do":"expect","of":"s2","eq":2}
{"do":"expect","of":"third","is":"legend"}
{"do":"wait","name":"Middle East and Africa","comment":"a name is a node a reader and an agent can find"}
{"do":"capture","text":"implot-series-labels","sidecars":["tree"]}
{"do":"scroll","x":0,"y":-330,"settleMs":600}
{"do":"capture","text":"implot-series-labels-legend-and-rows"}
{"do":"scroll","x":0,"y":330,"settleMs":600}

{"do":"note","text":"--- a click on a name hides its series; the name stays, greyed ---"}
{"do":"click","name":"Europe","pointer":true,"settleMs":500}
{"do":"capture","text":"implot-series-labels-hidden"}
{"do":"click","name":"Europe","pointer":true,"settleMs":300}

{"do":"note","text":"--- with the legend kept: both, for comparison ---"}
{"do":"click","name":"Keep the legend","settleMs":500}
{"do":"capture","text":"implot-series-labels-with-legend"}
{"do":"click","name":"Keep the legend","settleMs":300}

{"do":"note","text":"--- each name followed by the value its line is last seen at ---"}
{"do":"click","name":"Values","settleMs":500}
{"do":"capture","text":"implot-series-labels-values"}
{"do":"hover","x":40,"y":523}
{"do":"scroll","x":0,"y":-330,"settleMs":600}
{"do":"capture","text":"implot-series-labels-values-rows"}
```
