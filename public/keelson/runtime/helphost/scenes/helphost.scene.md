---
type: reference
audience: contributor
status: draft
scene:
  launch: helphost
  stepSettleMs: 400
  matrix:
    sizes: [1400x1000, 900x700]
  layoutExceptions:
    - invariant: clipped
      role: label
      reason: the matching line under a hit is cut to the pane; the hover of the hit has it in full
    - invariant: clipped
      role: button
      reason: a page and heading longer than the pane; the hover has them in full
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# helphost — a page by its book, by a search and by a key

The help center opens on its start page beside the books by topic. The scene
opens a book on its overview, goes to a section of it, walks with the arrow keys
to its next page and into the book before, searches every book and opens a hit, looks at the
source of a page, and brings the contents back.

```jsonl trace
{"do":"wait","valueContains":"Each app with a help book","role":"label"}
{"do":"capture","text":"helphost","sidecars":["svg","tree"]}

{"do":"note","text":"--- a book opens on its overview, with its sections ---"}
{"do":"click","valueContains":"  Config inspector","role":"label","pointer":true}
{"do":"wait","value":"Config inspector · background","role":"label"}
{"do":"wait","value":"Reading the configuration","role":"label"}
{"do":"click","value":"Secrets","role":"label","nth":0,"pointer":true}
{"do":"capture","text":"helphost-page","sidecars":["svg","tree"]}

{"do":"note","text":"--- the arrow keys show each page they reach, and pass over the row of a book ---"}
{"do":"key","text":"ArrowDown"}
{"do":"key","text":"ArrowDown"}
{"do":"wait","value":"Config inspector · reference","role":"label"}
{"do":"key","text":"ArrowUp"}
{"do":"wait","value":"Config inspector · background","role":"label"}
{"do":"key","text":"ArrowUp"}
{"do":"key","text":"ArrowUp"}
{"do":"wait","value":"Config inspector · background","role":"label"}
{"do":"key","text":"ArrowRight"}
{"do":"key","text":"ArrowDown"}
{"do":"wait","valueContains":"Column-width overrides · ","role":"label"}

{"do":"note","text":"--- a search over every book, and a hit ---"}
{"do":"type","name":"Search","role":"text_input","text":"asterisks secret"}
{"do":"read","valueContains":" in ","role":"label","nth":0,"pattern":"^(?P<sections>\\d+) sections? in (?P<books>\\d+) books?$"}
{"do":"expect","of":"sections","min":1}
{"do":"click","name":"Reading the configuration › Secrets","role":"button"}
{"do":"wait","value":"Config inspector · background","role":"label"}
{"do":"capture","text":"helphost-search","sidecars":["svg","tree"]}

{"do":"note","text":"--- the source of the page, and back ---"}
{"do":"click","name":"View","role":"button"}
{"do":"click","name":"Show the markdown source","role":"check_box","pointer":true}
{"do":"wait","value":"Config inspector · background · markdown source","role":"label"}
{"do":"capture","text":"helphost-source"}
{"do":"click","name":"View","role":"button"}
{"do":"click","name":"Show the markdown source","role":"check_box","pointer":true}
{"do":"click","name":"Clear","role":"button"}
{"do":"wait","valueContains":"  Config inspector","role":"label"}
{"do":"click","name":"View","role":"button"}
{"do":"click","name":"Start page","role":"button","pointer":true}
{"do":"click","name":"How to use the help","role":"button"}
{"do":"wait","value":"Reading the help","role":"label"}
{"do":"capture","text":"helphost-own","sidecars":["svg","tree"]}
```
