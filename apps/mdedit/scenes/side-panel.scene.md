---
type: reference
audience: contributor
status: draft
scene:
  launch: mdedit
  size: 900x700
  env:
    CLICKHOUSE_ENDPOINT: "http://127.0.0.1:9/"   # nothing answers there: a desktop without a store
    BOXER_MDEDIT_DOC: "# Coastal survey notes\n\nThe crew logged **three** stations along the north shore between dawn and noon. Water was calm; the second reading was taken twice.\n\n## Stations\n\n| station | depth | salinity |\n| --- | ---: | ---: |\n| Harbour | 4.2 | 31.5 |\n| Point | 11.8 | 33.9 |\n| Shoal | 2.1 | 30.2 |\n\n- [x] calibrate the probe\n- [ ] repeat the Shoal reading\n\n## Method\n\n1. Lower the probe slowly.\n2. Wait for the value to settle.\n\n```go\nfunc settle(xs []float64) bool { return spread(xs) < 0.05 }\n```\n\n> A reading above 35 is suspect.\n\nSee [the manual](https://example.org/manual)."
  layoutExceptions:
    - invariant: clipped
      role: label
      valueContains: "Coastal survey notes"
      reason: an outline row is one line high; a heading wider than its pane is cut, with the whole heading in its hover
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The views beside the text, and where a document opens

A document longer than the window opens at its top in both panes, with the
caret there, and the caret and the undo history stay with the text when the
mode changes from Split to Source and back. The outline
stands beside them; a click on a heading takes the caret and the preview
there. The Files view, on a host without a snapshot store, says so in the
writer's words. Replace changes one match.

```jsonl trace
{"do":"wait","name":"View","role":"button","settleMs":1200}
{"do":"click","contains":"Source","role":"button","settleMs":500}
{"do":"type","role":"multiline_text_input","text":"Draft ","settleMs":400,"comment":"the caret is at the top, in Source as in Split"}
{"do":"read","role":"multiline_text_input","pattern":"^(?P<typed>Draft) # Coastal"}
{"do":"click","contains":"Split","role":"button","settleMs":1200}
{"do":"focus","role":"multiline_text_input"}
{"do":"key","text":"Z","modifiers":18,"settleMs":500,"comment":"undo goes with the text from one mode to the other"}
{"do":"read","role":"multiline_text_input","pattern":"^(?P<undone># Coastal)"}
{"do":"click","name":"View","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Outline","role":"check_box","pointer":true,"settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"capture","text":"side-outline","sidecars":["svg","tree"]}
{"do":"click","value":"Method","role":"label","pointer":true,"nth":0,"settleMs":600}
{"do":"capture","text":"side-outline-jump","sidecars":["svg","tree"]}
{"do":"click","name":"View","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Files","role":"check_box","pointer":true,"settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"wait","value":"No snapshot store","role":"label"}
{"do":"capture","text":"side-files","sidecars":["svg","tree"]}
{"do":"type","role":"text_input","nth":0,"text":"Harbour","settleMs":600}
{"do":"click","name":"Edit","role":"button","pointer":true,"settleMs":500}
{"do":"click","name":"Replace","role":"check_box","pointer":true,"settleMs":600}
{"do":"key","text":"Escape","settleMs":300}
{"do":"type","role":"text_input","nth":1,"text":"Inlet","settleMs":400}
{"do":"click","name":"Replace","role":"button","settleMs":600}
{"do":"wait","role":"multiline_text_input","valueContains":"| Inlet | 4.2 | 31.5 |"}
{"do":"capture","text":"side-replace","sidecars":["svg","tree"]}
```
