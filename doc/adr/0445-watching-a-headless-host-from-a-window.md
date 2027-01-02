---
type: adr
status: proposed
date: 2026-12-30
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0445: Watching a headless host from a window — video through an ffmpeg process, or the host's own meshes

## Context

A headless host serves its screen over the carrier of
[ADR-0024](./0024-imzero2-remote-access-browser-viewer.md), and a browser is
the way to see it. A window of a keelson host could not show one. The Go client
of the carrier, `carrierclient`, drives a host and ignores its video.

The carrier offers two pictures of a screen: video, and the drawing commands of
the mesh lane ([ADR-0128](./0128-imzero2-mesh-draw-stream-codec-lane.md)). Mesh is
exact but takes several times the bandwidth and comes in bursts. A host sends
one of them, to all its viewers.

The window's own host may be headless too. A video shown there is decoded and
encoded a second time. The meshes of the inner screen are the kind of thing the
outer host sends anyway.

## Decision

### SD1 — A library holds the session, the app is a window on it

`carrierwatch` connects, follows the stream, connects again after a loss and
keeps the newest picture. It draws nothing, so another window can be built on
it. `apps/remoteview` is an address, a state and a picture.

### SD2 — Video by default, decoded by an ffmpeg process

`videodecode` feeds access units to `extbin.Ffmpeg` and reads pictures from it:
H.264, VP9, AV1 and AV1 4:4:4. Decoding is software only. ffmpeg hands over the
luma and chroma planes, and this process converts them to RGBA on several cores,
beside the decoding of the next picture. The same
program already encodes on the host, and nothing is linked into the binary.
Before a codec is used, a short stored stream shows that this ffmpeg decodes
it.

The window does not change what a host sends by itself. A host sends video
unless it was set otherwise, so video is what a person gets who chooses nothing.

### SD3 — Every unit is decoded, and an error starts over

A picture refers to the ones before it, and a lone viewer is sent one keyframe.
So every unit is decoded in order, also while the window is hidden; only
drawing skips pictures. A gap, a decoding error or fifteen seconds without a
sign of life end the connection, and connecting again brings a keyframe. A new
hello starts a new decoder. Pausing the window ends the session.

The viewer tells the host of every picture it has, so that the host does not
encode faster than this machine decodes
([ADR-0242](./0242-imzero2-session-and-stream-lifetimes.md), SD6 under Updates).

### SD4 — It watches, on this machine only

The window sends no input. It accepts loopback addresses only, since the
carrier has neither encryption nor a login, and refuses the address it is
itself served on. The carrier has no role for a client that only watches: the
first to connect is the active one, and a person who comes later takes the
session over in the browser.

Input came with [ADR-0446](./0446-operating-a-headless-host-from-a-window.md),
and other machines, over SSH, with
[ADR-0447](./0447-connections-to-named-endpoints-as-a-capability.md).

### SD5 — The meshes of a host are spliced into the window

`carrierwatch.MeshScreen` keeps the whole state of the inner screen in Go: its
textures and the meshes of its newest frame. The node `meshScreen` brings the
client what changed since the revision it holds. The client keeps the textures
as its own and paints the meshes as shapes of the window, moved to their place
and clipped to it. They then take the way of everything else the window draws,
to a display, a video encoder, or the mesh lane of the outer host.

A client that lacks the revision an update starts from says so on the register
of starved textures and gets everything again. That covers a hidden window and
one that shows another session. What waits for a hidden window is bounded by the
size of the textures.

Shapes a host paints with a callback are missing, as they are for a browser on
this lane.

### SD6 — The viewer in control may ask for the other lane

`SessionControl.SetLane` asks a host for meshes or for video. It is honoured
from the active viewer only and holds for the host, like a resize: every viewer
gets the lane, and it stays when the viewer leaves. The request may name a video
codec. Without a name the host chooses: the one it sent last, else the first it
can encode. It answers with a new hello, or not at all if it cannot encode what
is asked for. A host from before the message ignores it. The window says when no
answer comes.

The hello lists the video codecs the host can encode, so a window offers no
others. An empty list, which an older host sends too, offers none.

The window offers the choice in its *View* menu and recommends meshes for fast
connections only.

### SD7 — The viewer says what it decodes

The host's own codec control
([ADR-0088](./0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md))
accepts only what its active viewer reports it can decode. `carrierwatch` tries
each codec once per session, in the background after the first stream began, and
reports the result whenever it becomes the active viewer. It reports meshes as
decodable always. A codec that fails the trial cannot be chosen in the window,
because a stream in it would end the watch.

## Surfaces

