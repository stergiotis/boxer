---
type: reference
audience: contributor
status: draft
scene:
  launch: appcenter
  size: 1300x900
  requires: [clickhouse]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# appcenter — one page per app

ADR-0260's app center: the registered apps on the left, and the selected
app's page on the right, assembled from the introspection tables that name
it. The scene selects the app-state manager, which declares a read grant and
keeps no state of its own, and then the SQL playground. Before that it sorts
the list by type and filters it to the committed notebooks. It asserts that the
list was read over the bus and that the page's sections render, the
cross-run ones included. The page opens on who used the app. What each section lists depends on the trail the
host's store holds. Last it opens the Runs section in play, which draws the app's sessions on
its Timeline tab from the introspection endpoint.

```jsonl trace
{"do":"wait","valueContains":"window shown","role":"label","settleMs":500}
{"do":"click","name":"Apps","role":"button","nth":1,"comment":"the tab; the desktop's Apps menu comes before it. The window opens on the Running tab (ADR-0348)"}
{"do":"read","valueContains":"apps shown","role":"label","pattern":"^\\d+ of (?P<apps>\\d+) apps shown"}
{"do":"expect","of":"apps","min":2}
{"do":"click","contains":"type","role":"button","nth":0,"settleMs":500,"comment":"the header sorts by the type; the apps of one type stay by name"}
{"do":"wait","contains":"type ▲","role":"button"}
{"do":"type","name":"Filter the apps","text":"^notebooklet$","comment":"the filter finds the type"}
{"do":"read","valueContains":"apps shown","role":"label","pattern":"^(?P<notebooks>\\d+) of \\d+ apps shown"}
{"do":"expect","of":"notebooks","min":1}
{"do":"wait","name":"notebooklet","role":"button","nth":0}
{"do":"capture","text":"appcenter-by-type"}
{"do":"key","text":"A","modifiers":16,"comment":"select all, so the next filter replaces this one"}
{"do":"type","name":"Filter the apps","text":"app.state clear","comment":"two patterns, both found in the app-state manager's name and summary"}
{"do":"read","valueContains":"apps shown","role":"label","pattern":"^(?P<found>\\d+) of \\d+ apps shown"}
{"do":"expect","of":"found","min":1,"max":3}
{"do":"click","contains":"App state","role":"button","nth":0}
{"do":"read","valueContains":"no error logged","role":"label","pattern":"^(?P<standing>No window open)","settleMs":2000,"comment":"the page begins with how the app has been used"}
{"do":"wait","name":"Use","role":"button"}
{"do":"capture","text":"appcenter-appstate","sidecars":["svg","tree"]}
{"do":"click","name":"Permissions","role":"button"}
{"do":"wait","value":"Declared by the app","role":"label"}
{"do":"wait","contains":"runtime.appstate.*","role":"button","comment":"a capability the manifest declares, in a cell"}
{"do":"capture","text":"appcenter-permissions"}
{"do":"click","name":"Code","role":"button"}
{"do":"wait","value":"Decisions its code cites","role":"label"}
{"do":"capture","text":"appcenter-code"}
{"do":"click","name":"Used together","role":"button","comment":"the apps used in one session, as a matrix"}
{"do":"wait","value":"Used in one session by","role":"label"}
{"do":"click","name":"Agents","role":"button","settleMs":1000}
{"do":"capture","text":"appcenter-together"}
{"do":"click","name":"Apps","role":"button","nth":1}
{"do":"click","name":"Activity","role":"button"}
{"do":"click","name":"App","role":"button","comment":"the menu holds every section's table, the empty ones included"}
{"do":"click","contains":"Open in play ⏵","role":"button"}
{"do":"capture","text":"appcenter-menu","settleMs":500}
{"do":"click","name":"Kept between sessions","role":"button"}
{"do":"key","text":"Escape","comment":"an accessibility click leaves the menu open"}
{"do":"read","valueContains":"rows ·","role":"label","pattern":"(?P<rows>\\d+) rows","comment":"play has run the statement"}
{"do":"capture","text":"appcenter-open-in-play","settleMs":1000}
{"do":"key","text":"F1"}
```
