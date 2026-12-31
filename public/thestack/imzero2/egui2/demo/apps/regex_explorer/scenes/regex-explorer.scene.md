---
type: reference
audience: contributor
status: draft
scene:
  launch: regex_explorer
  size: 900x640
  requires: [clickhouse]
  layoutExceptions:
    - invariant: clipped
      role: button
      contains: "[['alice'"
      reason: a value longer than its column; the hover and the detail of the row have it in full
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# regex explorer — a pattern, then what ClickHouse does with it

The regex explorer of ADR-0054 at the smallest size it is laid out for. In
the Regex mode it builds a pattern from tokens inserted at the caret, loads
the capture-group example from the menu and reads its matches. It then turns
on the Advanced mode, reads the ClickHouse functions with the prediction
beside each, and searches several patterns of which VectorScan refuses one.
It asserts that a token lands at the caret and not at the end, that every
modelled function agrees with ClickHouse, that a replacement reaches the
replace functions, that a refused line is named while the others still
report, that going back to the Regex mode keeps the inputs, and that a pattern
only this window's engine accepts is not presented as working.

```jsonl trace
{"do":"wait","name":"Pattern","role":"text_input","settleMs":600}
{"do":"capture","text":"regex-explorer-open"}
{"do":"type","name":"Pattern","role":"text_input","text":"ab"}
{"do":"key","text":"ArrowLeft"}
{"do":"click","name":"Syntax"}
{"do":"click","name":"\\d","role":"button"}
{"do":"click","name":"\\w","role":"button"}
{"do":"read","name":"Pattern","role":"text_input","pattern":"^(?P<built>a\\\\d\\\\wb)$"}
{"do":"capture","text":"regex-explorer-syntax"}
{"do":"click","name":"Examples"}
{"do":"click","name":"Capture groups (user@host)","role":"button"}
{"do":"key","text":"Escape","comment":"a click through the accessibility tree leaves the menu open"}
{"do":"click","name":"Matches (3)"}
{"do":"wait","valueContains":"ClickHouse finds the same","role":"label","settleMs":500}
{"do":"capture","text":"regex-explorer-matches"}
{"do":"click","name":"Advanced"}
{"do":"wait","name":"ClickHouse functions"}
{"do":"wait","contains":"same","role":"button","nth":5,"settleMs":500}
{"do":"type","name":"Replacement","role":"text_input","text":"<\\2>"}
{"do":"wait","valueContains":"<example.com> <test.org> <sub.domain.net>","role":"label","settleMs":800,"comment":"the detail follows the field"}
{"do":"capture","text":"regex-explorer-functions"}
{"do":"click","name":"Several patterns"}
{"do":"type","name":"Patterns, one per line","role":"multiline_text_input","text":"@test\\.\n(?U)a+\n[0-9]{2}"}
{"do":"wait","valueContains":"refused by VectorScan","role":"label","settleMs":1000}
{"do":"read","valueContains":"refused by VectorScan","role":"label","pattern":"(?P<hits>\\d+) of (?P<sent>\\d+) patterns match · (?P<refused>\\d+) refused"}
{"do":"expect","of":"hits","eq":1}
{"do":"expect","of":"refused","eq":1}
{"do":"wait","contains":"Unrecognised character after (?","role":"button","comment":"VectorScan's reason, beside the line"}
{"do":"capture","text":"regex-explorer-multi"}
{"do":"click","name":"Regex"}
{"do":"wait","name":"Matches (3)"}
{"do":"wait","value":"(\\w+)@([\\w.]+)","role":"text_input","settleMs":400,"comment":"the mode changes what is offered, not what was entered"}
{"do":"capture","text":"regex-explorer-back"}
{"do":"focus","name":"Pattern","role":"text_input"}
{"do":"key","text":"A","modifiers":18,"comment":"select all, so the next pattern replaces this one"}
{"do":"type","name":"Pattern","role":"text_input","text":"\\p{Letter}+"}
{"do":"wait","value":"ClickHouse refuses this pattern: invalid character class range: \\p{Letter}","role":"label","settleMs":500}
{"do":"wait","value":"No valid pattern","role":"label"}
{"do":"capture","text":"regex-explorer-refused"}
{"do":"focus","name":"Pattern","role":"text_input"}
{"do":"key","text":"A","modifiers":18,"comment":"select all, so the next pattern replaces this one"}
{"do":"type","name":"Pattern","role":"text_input","text":"(?P<é>\\w+)@"}
{"do":"wait","value":"ClickHouse finds 3 matches","role":"label","settleMs":500}
{"do":"capture","text":"regex-explorer-clickhouse-only"}
```
