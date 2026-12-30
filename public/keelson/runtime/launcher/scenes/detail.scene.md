---
type: reference
audience: contributor
status: draft
scene:
  launch: launcher
  size: 1300x900
  layoutExceptions:
    - invariant: clipped
      role: label
      reason: a row elides a summary longer than its width by design; the length budget is held by the tree-wide summary test, not here
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# launcher — the detail pane, its Details fold and a help page

The detail pane shows the selected app for a person choosing one, and says
what the row beside it does not: the actions, a paragraph on what the app is
for (the lead of its help overview), and what the app touches, each thing
once and without the package name its declaration opens with. The builder's
columns — the module it comes from, the bus subjects — wait in a closed
*Details* fold. The scene selects the agent console, reads the paragraph and
one line of what it touches, opens the fold and reads the module line, then
opens one of the app's help pages, which brings the Help center up on that
page.

The search field is waited for before it is typed into: a window's first
frame reports its inputs disabled, and `type` fails at once on a disabled
node.

```jsonl trace
{"do":"wait","role":"text_input"}
{"do":"type","role":"text_input","text":"agent console"}
{"do":"wait","name":"Details"}
{"do":"wait","valueContains":"an agent would get, without a model","role":"label"}
{"do":"read","valueContains":"call operations by hand","role":"label","nth":0,"pattern":"^• (?P<reason>call operations by hand)$"}
{"do":"capture","text":"launcher-detail-closed","sidecars":["svg","tree"]}
{"do":"click","name":"Details"}
{"do":"read","valueContains":"github.com/","role":"label","pattern":"^(?P<module>\\S+)@?"}
{"do":"wait","valueContains":"runtime.agent","role":"label","nth":0}
{"do":"capture","text":"launcher-detail-open","sidecars":["svg","tree"]}
{"do":"click","contains":"The agent console","role":"button"}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","valueContains":"under the same checks","role":"label"}
{"do":"capture","text":"launcher-detail-help","sidecars":["svg","tree"]}
```
