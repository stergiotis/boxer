---
type: reference
audience: contributor
status: draft
scene:
  launch: remoteview
  size: 1100x760
  services: [remotehost]
  env:
    BOXER_SCREEN_HOSTS: "bench=tcp://127.0.0.1:1"
  requires: ["exe:ffmpeg"]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# remoteview — a second host on screen

The window opens on a second headless host the runner starts, which shows the
hello app. It reaches *watching* and says the size and codec of what it shows,
and what to do when the picture is clicked. After **Control** is switched on it
operates the host and says where the keys go, has the host resize its screen,
and has it send drawing commands instead of video. Choosing another host changes to it; nothing answers at that one. After
**Cancel** the first host is watched again, and its last picture stays after
**Disconnect**. The scene ends on the window's own help.

```jsonl trace
{"do":"note","text":"--- the remote host's screen ---"}
{"do":"wait","value":"watching","role":"label","settleMs":500}
{"do":"wait","value":"800×500 · VP9","role":"label"}
{"do":"capture","text":"remoteview-watching"}

{"do":"note","text":"--- a click on the picture says how to operate the host ---"}
{"do":"click","name":"Remote screen","pointer":true}
{"do":"wait","valueContains":"Switch Control on to operate this host","role":"label"}

{"do":"note","text":"--- Control: a click on the picture takes the keyboard, F1 stays here ---"}
{"do":"click","name":"Control"}
{"do":"wait","valueContains":"in control","role":"label"}
{"do":"wait","value":"Click the picture to type there","role":"label"}
{"do":"click","name":"Remote screen"}
{"do":"wait","value":"Your keys go to the host","role":"label"}
{"do":"key","text":"Tab"}
{"do":"key","text":"Tab","settleMs":500}
{"do":"capture","text":"remoteview-control"}

{"do":"note","text":"--- the host lays its screen out for this window ---"}
{"do":"click","name":"View","role":"button"}
{"do":"wait","name":"Resize the host","settleMs":300}
{"do":"wait","value":"Video codec","role":"label","comment":"the host lists what it encodes"}
{"do":"capture","text":"remoteview-view"}
{"do":"click","name":"Resize the host","settleMs":1500}
{"do":"wait","valueContains":"in control","role":"label"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"capture","text":"remoteview-resized"}

{"do":"note","text":"--- the host sends what it draws instead of a video ---"}
{"do":"click","name":"View","role":"button"}
{"do":"wait","name":"Sent as drawing commands","settleMs":300}
{"do":"click","name":"Sent as drawing commands","settleMs":500}
{"do":"wait","valueContains":"drawing commands · in control","role":"label"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"capture","text":"remoteview-drawing"}

{"do":"note","text":"--- another host, chosen while this one is watched; nothing answers there ---"}
{"do":"click","value":"This machine","role":"combo_box"}
{"do":"wait","name":"bench","role":"button","settleMs":300}
{"do":"capture","text":"remoteview-hosts"}
{"do":"click","name":"bench","role":"button"}
{"do":"wait","value":"not reachable","role":"label"}
{"do":"wait","valueContains":"Nothing answers at this address","role":"label"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"capture","text":"remoteview-unreachable"}
{"do":"click","name":"Cancel","role":"button"}
{"do":"wait","value":"not connected","role":"label","settleMs":300}
{"do":"capture","text":"remoteview-idle"}

{"do":"note","text":"--- back to the first; its last picture stays after Disconnect ---"}
{"do":"click","value":"bench","role":"combo_box"}
{"do":"wait","name":"This machine","role":"button","settleMs":300}
{"do":"click","name":"This machine","role":"button"}
{"do":"key","text":"Escape","settleMs":300}
{"do":"click","name":"Connect","role":"button"}
{"do":"wait","value":"watching","role":"label"}
{"do":"click","name":"Disconnect","role":"button"}
{"do":"wait","value":"not connected","role":"label"}
{"do":"wait","valueContains":"last picture from ","role":"label"}
{"do":"capture","text":"remoteview-disconnected"}

{"do":"note","text":"--- F1 opens the window's help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"Remote viewer","role":"label"}
{"do":"capture","text":"remoteview-help"}
```
