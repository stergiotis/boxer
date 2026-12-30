---
type: explanation
audience: operator
status: draft
title: Watching a host
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Watching a host

For someone whose machine is slow, loud or full, who needs to know which
resource is short and which process uses it. Knows what CPU, memory and a
process are; need not know where the kernel keeps the figures.

The app's id and its launch name are `imztop`. It is a monitor in the shape of
`top`: one host's CPU, memory, disk, network, GPU, pressure, sensors, battery
and processor layout in the upper part of the window, its processes in the
lower. It reads nothing from `/proc` itself. It subscribes to the
system-metrics plane and folds each published bundle into about ten minutes of
in-memory history. The program that produces the bundles runs elsewhere (the
host, or an external `sysmetricsd`), so the interval in the status row is
observed, not chosen. Nothing here acts on a process: no kill, nice or signal.

Two things an agent should know before anything else. The window has an
operations catalog, listed by name on the **Operations** page, and what
those operations read is the published sample the frame drew, never this
window's view. And two pieces of state are process-wide rather than
per-window: live data frozen or flowing, and the replay session. Both are
written through one controlling window; the **Operations** page says which
refusal names that.

## The rows and the menus

The top row holds two commands and the figures that hold on every tab. **Freeze**
keeps the last sample on screen, in every window of this monitor at once; while
frozen the button reads **Go live** and a badge gives the time of the sample.
**Replay** shows the last ten minutes of stored history; the **Replay** page
covers it. Then come CPU, memory, swap when some is in use, GPU when there is
one, disk and network, with what each is made of in its hover. Disk adds the
devices the mounted file systems are on, without loop devices: a loop device is
a file on one of the others.

The status row at the foot carries what is wrong, when something is; the replay
phase; and when the sample was taken, how often one arrives, and whether they
come from inside a container.

- **View** — *Show processes under their parents*, *Clear the process filter*,
  and the smoothing of the history plots: on or off, more, less. Smoothing opens
  off.
- **Time** — *Freeze*, *Replay the last ten minutes* and *Leave the replay*.

An item that does not apply is greyed, and its hover says why.

## The panels

The upper part has nine tabs: CPU, Memory, Disk, Network, GPU, Pressure, Sensors,
Battery and Topology. The lower one has Processes and Process map. A tab can be
dragged elsewhere; `show_panel` brings one to the front once, after which your
next click wins. What each shows and how its numbers are made is on the
**Panels** page.

## The process table

The table lists the latest sample's processes, sorted by one column and
filtered by one box. The default order is by `CPU avg %`,
which is steady across brief spikes; `CPU now %` is the last interval's value.
The column that gives the order is tinted, up to one full core. A cell's hover
gives the whole of a command line that is cut. The other sort keys are memory, PID, user, name
and the two I/O rates; a header click on the current key flips the
direction. The check box *Under their parents* nests children under parents.

The filter is a regex battery: space-separated, case-insensitive RE2 tokens
that must all match the process name or its command line. A token that
does not compile matches literally, and a line under the box says so, so a
row is not read as a regex result when it is not one. The box commits on
every keystroke, so a `set_proc_view` command while someone is typing in it
is a conflict rather than a race.

## Where the history goes

The in-memory window is what the plots and `get_history` cover. Stored
history exists only where `sysmetricsd --tee` has run; it lands in
`boxer.facts`, and reading more than the window is SQL over that table in
play, not an operation here. Replay reads it back from the same table.
