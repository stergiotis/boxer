---
type: adr
status: accepted
date: 2026-12-23
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-23
---

# ADR-0435: The desktop keeps warnings in sight and puts the runtime's readings in a System menu

## Context

The desktop drew a status bar along its bottom edge. It showed the run id,
whether the facts store, the bus, the file broker, the data sets and the app
state were up, what a frame cost, the spread of the frame rate, and the codec
of a remote stream. The bar was too long for a small desktop: at 1000 points
its last items were cut off, and a warning about the audit trail pushed out
even more.

Nearly all of it is for the person who builds or runs the system. Someone at
work in a window does not need it, and keelson-ux U6 keeps such instruments out
of the first row. A few states do concern that person: the audit trail is not
being kept, agents act without asking, or an agent's marks are on the screen.

## Decision

### SD1 — What concerns the person stays in sight

**Warnings are in the bottom row.** The row is drawn only while there is a
warning or while the frame times of SD2 are on. Otherwise its height belongs to
the windows.

**The rest is in the top bar:** what waits on the person and, after it, how
many marks agents have on the screen, while there are any. The count opens a
menu that clears all marks, or one agent's when several have drawn. It replaces
the count in the status bar and the item in the desktop's *Window* menu.

### SD2 — Everything else is in a System menu

The desktop's menu bar has a **System** menu, for everyone and on every host.

- It says in words how each service stands. A line opens the capability
  inspector on that service.
- It names the codec in use and opens the video output settings.
- **Show frame times** turns the frame readings on in the bottom row, for the
  session. They are a row because they are read while doing something else, and
  a menu would have to stay open.

## Alternatives

- **Hide the bar by a setting or by role.** There would be two desktops to keep
  working, and a newcomer would be the one asked to choose.
- **Let the bar wrap, or shorten its items.** It would fit, and still put the
  builder's readings in front of every reader.
- **Warnings in the top bar.** The audit-trail warning is a sentence. Beside the
  menus it does not fit a desktop 900 points wide.
- **Agents' marks in the bottom row**, as first built. The first mark takes a
  row from the windows just as an agent points at something in one of them.

## Consequences

- The windows lose one row at the bottom edge when the first warning comes, and
  get it back when the last one goes.
- Clearing marks takes two clicks, where the status bar took one.
- The frame times take two clicks after each start. A launch setting waits for
  someone who measures often.
- A scene can no longer find the bottom edge by the status bar's run id.

## Status

Accepted 2026-12-23.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0088](./0088-imzero2-runtime-codec-pipeline-and-viewer-capabilities.md):
  the codec control.
- [ADR-0297](./0297-inscribe-an-overlay-agents-annotate-the-desktop-through.md):
  agents' marks and how they are cleared.
- ADR-0416 (proposed): the same move for a window's own instruments.
