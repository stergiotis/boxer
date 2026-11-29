---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1400x1000
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# implot legend table — values per series, sorted by a header click

The gallery's implot legend table demo: ten latency lines with a table
legend below the plot. The table takes at most a third of the canvas, so
the last rows are summed up in a "+N more" line. A click on the "Max"
header sorts the rows by it, highest first after a second click; a click
on a row hides its series.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"legend table"}
{"do":"wait","contains":"implot legend table","settleMs":400}
{"do":"click","contains":"implot legend table"}
{"do":"wait","name":"view source on GitHub","settleMs":600}
{"do":"hover","name":"view source on GitHub","comment":"the gallery scrolls under the pointer; the table sits below the window's fold"}
{"do":"scroll","x":0,"y":-600,"settleMs":600}
{"do":"wait","name":"sort by Max","settleMs":600}
{"do":"wait","name":"checkout"}
{"do":"capture","text":"implot-legend-table","sidecars":["tree"]}

{"do":"note","text":"--- sort by Max, highest first ---"}
{"do":"click","name":"sort by Max","pointer":true}
{"do":"click","name":"sort by Max","pointer":true,"settleMs":400}
{"do":"wait","name":"billing","comment":"the highest series is now the first row, so it is drawn"}
{"do":"capture","text":"implot-legend-table-sorted"}

{"do":"note","text":"--- a row click hides its series ---"}
{"do":"click","name":"billing","pointer":true,"settleMs":400}
{"do":"capture","text":"implot-legend-table-hidden"}
```
