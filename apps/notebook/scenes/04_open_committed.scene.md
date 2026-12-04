---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1400x1100
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — the doors of an empty window

The **Open…** panel of ADR-0415 §SD7 in a window that holds no notebook.
It opens on the notebooks committed with the build, each by its title with
its book and path beside it, and
a click opens one with the results its book stores: the status row names
the book and the check counts no problem. The other list, *Stored*, asks
the lading store, which a scene does not have, so it is not shown here;
**File…** opens the host's file dialog and is left alone for the same
reason.

```jsonl trace
{"do":"note","text":"ADR-0415 §SD7 — an empty window, and where a notebook comes from"}
{"do":"wait","contains":"Open…","role":"button","settleMs":400}
{"do":"capture","text":"notebook-empty","settleMs":300}
{"do":"click","contains":"Open…","role":"button","settleMs":400}
{"do":"wait","value":"Open a notebook","role":"label"}
{"do":"wait","name":"Committed","role":"button","comment":"the list shown first: what the build ships"}
{"do":"wait","name":"Stored","role":"button"}
{"do":"wait","contains":"File…","role":"button"}
{"do":"wait","value":"samples · report.md","role":"label","comment":"a committed notebook, with its book and its path in it beside its title"}
{"do":"capture","text":"notebook-open-committed","settleMs":300}

{"do":"note","text":"--- a committed notebook is opened with the results its book stores ---"}
{"do":"click","name":"Ingest lag, week 45","role":"button","settleMs":600}
{"do":"wait","value":"sealed","role":"label","nth":0,"settleMs":600}
{"do":"wait","value":"book samples · report.md","role":"label","comment":"the status row says where the notebook was opened from"}
{"do":"read","valueContains":"check:","role":"label","pattern":"check: (?P<records>\\d+) records · (?P<problems>\\d+) problems · (?P<stale>\\d+) stale · (?P<refused>\\d+) cells refused"}
{"do":"expect","of":"records","eq":5}
{"do":"expect","of":"problems","eq":0}
{"do":"wait","contains":"Export…","role":"button","comment":"a notebook that is open can be written to one file"}
{"do":"capture","text":"notebook-committed-read","settleMs":600}
```
