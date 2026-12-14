---
type: reference
audience: contributor
status: draft
scene:
  launch: notebookcreator
  size: 1200x860
  env:
    BOXER_NOTEBOOKCREATOR_DRAFT: "# Orders by day\n\nThe busiest of [7](val:stats.days) days took [18](val:stats.most) orders.\n\n```sql chart\nSELECT day AS x, orders FROM by_day\n```\n\n## How it was computed\n\n```sql\nSELECT toDate('2026-12-01') + number AS day, toUInt32(10 + (number * 7) % 9) AS orders FROM numbers(7)\n```\n\n^by-day\n\n```sql\nSELECT max(orders) AS most, count() AS days FROM by_day\n```\n\n^stats\n"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# notebookcreator — a seeded draft, its tabs and its help

The window opened with no chat behind it: the draft comes from
`BOXER_NOTEBOOKCREATOR_DRAFT` and is the draft's first revision. Nothing
reaches a server here: the records are not run, so the status row says
`written` and the Notebook tab draws the prose with the cells that wait for
a run. The scene reads the status row, visits the Source, Revisions and
Problems tabs — the revision list holds the one revision the window was
opened on, and the Problems tab says the records were not run — opens the
Notebook menu, where the text can be exported and the exports that hold
results wait for a run, and ends on F1 over the window, which opens the
creator's own help.

```jsonl trace
{"do":"wait","valueContains":"revision 1 · 21 lines · 5 cells · 2 records","role":"label","settleMs":600}
{"do":"wait","value":"untitled","role":"label"}
{"do":"wait","name":"Open in notebook","role":"button"}
{"do":"wait","contains":"Run live","role":"button","comment":"the pane's own row, in the Notebook tab"}
{"do":"capture","text":"notebookcreator-seeded"}
{"do":"click","name":"Source","settleMs":500}
{"do":"capture","text":"notebookcreator-source"}
{"do":"click","name":"Revisions (1)","settleMs":500}
{"do":"wait","contains":"r1 · opened","role":"button"}
{"do":"click","contains":"r1 · opened","role":"button","settleMs":500}
{"do":"wait","valueContains":"+21 −0 against the revision before it","role":"label"}
{"do":"capture","text":"notebookcreator-revisions"}
{"do":"click","name":"Problems","settleMs":500}
{"do":"wait","valueContains":"The records of this revision were not run","role":"label"}
{"do":"capture","text":"notebookcreator-problems"}
{"do":"click","name":"Notebook","role":"button","nth":0,"settleMs":400,"comment":"the menu; the tab of the same name is the second"}
{"do":"wait","name":"Export text…","role":"button","comment":"the text is exported at any time; the two exports that hold results are greyed until the records ran"}
{"do":"capture","text":"notebookcreator-menu"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"The notebook creator","role":"label","comment":"the reader shows the creator's overview, not the index"}
{"do":"capture","text":"notebookcreator-help"}
```
