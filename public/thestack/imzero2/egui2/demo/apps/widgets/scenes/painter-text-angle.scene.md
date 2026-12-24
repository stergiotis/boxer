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

# turned text — a text and the box Go computes for it

The gallery's turned text demo: `PaintText(...).Angle(radians)` turns a
text clockwise about its anchor. Each text is drawn with a cross at the
position it was given and inside the box the Go side computes from the
text's measured width and line height, placed by the anchor and turned by
the angle. A text turned about another point than its anchor, or a glyph
the host's rasterizer draws upright inside a turned box, shows as ink
outside its box.

The first row turns one text about its centre; the second gives a quarter
turn about each of the nine anchors; the third is the monospace face. The
capture's SVG sidecar holds each turned text as one string in a group that
carries the turn.

```jsonl trace
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"turned text"}
{"do":"wait","contains":"turned text","role":"button","settleMs":400}
{"do":"click","contains":"turned text","role":"button"}
{"do":"read","valueContains":"Turned text:","role":"label","pattern":"Turned text: (?P<n>\\d+) samples"}
{"do":"expect","of":"n","eq":21}
{"do":"capture","text":"painter-text-angle","sidecars":["svg","tree"],"settleMs":500}
{"do":"hover","x":520,"y":583}
{"do":"scroll","x":0,"y":-420,"settleMs":400}
{"do":"capture","text":"painter-text-angle-anchors"}
```
