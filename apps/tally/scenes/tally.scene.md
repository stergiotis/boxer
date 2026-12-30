---
type: reference
audience: contributor
status: draft
scene:
  launch: tally
  matrix: {themes: [dark, light], sizes: [1400x1000, 900x650]}
  requires: [clickhouse, "table:boxer.fssnap", "mount:boxer-doc", "mount:lading-src"]
  layoutExceptions:
    - invariant: clipped
      role: label
      capture: tally-du
      reason: a treemap cell cuts a file name longer than the cell; the hover has it in full
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# tally — browsing the local lading store

ADR-0200 M2: open the app, pick a mount, enter a folder, select a file, and go
through the tabs — preview, details, history, compare, search, disk usage,
integrity — each asserted through the accessibility tree, with a capture per
tab for a human to look at. It ends with the second pane and with F1, which
opens tally's own help at its overview.

The scene needs a reachable ClickHouse with a provisioned lading store holding
two mounts. The anchors below match

    boxer fs snapshot --mount 0x3BFE363BCF148002 --name boxer-doc doc

taken from the repository root, and a second mount named `lading-src` to
compare with. Without the store, or with a store that lacks one of the two
mounts, the runner reports the scene as skipped and says which is missing.

The search is run by Enter and its count read: the pattern matches exactly the
one ADR.

```jsonl trace
{"do":"note","text":"ADR-0200 M2 — tally against the local store"}
{"do":"wait","contains":"boxer-doc, ","role":"button","settleMs":600,"comment":"the mount list arrived; a mount's button is named with its count of snapshots, the breadcrumb's root is not"}
{"do":"note","text":"--- a known starting point: the app restores the last workingset on a plain open (ADR-0148), so the pane may be anywhere; switching its mount away and back resets it to the root of the newest snapshot ---"}
{"do":"click","contains":"lading-src, ","role":"button","settleMs":400}
{"do":"click","contains":"boxer-doc, ","role":"button","settleMs":700}
{"do":"wait","name":"Always the newest","role":"button","settleMs":400}
{"do":"capture","text":"tally-open","sidecars":["svg","tree"],"comment":"a mount's files, nothing selected"}
{"do":"note","text":"--- enter a folder: select by pointer, then Enter ---"}
{"do":"click","value":"adr","role":"label","pointer":true,"settleMs":300}
{"do":"wait","value":"1 selected","role":"label","settleMs":200}
{"do":"key","text":"Enter"}
{"do":"wait","name":"adr","role":"button","settleMs":600,"comment":"the breadcrumb grew a segment: we are inside"}
{"do":"note","text":"--- narrow the listing with the filter, then select the file: the tabs on the right follow ---"}
{"do":"type","role":"text_input","nth":0,"text":"0198","settleMs":300}
{"do":"wait","value":"0198-fs-snapshot-store.md","role":"label","settleMs":300,"comment":"the filtered listing is drawn"}
{"do":"click","value":"0198-fs-snapshot-store.md","role":"label","pointer":true,"settleMs":300}
{"do":"wait","value":"adr/0198-fs-snapshot-store.md","role":"label","settleMs":1500,"comment":"the preview names the file"}
{"do":"capture","text":"tally-preview","sidecars":["svg","tree"]}
{"do":"click","name":"Details","role":"button","settleMs":400,"comment":"a dock tab is a button named by its title"}
{"do":"wait","value":"BLAKE3 hash","role":"label","settleMs":600}
{"do":"capture","text":"tally-details","sidecars":["svg","tree"]}
{"do":"click","name":"History","role":"button","settleMs":400}
{"do":"wait","valueContains":" of boxer-doc","role":"label","nth":0,"settleMs":1200,"comment":"how many snapshots have the file"}
{"do":"capture","text":"tally-history","sidecars":["svg","tree"]}
{"do":"note","text":"--- Compare: against another mount ---"}
{"do":"click","name":"Compare","role":"button","settleMs":900}
{"do":"click","role":"combo_box","nth":0,"settleMs":500}
{"do":"click","name":"lading-src","role":"button","settleMs":600}
{"do":"key","text":"Escape","settleMs":400,"comment":"an accessibility click leaves the list open, a pointer press does not"}
{"do":"wait","valueContains":" removed","role":"label","settleMs":1200,"comment":"the counts of what differs"}
{"do":"capture","text":"tally-compare","sidecars":["svg","tree"]}
{"do":"note","text":"--- Search: by name, run with Enter ---"}
{"do":"click","name":"Search","role":"button","nth":0,"settleMs":500,"comment":"the tab; the button in it has the same name"}
{"do":"type","name":"Path matches","role":"text_input","text":"adr/0198","settleMs":200}
{"do":"key","text":"Enter","settleMs":300}
{"do":"read","valueContains":" in this snapshot","role":"label","pattern":"^(?P<found>\\d+) file in this snapshot$"}
{"do":"expect","of":"found","eq":1,"comment":"the pattern matched exactly the one ADR"}
{"do":"capture","text":"tally-search","sidecars":["svg","tree"]}
{"do":"note","text":"--- Disk usage: the sum, the folders and the files by size ---"}
{"do":"click","name":"Disk usage","role":"button","settleMs":400}
{"do":"wait","valueContains":" holds ","role":"label","settleMs":1500}
{"do":"hover","x":5,"y":5,"settleMs":300}
{"do":"capture","text":"tally-du","sidecars":["svg","tree"]}
{"do":"note","text":"--- Integrity: what could not be read, and the check on demand ---"}
{"do":"click","name":"Integrity","role":"button","settleMs":400}
{"do":"wait","value":"Read when the snapshot was taken","role":"label","settleMs":600}
{"do":"click","name":"Verify this snapshot","role":"button","settleMs":400}
{"do":"wait","valueContains":"Verified: ","role":"label","settleMs":600,"timeoutMs":60000,"comment":"every check ran over the snapshot and found nothing"}
{"do":"capture","text":"tally-integrity","sidecars":["svg","tree"]}
{"do":"note","text":"--- the second pane, from the View menu ---"}
{"do":"click","name":"Files","role":"button","settleMs":300}
{"do":"click","name":"View","role":"button","settleMs":500}
{"do":"capture","text":"tally-menu","sidecars":["svg","tree"]}
{"do":"click","contains":"Second pane","settleMs":900}
{"do":"key","text":"Escape","settleMs":400}
{"do":"wait","name":"B","role":"button","settleMs":600,"comment":"the mounts say which pane a click goes to"}
{"do":"capture","text":"tally-two-panes","sidecars":["svg","tree"]}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"Browsing lading snapshots","role":"label","comment":"the reader shows tally's overview, not the index"}
{"do":"capture","text":"tally-help"}
```
