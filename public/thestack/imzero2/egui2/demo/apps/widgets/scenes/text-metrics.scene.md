---
type: reference
audience: contributor
status: draft
scene:
  launch: widgets
  size: 1200x1300
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# text metrics — Go's figures beside the host's

The gallery's text metrics demo (ADR-0419): a set of texts in both faces
at five sizes, each measured by package `textmetrics` on the Go side and
by the host's `MeasureTextSize`. The scene reads the demo's status line
and fails when, over the texts Go called exact, a width or a row height
is further from the host's than the host's own rounding of 1/32 point.
It also fails when fewer than a hundred of the 140 samples are exact,
which is what a host launched without its font files looks like: the
scene needs the fonts fontconfig resolves for the main and mono faces.

The capture shows the texts at 18 pt with Go's figures drawn over them:
the advance box and the baseline, the box of the ink, and a tick at each
cluster boundary. A text in a paler box is one Go estimates, because the
host draws it in a face built into the client.

```jsonl trace
{"do":"note","text":"open the demo: narrow the gallery, then expand its section"}
{"do":"wait","role":"text_input","comment":"the gallery's filter box is the only text input while every demo is folded"}
{"do":"type","role":"text_input","text":"text metrics"}
{"do":"wait","contains":"text metrics (Go and host)","settleMs":400}
{"do":"click","contains":"text metrics (Go and host)"}
{"do":"wait","valueContains":"widest gap","role":"label","settleMs":800}

{"do":"note","text":"--- the agreement: the host's answers arrive a frame after the first pass ---"}
{"do":"read","valueContains":"widest gap","role":"label","pattern":"(?P<exact>\\d+) exact · (?P<estimated>\\d+) estimated · widest gap (?P<gap>[\\d.]+) pt · row height gap (?P<rowgap>[\\d.]+) pt"}
{"do":"expect","of":"exact","min":100}
{"do":"expect","of":"gap","max":0.0313}
{"do":"expect","of":"rowgap","max":0.0313}

{"do":"hover","x":40,"y":623,"comment":"the strip left of the demo: the wheel scrolls the gallery there"}
{"do":"scroll","x":0,"y":-260,"settleMs":600}
{"do":"capture","text":"text-metrics-18pt","settleMs":600}
```
