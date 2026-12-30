---
type: adr
status: proposed
date: 2026-12-30
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0445: Watching a headless host from a window — the video lane, decoded by an ffmpeg process

## Context

A headless host serves its screen over the carrier of
[ADR-0024](./0024-imzero2-remote-access-browser-viewer.md), and a browser is
the way to see it. A window of a keelson host could not show one. The Go client
of the carrier, `carrierclient`, drives a host and ignores its video.

The carrier offers two pictures of a screen: video, and the drawing commands of
the mesh lane. Mesh is exact but takes several times the bandwidth and comes in
bursts.

## Decision

### SD1 — A library holds the session, the app is a window on it

`carrierwatch` connects, follows the stream, connects again after a loss and
keeps the newest picture. It draws nothing, so another window can be built on
it. `apps/remoteview` is an address, a state and a picture.

### SD2 — Video, decoded by an ffmpeg process

`videodecode` feeds access units to `extbin.Ffmpeg` and reads RGBA pictures
from it: H.264, VP9, AV1 and AV1 4:4:4. Decoding is software only. The same
program already encodes on the host, and nothing is linked into the binary.
Before a codec is used, a short stored stream shows that this ffmpeg decodes
it. A host that sends mesh is reported as such.

### SD3 — Every unit is decoded, and an error starts over

A picture refers to the ones before it, and a lone viewer is sent one keyframe.
So every unit is decoded in order, also while the window is hidden; only
drawing skips pictures. A gap, a decoding error or fifteen seconds without a
sign of life end the connection, and connecting again brings a keyframe. A new
hello starts a new decoder. Pausing the window ends the session.

### SD4 — It watches, on this machine only

The window sends no input. It accepts loopback addresses only, since the
carrier has neither encryption nor a login, and refuses the address it is
itself served on. The carrier has no role for a client that only watches: the
first to connect is the active one, and a person who comes later takes the
session over in the browser.

Input came with [ADR-0446](./0446-operating-a-headless-host-from-a-window.md),
and other machines, over SSH, with
[ADR-0447](./0447-connections-to-named-endpoints-as-a-capability.md).

## Surfaces

| Surface | Change | Moves with it |
| --- | --- | --- |
| `carrierclient` | `Config.DecodesVideo`, `Client.Next`, `Message`, `ErrSilent` | existing drivers are unchanged |
| `carrierwatch`, `videodecode` | new packages | |
| `apps/remoteview` | new app; `BOXER_REMOTEVIEW_ADDRESS` | app lists, environment catalogue |
| host's software lanes | VP9 and AV1 without look-ahead | `verify-ffmpeg-lanes.sh`, `bench-ffmpeg-lanes.sh` |
| `scene` | service `remotehost`, a second host | |

The wire is unchanged.

## Alternatives

- **The mesh lane.** It needs no decoder, but its bandwidth is the reason to
  look for another way.
- **A decoder in the Rust client.** One copy of the pixels fewer, and possibly
  hardware decoding, for a native library linked into every client.
- **Decoding in Go or WebAssembly.** No external program, and no maintained
  decoder for all four codecs.

## Consequences

- A picture crosses two pipes and is uploaded whole, so the cost grows with the
  screen's area and not with what changed on it. Converting a 1280×800 picture
  for drawing took about 1 ms on one machine; a 4K screen was not measured.
- The machine needs an ffmpeg with the decoders, the `ivf` demuxer and the
  `rawvideo` encoder and muxer.
- The picture can only be as recent as what the host's encoder releases. An
  encoder that looks ahead shows an old screen, most visibly on one that
  changes rarely. The host's software lanes for VP9 and AV1 did; they now run
  without look-ahead, and a test holds every software lane to it.

## Deferred

- Input: [ADR-0446](./0446-operating-a-headless-host-from-a-window.md).
- Other machines:
  [ADR-0447](./0447-connections-to-named-endpoints-as-a-capability.md), which
  also moves the connection out of the window.
- An operations catalog and a launch configuration, until something besides a
  person opens the window on a host.

## Verification

The tests of `videodecode` require each picture before the next unit is sent,
and the end of the process on damage, for all four codecs. Those of
`carrierwatch` run against a fake carrier: a loss, a gap, a new hello, a host
without video, a silent one. The scene of `apps/remoteview` watches a second
host.

## Status

Proposed 2026-12-30.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.

## References

- [ADR-0086](./0086-imzero2-active-passive-viewers-and-roster.md): roles and
  takeover.
- [ADR-0243](./0243-imzero2-native-windows-viewer.md): an earlier native viewer
  for Windows.
