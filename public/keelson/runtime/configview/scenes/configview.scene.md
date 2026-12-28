---
type: reference
audience: contributor
status: draft
scene:
  launch: configview
  stepSettleMs: 400
  env: {BOXER_MAP_TILE_MAX_ZOOM: "far", BOXER_PLAY_AUTORUNN: "1", CLICKHOUSE_ENDPOINT: "http://reader:secret@db.example:8123/"}
  matrix:
    sizes: [1400x1000, 900x700]
  layoutExceptions:
    - invariant: clipped
      role: label
      reason: a value longer than its column, or the first of several warnings; the page, the hover and the list behind the warning have it in full
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# configview — what is set, and where a value comes from

The config inspector opens on the variables something sets. The scene starts the
program with an address that has a password in it, a value that is not a number
where one belongs, and a misspelt name. It reads the warning about the last two,
opens the page of the address and shows the password, reads that another
variable's page hides it again, then searches for a variable nothing sets, takes
the way to it from the empty list, and ends on the window's own help.

```jsonl trace
{"do":"wait","value":"CLICKHOUSE_ENDPOINT","role":"label"}
{"do":"wait","valueContains":"Select a variable to read","role":"label"}
{"do":"wait","value":"http://reader:xxxxx@db.example:8123/","role":"label"}
{"do":"capture","text":"configview","sidecars":["svg","tree"]}

{"do":"note","text":"--- what is set to no effect ---"}
{"do":"click","contains":"And 1 more","role":"button"}
{"do":"wait","valueContains":"BOXER_PLAY_AUTORUNN is set, but no program here reads it","role":"label"}
{"do":"wait","valueContains":"\"far\" is not a valid int64","role":"label","nth":0}
{"do":"capture","text":"configview-warnings"}
{"do":"click","contains":"And 1 more","role":"button"}

{"do":"note","text":"--- the page of an address, with its password shown ---"}
{"do":"click","value":"CLICKHOUSE_ENDPOINT","role":"label","pointer":true}
{"do":"wait","valueContains":"The environment the program was started in","role":"label"}
{"do":"click","name":"Show what is hidden","role":"check_box"}
{"do":"wait","valueContains":"reader:secret@db.example","role":"label"}
{"do":"capture","text":"configview-page","sidecars":["svg","tree"]}
{"do":"click","value":"BOXER_MAP_TILE_MAX_ZOOM","role":"label","pointer":true}
{"do":"wait","valueContains":"The environment sets it to no effect","role":"label"}
{"do":"click","value":"CLICKHOUSE_ENDPOINT","role":"label","pointer":true}
{"do":"wait","valueContains":"In use  http://reader:xxxxx@","role":"label"}

{"do":"note","text":"--- a search among all of them, from a list that has none set ---"}
{"do":"type","name":"Search","role":"text_input","text":"play zoom$"}
{"do":"wait","valueContains":"No variable that is set matches the search.","role":"label"}
{"do":"click","contains":"Show ","role":"button","nth":0}
{"do":"click","value":"BOXER_PLAY_MAP_ZOOM","role":"label","pointer":true}
{"do":"wait","valueContains":"The default: nothing sets it","role":"label"}
{"do":"capture","text":"configview-search","sidecars":["svg","tree"]}
{"do":"click","name":"List","role":"button"}
{"do":"click","name":"Clear the search","role":"button","pointer":true}
{"do":"read","contains":"All ","role":"button","on":"name","pattern":"^All (?P<all>\\d+)$"}
{"do":"expect","of":"all","min":100}
{"do":"wait","valueContains":"  Play","role":"label"}
{"do":"capture","text":"configview-all","sidecars":["svg","tree"]}

{"do":"note","text":"--- F1 opens the window's own help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","valueContains":"Reading the configuration","role":"label","nth":0}
```