| Surface | Change | Moves with it |
| --- | --- | --- |
| `carrierclient` | `Config.DecodesVideo`, `Client.Next`, `Message`, `ErrSilent` | existing drivers are unchanged |
| `carrierwatch`, `videodecode` | new packages | |
| `input.proto` | `SessionControl.set_lane`, `SessionHello.video_codecs` | the generated Go and Rust types; the browser viewer sends and reads neither |
| `input.proto` | `SessionControl.frame_shown` | the generated types, the carrier, the browser viewer |
| bindings | node `meshScreen` | generated code, `mesh_screen.rs` |
| `apps/remoteview` | new app; `BOXER_REMOTEVIEW_ADDRESS` | app lists, environment catalogue |
| host's software lanes | VP9 and AV1 without look-ahead | `verify-ffmpeg-lanes.sh`, `bench-ffmpeg-lanes.sh` |
| `scene` | service `remotehost`, a second host | |

The mesh lane itself is unchanged. The browser viewer only gained the reports.

## Alternatives

- **The mesh lane only.** It needs no decoder, but its bandwidth rules it out
  for a slow connection.
- **Video spliced into video.** An outer video would have to carry the inner
  one's blocks unchanged. The codecs allow that only for fixed tiles, with the
  same settings on both sides, and nothing may be drawn over them.
- **A lane for each viewer.** A slow and a fast viewer would each get what suits
  them. The host would encode and send meshes at the same time, and the carrier
  has one lane throughout. Not needed while a host has one viewer at a time.
- **Choosing the lane automatically.** The window knows neither the connection's
  speed nor who else watches.
- **A decoder in the Rust client.** One copy of the pixels fewer, and possibly
  hardware decoding, for a native library linked into every client.
- **Decoding on the graphics card, or on several threads.** Decoding is about
  3 ms of the time above. VAAPI took 4.7 ms with the picture brought back to
  memory, which the window needs. Threads that do not delay a picture share its
  slices or tiles, and the H.264 of a host has one slice per picture.
- **Decoding in Go or WebAssembly.** No external program, and no maintained
  decoder for all four codecs.

## Consequences

- A picture crosses two pipes and is uploaded whole, so the cost grows with the
  screen's area and not with what changed on it. This holds for video only.
  The pipe from ffmpeg is the largest part of it, which is why it carries planes:
  for 4:2:0 they are three eighths of the size of RGBA. On one machine, with four
  pictures on their way, a 3774×1700 H.264 stream took 4 ms per picture instead of
  12, 8 instead of 12 on four cores, and 13 instead of 15 on two.
- The machine needs an ffmpeg with the decoders, the `ivf` demuxer and the
  `rawvideo` encoder and muxer.
- The picture can only be as recent as what the host's encoder releases. An
  encoder that looks ahead shows an old screen, most visibly on one that
  changes rarely. The host's software lanes for VP9 and AV1 did; they now run
  without look-ahead, and a test holds every software lane to it.

- Meshes cost bandwidth. Measured on one machine at 30 frames per second, two
  hosts in a row, with two applications:

  | | Video (VP9) | Meshes |
  | --- | --- | --- |
  | Start | 14 kB | 1,070 kB |
  | Typing | 7 kB/s | 65 kB/s |
  | Dragging a small window | 28–39 kB/s | 480 kB/s |
  | Dragging a dense one | 280 kB/s | 3.4 MB/s |
  | At rest | nothing | nothing |

- Splicing gains little time: from a key press to the outer viewer took 101–106 ms
  with meshes on both hosts and 114–122 ms with video on both. The outer host's
  processor time while dragging fell to about a quarter.
- A video shown on an outer host that sends meshes is the worst pairing: every
  picture crosses as uncompressed pixels, 30 MB/s for typing. The other three
  pairings do not have this.
- The spliced screen is the host's own to within rounding: 24 of 400,000 pixels
  differed by more than 8 of 255, by 13 at most.

## Deferred

- Compressing the mesh lane, and measuring either lane on a slow connection.

- Input: [ADR-0446](./0446-operating-a-headless-host-from-a-window.md).
- Other machines:
  [ADR-0447](./0447-connections-to-named-endpoints-as-a-capability.md), which
  also moves the connection out of the window.
- An operations catalog and a launch configuration, until something besides a
  person opens the window on a host.

## Verification

The tests of `videodecode` require each picture before the next unit is sent,
and the end of the process on damage, for all four codecs. Those of
`carrierwatch` run against a fake carrier: a loss, a gap, a new hello, a change
between video and meshes, a silent host, meshes that do not hold together, and a
renderer that falls behind. The scene of `apps/remoteview` watches a second host
on both lanes. Its integration tests operate a host on each, compare the spliced
screen with the host's own capture pixel by pixel, also in a second session,
change the lane in both directions, and change the codec in the window and in the
host's own control.

## Status

Proposed 2026-12-30. Revised 2026-12-31, before acceptance: SD5 and SD6 are new,
and a host that sends meshes is shown instead of reported. Revised 2027-01-01,
before acceptance: a viewer can name the codec, SD7 is new, and the viewer
reports the pictures it has.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.

## References

- [ADR-0086](./0086-imzero2-active-passive-viewers-and-roster.md): roles and
  takeover.
- [ADR-0088](./0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md): the codecs and their
  choice on the host.
- [ADR-0243](./0243-imzero2-native-windows-viewer.md): an earlier native viewer
  for Windows.
