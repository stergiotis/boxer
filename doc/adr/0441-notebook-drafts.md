---
type: adr
status: proposed
date: 2026-12-27
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0441: A closed notebook window leaves its unsaved notebooks as drafts

## Context

What a closed notebook window keeps is a launch configuration, which the window
host bounds at 64 KiB
([ADR-0148](./0148-app-workingsets.md)).
[ADR-0433](./0433-one-notebook-window.md) §SD10 recorded the bound and left a
store to an ADR of its own. Two kinds of work were lost with a window:

- **a long notebook.** A text over the bound was not kept, and only the log said
  so.
- **the ones set aside.** Opening another notebook sets an edited one aside for
  *Open edited*; those went with the window. Of two windows, only the one
  closed last was remembered.

## Decision

### SD1 — A draft is a launch configuration in the app's own state

When a window closes in which the person did something, each notebook that holds
work nothing else holds is written to the app's persist store
([ADR-0026](./0026-app-runtime-and-capability-subjects.md) §SD6): the one on screen,
the ones set aside, and one still waiting for its snapshot. A draft is the same
`notebookLaunch` record a launch carries, with up to 1 MiB of changes, so
opening one takes the path every hand-over takes. Results are not kept.

The window host's own record stays as it is and names the draft beside the text
(`notebookLaunchDraft`); where the text does not fit, it names the draft alone.

### SD2 — An id stands for one text, and a window owns what it took

A draft is never changed. A window that opened one writes a new draft when it
closes and removes the old one afterwards, in that order, so a store that fails
between the two leaves one too many and not one too few. A draft whose text was
stored since is removed and not written again. A draft that could not be opened
is not owned, and stays.

A draft one window has open is not offered by the other windows of the process.

### SD3 — *Open edited* lists them, for the person and an agent

They follow the ones the window itself set aside, with the time they were left.
`list_edited` marks them `ClosedWindow`, and `open_edited` brings one back.

### SD4 — Bounded at thirty

The one left longest ago goes when there are more.

### SD5 — Deferred

- **Keeping while the window is open.** A crash of the host loses what the last
  close did not write. Trigger: a loss that is reported.
- **Removing a draft by hand.** Trigger: a list that is in the way before the
  bound clears it. The app-state window clears all of an app's state.
- **Two hosts over one store.** Their windows do not see each other's open
  drafts, and two closes at the same moment can drop an entry of the list.

## Alternatives

- **A larger launch configuration.** The bound is every app's, and it would not
  have kept the ones set aside.
- **`docstore`.** It is a gate for documents that become launcher entries: it
  parses, names by slug and mints. A draft may not even parse.
- **The lading store.** Publishing asks for a tier and a time to live, which is
  right for a report and too much for something half written.

## Consequences

- Closing a window writes to the store on the render goroutine, bounded at five
  seconds as a whole. The host's own record is written there too.
- Removing a draft hides it and does not erase it: the store appends, and the
  earlier row stays in the table with the notebook's text, as the host's own
  records do.
- The scenes and captures of a headless host hold state in memory, so they do
  not touch a person's drafts.

## Verification

`TestWhatAClosedWindowHadIsBroughtBack` follows drafts through five windows,
`TestALongNotebookSurvivesItsWindow` a text over the bound with a store that
fails to read and then to write, and `TestTheOldestDraftGoesFirst` the bound.
The scene `13_drafts` closes a window on a real host and brings a notebook back
in the next.

## Status

Proposed 2026-12-27.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
