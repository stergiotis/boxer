---
type: adr
status: proposed
date: 2026-12-23
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0435: The desktop keeps warnings in sight and puts the runtime's readings in a System menu

## Context

The desktop drew a status bar across its foot: the run id, whether the facts
store, the bus, the file broker, the data sets and the app state were up, what
a frame cost in Go and in the host, the frame rate's spread, and the codec of a
remote stream. The bar was longer than a small desktop is wide, so at 1000
points its last items were cut off, and an audit-trail warning, when there was
one, took the room of the rest.

Nearly all of it is the builder's: a person at work in a window does not need
it, and keelson-ux U6 keeps such instruments out of the first row. A few states
are the person's: that the audit trail is not being kept, that agents act
without asking, that an agent's marks are on the screen.

## Decision

### SD1 — Warnings are always in sight, and alone

The bottom row is drawn while there is a warning, an agent's mark, or the
frame times of SD2, and not otherwise; its height is then the windows'. What
waits on the person stays in the top bar.

### SD2 — The rest is the System menu's

The desktop's menu bar has a **System** menu, for everyone and on every host.
It says in words how each service stands, and a line opens the capability
inspector on it, as the bar's segments did. It opens the video output settings
and names the codec in use, and **Show frame times** turns the frame readings
on in the bottom row for the session. They are a row and not menu items
because they are read while something else is being done.

## Alternatives

- **Hide the bar by a setting or by role.** Two desktops to keep working, and
  the person who has just arrived is the one asked to choose.
- **Let the bar wrap, or shorten its items.** It would fit, and still put the
  builder's readings in front of every reader.
- **Warnings in the top bar.** The audit-trail warning is a sentence, and
  beside the menus it does not fit a 900-point desktop.

## Consequences

- The desktop's usable height changes when the first warning comes or the last
  one goes, by one row, at the bottom edge.
- A scene that finds the bottom edge by the bar's run segment has to look for
  something else.
- The frame times take two clicks after each start. Someone who measures often
  may want a launch setting; none is added until they do.

## Status

Proposed 2026-12-23. The person agreed to what stays in sight and what moves
to a menu on 2026-12-22; the record itself awaits review.

## References

- [ADR-0088](./0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md) — the codec control
- [ADR-0297](./0297-inscribe-an-overlay-agents-annotate-the-desktop-through.md) — agents' marks and their row
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md) (proposed) — the same move for a window's own instruments
