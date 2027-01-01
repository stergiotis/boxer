---
type: explanation
audience: end-user
status: draft
title: Remote viewer
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Remote viewer

For someone who has an application of this toolkit running without a display, on
this machine or another one, and needs to see its screen or operate it from here.
You need to know the host's port or the name it was given, and nothing about how
the picture gets here.

The window only watches until you switch **Control** on. It has not been tried
with people it is for.

## Watching a host

1. Choose a **Host**. For *This machine* also enter its **Port**, the one the
   host was started with in `IMZERO2_HEADLESS_LISTEN`. Without configured hosts
   this machine is the only choice.
2. Press **Connect**, or Enter in the port's field. While the host has not
   answered yet, **Cancel** stops trying.

Choosing another host while you watch one connects to that one. **Disconnect**
ends the connection. The last picture stays, dimmed, with the time it is
from. A new window is set to the host you connected to last, and waits for you to
connect.

The **View** menu says how the host's screen and this window come to match:

| Setting | Meaning |
| --- | --- |
| Scaled to fit | A screen larger than the window is made smaller. It is never made larger. |
| Actual size | The size the host lays it out in, with scroll bars. |
| Resize the host | While you have control, the host lays its screen out for this window and follows it, for everyone who watches. Choosing another setting while in control gives the host its earlier size back. When control ends otherwise, the host keeps the size it has. |

The same menu says how the host sends its screen. You need control to change it,
because it changes for everyone who watches the host, and stays when you leave:

| Setting | Meaning |
| --- | --- |
| Sent as video | Little data whatever happens on the screen. Colours and small text differ slightly from the host's own screen. |
| Sent as drawing commands | Exactly what the host draws, and no `ffmpeg` is needed. About 1 MB at the start, and about ten times the data of a video while something moves or scrolls. For a fast connection. |

Which one is in use stands beside the state. The numbers are from one machine and
two applications. A host that cannot encode video, or one from before this
choice existed, keeps what it does, and the window says so.

With *Sent as video* the host chooses the codec: the one it used last, or else
one it can encode. Under **Video codec** you choose it yourself, among those the
host can encode. One that the `ffmpeg` on this machine does not decode is greyed.
Without that part of the menu, the host encodes no video or is from before the
choice existed.

Drawing commands gain the most when this application itself runs without a
display and is set to send drawing commands: the picture then passes through it
as it is, neither decoded nor encoded again.

Pausing the window ends the connection, and resuming opens it again, without
control.

## Operating a host

Switch **Control** on while the state is *watching*. If another viewer operates
the host, this takes it over; that viewer keeps watching. The state's line says
*in control* once the host has agreed.

Then click on the picture. That click already goes to the host, and so do your
keys, the wheel and what you paste, until you click somewhere else. While your
keys go to the host, the picture has a coloured frame and the state's line says
so; with a grey frame they stay here. The size of the host's screen changes only
with *Resize the host* chosen in the **View** menu.

These keys stay with this window and cannot be sent: F1, F2, F8, Ctrl+Enter, and
the Alt shortcuts of the desktop. Text composed with an input method, as for
Chinese or Japanese, does not reach the host.

Control ends when you switch it off, when the connection ends, when the window
is paused, and when another viewer takes the host over. It does not come back by
itself. After a lost connection the window asks above the picture whether to
take it again. Keys and buttons you still hold at that moment are released on the host.

The **Clipboard** menu says which way copied text may travel while you have
control:

| Setting | Meaning |
| --- | --- |
| Both ways | Both of the following. |
| To the host | Pasting over the picture, with Ctrl+V, pastes your text there. |
| From the host | What is copied on the host replaces what you copied here. |
| Off | Neither. |

Copying something on the host and pasting it there again works with every
setting. The host has no clipboard of its own, so this window remembers the text
last copied there until it disconnects. A paste on the host takes that text if
you copied it since the keyboard last came to the remote screen, or if the
setting keeps your text here. Otherwise it takes the text from here.

A paste needs some text on the clipboard here, whichever text it then takes. A
text over 1 MiB is not pasted.

The setting is kept for the next window.

## Which hosts can be watched

A host on this machine, by its port, and the hosts that `BOXER_SCREEN_HOSTS`
names, also on other machines. The variable is read when this application
starts and holds entries separated by spaces:

```text
lab=ssh://lab/127.0.0.1:8089 build=ssh://me@build.example:2222/127.0.0.1:8089
```

What follows `ssh://` is what you would give to `ssh`, so a name from your SSH
configuration works, with its user, key and jump hosts. After the slash is the
address of the headless host as that machine sees it. The headless host needs no
change: it keeps listening on its own machine only, and SSH brings the encryption
and the login.

The connection is made by the `ssh` program of this machine, which nobody can
answer questions for. Therefore:

- Connect to a new machine once in a terminal, and accept its host key there.
- Use a key from the SSH agent, or one without a passphrase.

The address this window itself is served on is refused. The runtime lists every
connection with its host, times and bytes in `keelson('streams')`, and the hosts,
with what is wrong with an entry, in `keelson('stream_endpoints')`.

A host's video is decoded by `ffmpeg`. Its location is taken from
`IMZERO2_FFMPEG_BIN`, or it is looked up in the usual places. If that ffmpeg
cannot decode what the host sends, the window says so and stops trying. Open the
host's page in a browser then and choose *mesh*, which are the drawing commands,
in the host's menu under **System**, **Video output**, or start the host with
`IMZERO2_HEADLESS_CODEC=mesh`.

## What the states mean

| State | Meaning |
| --- | --- |
| not connected | No host is watched. |
| connecting | The host has not answered yet. |
| not reachable | No host has answered yet. It is tried again until you cancel. |
| waiting | The host answered; its first picture is on the way. |
| watching | The picture is the host's screen. |
| connection lost | The connection ended, and is tried again until you disconnect. The picture is dimmed: it is what the screen was. |
| refused | The connection was refused: an unknown host key, a login, or a host that is not configured. It is not tried again by itself, because servers lock out who repeats a login. Press **Connect** to try again. |
| cannot decode | This machine's ffmpeg does not decode the host's video. |

## What to expect

- The first viewer a host has is its *active* one, also when it only watches.
  Somebody who then opens the host's page in a browser takes the session over
  there before they can operate it. This window then says *Another viewer took
  control* if it had it.
