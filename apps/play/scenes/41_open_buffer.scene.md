---
type: reference
audience: contributor
status: draft
scene:
  launch: play
  size: 1500x1000
  stepSettleMs: 350
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# open buffer

Open… — where a buffer is opened from (ADR-0415 §SD7): the applets the build ships, by title with their book and path beside them, and the applet store's; one opens as the buffer.

The scene opens the panel, reads how many applets the build ships, looks at
the store's list, which a scene's host keeps empty, and opens the committed
applet *App sessions*: the panel goes and the editor holds that applet's
SQL. **File…** opens the host's file dialog and is left alone.

```jsonl trace
{"do":"wait","name":"Run","comment":"the app has mounted"}
{"do":"click","name":"Query","role":"button","settleMs":400,"comment":"the menu"}
{"do":"click","contains":"Open…","role":"button","settleMs":500}
{"do":"wait","value":"Open a buffer","role":"label"}
{"do":"read","valueContains":"applets this build ships","role":"label","pattern":"(?P<applets>\\d+) applets this build ships"}
{"do":"expect","of":"applets","min":1}
{"do":"wait","value":"sqlapplet · app-sessions.md","role":"label","comment":"where the applet comes from, beside its title"}
{"do":"capture","text":"open-committed","settleMs":300}

{"do":"click","name":"Stored","role":"button","settleMs":300}
{"do":"wait","valueContains":"The applet store keeps nothing yet","role":"label"}
{"do":"capture","text":"open-stored","settleMs":300}

{"do":"note","text":"--- a committed applet opens as the buffer ---"}
{"do":"click","name":"Committed","role":"button","settleMs":300}
{"do":"click","name":"App sessions","role":"button","settleMs":600}
{"do":"wait","role":"multiline_text_input","valueContains":"FROM","settleMs":300,"comment":"the editor holds the applet's SQL"}
{"do":"capture","text":"open-buffer-loaded","settleMs":400}
```
