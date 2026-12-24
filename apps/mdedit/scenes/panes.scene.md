---
type: reference
audience: contributor
status: draft
scene:
  launch: mdedit
  size: 1300x900
  env:
    CLICKHOUSE_ENDPOINT: "http://127.0.0.1:9/"   # nothing answers there: a desktop without a store
    BOXER_MDEDIT_DOC: "# Coastal survey notes\n\nThe crew logged **three** stations along the north shore between dawn and noon. Water was calm; the second reading was taken twice.\n\n## Stations\n\n| station | depth | salinity |\n| --- | ---: | ---: |\n| Harbour | 4.2 | 31.5 |\n| Point | 11.8 | 33.9 |\n| Shoal | 2.1 | 30.2 |\n\n- [x] calibrate the probe\n- [ ] repeat the Shoal reading\n\n## Method\n\n1. Lower the probe slowly.\n2. Wait for the value to settle.\n\n```go\nfunc settle(xs []float64) bool { return spread(xs) < 0.05 }\n```\n\n> A reading above 35 is suspect.\n\nSee [the manual](https://example.org/manual)."
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The panes beside the text

Files and Outline open as tabs beside the text and close from their tab. The
dividers are the person's: Files is dragged wider, closed and opened again,
and comes back as wide; the source is dragged wider than the preview, and is
still so after a look at Read. A small window squeezes the panes and gives
the room back when it grows. The Files tab is dragged under the text; closed
and opened again, it stands beside the text as before.

```jsonl trace
{"do":"wait","name":"View","role":"button","settleMs":1200}
{"do":"click","name":"View","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Files","role":"check_box","pointer":true,"settleMs":600}
{"do":"key","text":"Escape","settleMs":500}
{"do":"wait","value":"No snapshot store","role":"label"}
{"do":"note","text":"--- dividers and a window's corner have no node: they are dragged by position ---"}
{"do":"drag","x":837,"y":500,"toX":690,"toY":500,"steps":12,"durationMs":500,"settleMs":500}
{"do":"drag","x":374,"y":500,"toX":450,"toY":500,"steps":12,"durationMs":500,"settleMs":500}
{"do":"capture","text":"panes-dragged","sidecars":["svg","tree"]}
{"do":"click","contains":"Close Files","role":"button","settleMs":600}
{"do":"click","contains":"Read","role":"button","nth":0,"settleMs":600}
{"do":"capture","text":"panes-read","sidecars":["svg","tree"]}
{"do":"click","contains":"Split","role":"button","settleMs":600}
{"do":"click","name":"View","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Files","role":"check_box","pointer":true,"settleMs":600}
{"do":"key","text":"Escape","settleMs":600}
{"do":"wait","value":"No snapshot store","role":"label"}
{"do":"capture","text":"panes-again","sidecars":["svg","tree"]}
{"do":"hover","x":1196,"y":859,"settleMs":300}
{"do":"drag","x":1196,"y":859,"toX":800,"toY":600,"steps":40,"durationMs":1200,"settleMs":800}
{"do":"capture","text":"panes-small","sidecars":["tree"]}
{"do":"hover","x":809,"y":606,"settleMs":300}
{"do":"drag","x":809,"y":606,"toX":1196,"toY":859,"steps":40,"durationMs":1200,"settleMs":800}
{"do":"capture","text":"panes-large","sidecars":["svg","tree"]}
{"do":"drag","x":760,"y":175,"toX":233,"toY":600,"steps":40,"durationMs":1200,"settleMs":800,"comment":"the Files tab, onto the dock's mark below the text"}
{"do":"wait","value":"No snapshot store","role":"label"}
{"do":"capture","text":"panes-moved","sidecars":["svg","tree"]}
{"do":"click","contains":"Close Files","role":"button","settleMs":600}
{"do":"click","name":"View","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Files","role":"check_box","pointer":true,"settleMs":600}
{"do":"key","text":"Escape","settleMs":600}
{"do":"wait","value":"No snapshot store","role":"label"}
{"do":"capture","text":"panes-home","sidecars":["svg","tree"]}
```
