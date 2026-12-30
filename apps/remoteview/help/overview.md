---
type: explanation
audience: end-user
status: draft
title: Remote viewer
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Remote viewer

This window shows the screen of another application of this toolkit that runs
headless: without a display, serving its screen over the network. It only
watches. It sends the host no keys, no pointer and no window size.

## Watching a host

1. Enter the **Host address**, a host and a port, such as `127.0.0.1:8089`. It
   is the address the host was started with in `IMZERO2_HEADLESS_LISTEN`.
2. Press **Connect**, or Enter in the field.

**Disconnect** ends it. The last picture stays, dimmed, with the time it is
from. **Actual size** shows the screen at the size the host lays it out in and
lets you scroll; otherwise a screen larger than the window is made smaller to
fit.

Pausing the window ends the connection, and resuming opens it again.

## Which hosts can be watched

Only hosts on this machine: the connection has no encryption and no login. To
watch a host elsewhere, bring its port here with an SSH tunnel and enter the
local end of it. The address this window itself is served on is refused.

The host has to send video. One that sends drawing commands instead (the *mesh*
output) is reported as **no video**; choose a video codec in its video output
window, or open its page in a browser.

The video is decoded by `ffmpeg`. Its location is taken from
`IMZERO2_FFMPEG_BIN`, or it is looked up in the usual places. If that ffmpeg
cannot decode what the host sends, the window says so and stops trying.

## What the states mean

| State | Meaning |
| --- | --- |
| not connected | No host is watched. |
| connecting | The host has not answered yet. |
| waiting | The host answered; its first picture is on the way. |
| watching | The picture is the host's screen. |
| no video | The host is connected but sends drawing commands. |
| connection lost | The connection ended, and is tried again until you disconnect. The picture is dimmed: it is what the screen was. |
| cannot decode | This machine's ffmpeg does not decode the host's video. |

## What to expect

- The first viewer a host has is its *active* one, also when it only watches.
  Somebody who then opens the host's page in a browser takes the session over
  there before they can operate it.
- Video is a lossy copy. Colours and small text differ slightly from the
  host's own screen.
