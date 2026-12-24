---
type: reference
audience: contributor
status: draft
scene:
  launch: notebook
  size: 1600x1000
  env:
    BOXER_NOTEBOOK_SAMPLE: "minimal"
  layoutExceptions:
    - invariant: outside
      role: button
      contains: "\ue182"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
    - invariant: outside
      role: button
      contains: ":"
      reason: the chips of the desktop's own status bar, which is wider than a small screen
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook — the text handed to mdedit and back

**Edit in mdedit** opens mdedit on the notebook's text; mdedit, holding a
text that is a notebook, has **Open in notebook** in its File menu, which
opens a notebook window on the text as it stands there. The sample is not of
a snapshot, so
the text travels alone and its queries need running where it arrives.

```jsonl trace
{"do":"wait","value":"stored","role":"label","settleMs":600}
{"do":"click","name":"Edit","role":"button","settleMs":400}
{"do":"click","name":"Edit in mdedit","role":"button","settleMs":800}
{"do":"wait","valueContains":"Opened in mdedit","role":"label","comment":"said once the host answered the open"}
{"do":"wait","name":"File","role":"button","settleMs":800}
{"do":"click","name":"File","role":"button","pointer":true,"settleMs":400}
{"do":"wait","name":"Open in notebook","role":"button","settleMs":300}
{"do":"capture","text":"handover-in-mdedit","settleMs":600}
{"do":"click","name":"Open in notebook","role":"button","pointer":true,"settleMs":1000}
{"do":"wait","value":"needs running","role":"label","comment":"a second notebook window: the text came alone"}
{"do":"capture","text":"handover-back-in-notebook","settleMs":600}
```
