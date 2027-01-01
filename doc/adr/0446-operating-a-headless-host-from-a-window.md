---
type: adr
status: proposed
date: 2026-12-30
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0446: Operating a headless host from a window — an input area that hands its events to Go

## Context

The remote viewer of
[ADR-0445](./0445-watching-a-headless-host-from-a-window.md) shows a headless
host's screen and sends it nothing. Operating the host needs every key, typed
text, paste, pointer movement, button and wheel step over the picture, in the
order they happened. The wire has messages for all of them
([ADR-0024](./0024-imzero2-remote-access-browser-viewer.md),
[ADR-0242](./0242-imzero2-session-and-stream-lifetimes.md)), and the host turns
them back into egui events.

Go cannot collect them today. A widget can take a declared set of keys
([ADR-0177](./0177-imzero2-focus-scoped-keyboard-capture.md)) and the wheel
([ADR-0140](./0140-imzero2-hover-scoped-wheel-capture.md)), and a canvas reports
its pointer. These arrive in separate registers, so the order between them is
lost, and typed text is not among them. The console of
[ADR-0359](./0359-egui-console-a-terminal-widget-over-a-vendored-vt-core.md) does
take text and pastes in order, but turns them into terminal bytes.

## Decision

### SD1 — One widget, one ordered list of events

A new block, the *input area*, lies over whatever its body draws and draws
nothing itself. It takes the events meant for it out of egui's queue and reports
them to Go as rows of one register: the widget, a kind, and the kind's values.
The rows keep egui's order, also between keys and pointer. It knows nothing of
the carrier; positions are points from its own corner, and scaling them to the
remote screen is Go's work. Go gives it a name for the accessibility tree and
the cursor the remote screen asks for.

| Kind | Carries |
| --- | --- |
| key | egui's name of the key, pressed or released, repeat, modifiers |
| modifiers | the ones now held, when they change without another key |
| text, paste | the text |
| copy, cut | nothing: egui reports them instead of the key |
| pointer | position; button and edge where there is one; modifiers |
| gone | the pointer left |
| wheel, zoom | the step and its unit; the factor |
| focus | gained or lost |

### SD2 — What it takes, and when

- **Keys, text and pastes** while it has keyboard focus and the native window
  does too. A press focuses it from that press on, and is reported as well. It
  keeps Tab, the arrows and Escape, as the console does.
- **The pointer** while it is over the area, nothing lies on top and no other
  widget is being dragged. A press inside keeps the pointer until the button is
  up, so a drag may leave the area.
- **The wheel** while the pointer is over it and it has focus. Without focus the
  wheel scrolls what is around it.

### SD3 — Some keys stay local

The shell's Alt chords are taken before any widget runs, so they stay local. F1,
F2, F8 and Ctrl+Enter belong to the window's runtime and the area leaves them.
The remote application therefore cannot be sent these keys. A menu that sends
one is deferred until somebody misses it.

### SD4 — Nothing stays pressed

A key or button that the remote believes held is the typical failure of remote
input. These rules prevent it:

- The area remembers what it reported as pressed. A release without a reported
  press is dropped, as after a chord that stayed local.
- Losing focus is reported once and nothing else is invented; the host releases
  what is held on that message (ADR-0242 SD2).
- An area that a frame does not draw, because its tab or window is hidden, has
  lost the keyboard and the pointer. The client reports that in the next frame,
  so Go reads the rows also in a frame that leaves the area out.
- Giving up control sends the loss of focus first.
- The host starts its stream anew when a viewer comes or goes and when its size
  changes. The area stays over the last picture until the new stream has one,
  so that this is not a loss of the keyboard.

A connection that ends is handled by the host in the same way.

### SD5 — The session sends, and only while in control

`carrierwatch` gains a way to send. A window starts by watching. A switch,
**Control**, asks for the active place if another viewer has it, and input is
sent only while the host's roster says that this viewer is active. If somebody
takes the session, the switch goes off and says so; it does not take it back.
Connecting again after a loss does not switch it on again. What the person types
then goes nowhere, which the switch alone does not make plain, so the window asks
above the picture whether to take control again.

Sending does not block the frame. Events wait in a queue that one goroutine
writes. Consecutive movements are joined to the last one; nothing else is ever
left out. A queue that reaches its bound ends the connection, because dropping
a key and going on would be worse.

### SD6 — The clipboard goes both ways, and the person sets which

A setting beside the switch says which way copied text may travel: *Both ways*,
which is the default, *To the host*, *From the host*, or *Off*. It is kept for
the next window. A stored value that a build does not know reads as *Off*.

