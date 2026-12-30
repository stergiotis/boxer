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
operates the host after **Control** is switched on, has it resize its screen,
keeps the last picture after **Disconnect**, and connects again. Then a configured host is chosen, at which
nothing answers. The scene ends on the window's own help.

```jsonl trace
{"do":"note","text":"--- the remote host's screen ---"}
{"do":"wait","value":"watching","role":"label","settleMs":500}
{"do":"wait","value":"800×500 · VP9","role":"label"}
{"do":"capture","text":"remoteview-watching"}

{"do":"note","text":"--- Control: a click on the picture takes the keyboard, F1 stays here ---"}
{"do":"click","name":"Control"}
{"do":"wait","valueContains":"in control","role":"label"}
{"do":"click","name":"Remote screen"}
{"do":"key","text":"Tab"}
{"do":"key","text":"Tab","settleMs":500}
{"do":"capture","text":"remoteview-control"}

{"do":"note","text":"--- the host lays its screen out for this window ---"}
{"do":"click","value":"Scaled to fit","role":"combo_box"}
{"do":"wait","name":"Resize the host","role":"button","settleMs":300}
{"do":"capture","text":"remoteview-sizes"}
{"do":"click","name":"Resize the host","role":"button","settleMs":1500}
{"do":"wait","valueContains":"in control","role":"label"}
{"do":"capture","text":"remoteview-resized"}

{"do":"note","text":"--- the last picture stays after Disconnect ---"}
{"do":"click","name":"Disconnect","role":"button"}
{"do":"wait","value":"not connected","role":"label"}
{"do":"wait","valueContains":"last picture from ","role":"label"}
{"do":"capture","text":"remoteview-disconnected"}

{"do":"note","text":"--- and Connect brings it back ---"}
{"do":"click","name":"Connect","role":"button"}
{"do":"wait","value":"watching","role":"label"}

{"do":"note","text":"--- a configured host, chosen by name, that does not answer ---"}
{"do":"click","name":"Disconnect","role":"button"}
{"do":"wait","value":"not connected","role":"label"}
{"do":"click","value":"This machine","role":"combo_box"}
{"do":"wait","name":"bench","role":"button","settleMs":300}
{"do":"capture","text":"remoteview-hosts"}
{"do":"click","name":"bench","role":"button"}
{"do":"wait","value":"bench","role":"combo_box"}
{"do":"click","name":"Connect","role":"button"}
{"do":"wait","valueContains":"Nothing listens at this port","role":"label","settleMs":300}
{"do":"capture","text":"remoteview-lost"}

{"do":"note","text":"--- F1 opens the window's help ---"}
{"do":"key","text":"F1","settleMs":1200}
{"do":"wait","contains":"Help center","role":"window"}
{"do":"wait","value":"Remote viewer","role":"label"}
{"do":"capture","text":"remoteview-help"}
```
