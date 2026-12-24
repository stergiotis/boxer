---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1600x1000
  stepSettleMs: 350
  env:
    BOXER_PLAY_WINDOW_SIZE: "1600x1000"
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Completion list — typing, the keys, and what an accept writes

The list at the caret (ADR-0432), driven the way a person drives it: every
step is a key into the editor, and every assertion is the editor's buffer or a
row of the list. The candidates are in-process ones — component kinds and
keywords — so the scene needs no endpoint.

The buffer is seeded without its trailing space because a fenced block drops
it; the first typed text starts with the space.

A row's name is a label of its own, so `value` anchors it exactly. The
Completion tab is not raised here: a hidden tab is not in the accessibility
tree, so the rows found are the list's.

```sql
SELECT
```

```jsonl trace
{"do":"note","text":"ADR-0432 — the list at the caret"}
{"do":"sleep","settleMs":2500,"comment":"play mounts a dock, restores a layout and runs its pass pipeline first"}
{"do":"wait","role":"multiline_text_input","valueContains":"SELECT","settleMs":600}
{"do":"type","role":"multiline_text_input","valueContains":"SELECT","text":" LW_COMPONENT('","settleMs":900}
{"do":"wait","valueContains":"LW_COMPONENT('Kind')","role":"label","comment":"the signature hint names the call's parameter"}
{"do":"wait","value":"SysBattery","role":"label","comment":"a closed vocabulary opens with the quote, before a letter is typed"}
{"do":"capture","text":"list-kinds"}
{"do":"type","role":"multiline_text_input","valueContains":"SELECT","text":"sm","settleMs":700}
{"do":"wait","value":"SysMem","role":"label","comment":"two lower-case letters reach SysMem by the starts of its words"}
{"do":"capture","text":"list-word-starts"}
{"do":"key","text":"Enter","settleMs":700}
{"do":"wait","role":"multiline_text_input","value":"SELECT LW_COMPONENT('SysMem'","settleMs":400,"comment":"the whole token is replaced with the candidate's spelling and the literal closed"}
{"do":"type","role":"multiline_text_input","valueContains":"SELECT","text":") FROM t wh","settleMs":900}
{"do":"wait","value":"WHERE","role":"label","comment":"after a source, the clauses that may follow it"}
{"do":"capture","text":"list-keywords"}
{"do":"key","text":"Tab","settleMs":700}
{"do":"wait","role":"multiline_text_input","value":"SELECT LW_COMPONENT('SysMem') FROM t WHERE ","settleMs":400,"comment":"the keyword in the statement's case, with the space that follows it"}
{"do":"type","role":"multiline_text_input","valueContains":"SELECT","text":"LW_C","settleMs":700}
{"do":"wait","value":"LW_COMPONENT","role":"label"}
{"do":"key","text":"Escape","settleMs":500}
{"do":"key","text":"Enter","settleMs":700}
{"do":"wait","role":"multiline_text_input","value":"SELECT LW_COMPONENT('SysMem') FROM t WHERE LW_C\n","settleMs":400,"comment":"Escape closed the list for this token, so Enter is a line break again"}
```