- **To the host** happens only on a paste over the picture: the local
  clipboard's text goes as the wire's clipboard message, in its place among the
  keys. No key is sent for it, since a client on the host's own desktop would
  see none either.
- **From the host** happens whenever something is copied there, which the host
  tells its active viewer. The text is taken only while in control and written
  through the clipboard broker
  ([ADR-0317](./0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md)),
  which records it with the remote screen as its source.

The host has no clipboard of its own, so the window remembers the text last
copied there, in memory and for one session, whatever the setting. A paste there
takes it if the keyboard stayed on the remote screen since the copy, or if the
setting keeps the local text here. Otherwise it takes the local text: what is
copied elsewhere on this machine is not reported, and may be newer. The status
row says when the setting stopped a paste or made it take the host's text. The
desktop reports a paste only when its clipboard holds text, so one with an image
or nothing on it pastes nothing.

Copy and cut are sent as Ctrl+C and Ctrl+X; the host makes a copy or a cut of
them again.

### SD7 — The remote screen keeps its size unless asked

An active viewer may resize the host's screen, for everyone who watches it. This
one scales the picture instead, as when watching, until the person chooses
**Resize the host**. Then, while in control, it asks for a screen of its pane's
size and its own pixels per point, so that the picture is drawn pixel for pixel.
It asks once the pane has kept its size for 0.3 seconds, because each change
starts a new stream, and once per size, because the host may give another one.

Choosing otherwise while in control gives the host the size it had before. If
control ends another way, the size stays: it is the next viewer's to set. The
choice is not kept for the next window.

## Surfaces

| Surface | Change | Moves with it |
| --- | --- | --- |
| egui2 IDL | the input area, one fetcher | generated bindings, interpreter dispatch, fingerprint, both clients rebuilt |
| `StateManager` | the area's rows per widget, and scripted rows for tests | `Sync` order |
| `carrierclient` | two senders that may run beside a reader | |
| `carrierwatch` | control, sending, role changes, the cursor, the host's copies | |
| `wscarrier.rs` | the encoder starts again for a viewer that came after its only key frame | |
| `apps/remoteview` | the Control switch, the size in the View menu, the area over the picture, the clipboard setting as a persisted key, the capability to write the clipboard | help, its scene |

The wire is unchanged.

## Alternatives

- **Combine the existing captures.** No Rust for the pointer and wheel, but no
  text, and the order between a click and a key is lost.
- **Extend the console widget.** It takes the right events, but its core would
  have to be absent, and it reports bytes for a terminal.
- **Send from Rust.** The client would open the connection itself, with one
  frame less delay, and a second owner of a connection that Go holds.
- **Control from the start**, as the browser does for the first viewer. Fewer
  clicks, and a window left open could type into a host by accident.

## Consequences

- An event reaches Go one frame after it happened. The answer is a new picture,
  so a key is seen after about two local frames plus the host's frame, encoding
  and decoding. The verification gives the second part.
- Composed input (IME) has no message on the wire and does not work. Dead keys
  that the system resolves to text do.
- While in control, a host can replace the local clipboard at any time. The text
  has no label, because the carrier's message has none, so labelled text that is
  copied on the host arrives as plain text. *To the host* and *Off* prevent it.
- Every application gets a widget that can take all keyboard input inside its
  own window. It can take none of another window's.
- What is typed crosses the connection as it is. For other machines the
  encryption and the login are SSH's
  ([ADR-0447](./0447-connections-to-named-endpoints-as-a-capability.md)).

## Verification

- Rust tests on the area with scripted passes: the order between kinds, the drag
  that leaves, the release without a press, the keys that stay local, the loss of
  focus, and that nothing it took reaches a neighbour.
- Go tests of `carrierwatch` against the fake carrier: no input while passive,
  joined movements, a takeover, a new connection, a full queue.
- An integration test with two hosts: over the picture the viewer types, pastes,
  copies back and clicks **Greet**; a second connection takes the session, which
  ends the viewer's control, and reads the result from the host's widget tree.
- An integration test of SD7 at 1 and 1.25 pixels per point: no resize without
  control, a size that stays, one that follows a dragged window, and the way
  back.
- An integration test that types on while another viewer comes.
- The delay from a button's edge to the changed picture, measured on 2026-12-30
  between two processes of one machine at 30 frames a second, 40 edges each,
  while the machine was busy with other work: a median of 53 ms for VP9, 56 ms
  for H.264 and 61 ms for AV1, and 79 to 89 ms at the 90th percentile. The local
  window's own frames come on top and are not in these numbers.
- A viewer that connects within a frame of the last one leaving gets a picture.
  The measurement found that it did not: a lone viewer's encoder sends one key
  frame, and the host had not seen the change of viewers.

## Status

Proposed 2026-12-30.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
