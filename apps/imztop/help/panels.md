---
type: reference
audience: operator
status: draft
title: Panels and their methods
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Panels and their methods

What each dock tab shows, and where a number is derived rather than read,
how. A collector that failed in the latest sample is listed by
`get_overview` under `Errors`, its panel gives the error, and the problem chip
in the status row carries one warning naming the failed domains.

## CPU

The 1-, 5- and 15-minute load averages, the number of logical CPUs, the package
power in watts where the collector reports it, and the model. Below them the
busy share of all CPUs together over time. Then a heat map with one band per
logical CPU, the first at the bottom, and one column per sample, 600 columns wide
(ten minutes at one sample a second). The busy end of its colours is the one
that stands off the ground: dark under the light theme, bright under the dark
one. The process map and the topology use the same colours.

*Spread* holds two distribution summaries, each a t-digest with an inspector
behind its chip: *Across CPUs, now* answers whether some cores are hot while
others idle, and *All CPUs, over the plot* is the spread of the total over the
in-memory window. A grid with one small plot per logical CPU ends the pane.

## Topology

The CPU as nested boxes, package → cache → core → thread, from the sampled
topology; drag a box to drill in, hover for details. *Colour* chooses
what the colour encodes, `load` or `freq` (`set_topology_dim`).

## Process map

The process tree as a treemap: processes nested parent → child, each box
sized by `rss`, `cpu` or `io` as *Box size* chooses (`set_procmap_metric`),
and coloured by its share of all CPUs. It follows the filter of the process
table.

## Pressure

Linux PSI (Pressure Stall Information): the share of wall time tasks spent
stalled on CPU, memory or IO, averaged over 10, 60 and 300 s windows. *some*
is at least one task stalled; *full* is every non-idle task stalled, a
strong saturation signal. CPU has no meaningful full line, so only its some
row is shown. When the kernel was built without `CONFIG_PSI` or booted with
`psi=0` the panel says so and `get_overview` reports `PSIAvailable` false.

## Memory

Used, free, cache and buffers in figures; RAM used as a bar in the accent colour and swap used in the warning colour,
because any non-trivial swap activity is a sign of RAM pressure; history of
memory used below.

## Battery

Each battery as a bar of its charge, tinted low below 20%, with its name and
state (charging, discharging, full), and the mains supplies; a sentence says
when no battery was found. The charge
history is the `battery` series of `get_history`, not a plot here.

## Sensors

Temperature sensors with their critical thresholds where known; a sentence says
when there are none. Empty in replay with a note, because the tee does not store this kind.

## Disk and Network

Disk: how busy each device is and what it reads and writes, then the history
plot, then each mount's used space as a bar over its total. The devices are those
the mounted file systems are on; idle loop devices are counted, not listed.
Network: *Interface* (`select_interface`) picks whose rates and addresses are
shown, around the history plot. Both plots are of the same kind: one thin line per device or interface and the two
summed series as thick lines (only the device's when there is one), with the axis ticks scaled to the sums and
labelled in KiB/s, MiB/s or GiB/s by their size. The
keyed history families `disk_read:`, `disk_write:`, `net_rx:` and `net_tx:`
are what `get_history` reads per device or interface, beside the summed
`disk_read`, `disk_write`, `net_rx` and `net_tx`.

## GPU

Per device: name, busy percentage, memory used and total, power, temperature
and clock where reported, with busy history
as the `gpu_busy:` family.

After the clock stands what holds it down, where the driver counts it: *held
down by power* is the package's power limit, and *held down by heat* a
temperature limit. More power or better cooling raises the clock
accordingly. Only the driver of AMD's integrated GPUs of the Strix
generation is read for this. No note means that the driver counted no limit
since the last sample, which is not proof that there was none: a power
profile that keeps the CPU low is not counted. A replay does not show it,
since recorded samples do not hold it.

## Processes

The table on the **Watching a host** page. Two of its columns are
derived:

- `CPU now %` is the process's CPU over the last sampler interval, 100 being one
  core.
- `CPU avg %` is that value smoothed by an exponentially weighted moving
  average whose time constant is 1.5 s. The per-sample weight is
  `α = 1 − exp(−Δt / τ)` with Δt the observed cadence, so a step from 0 to
  100% reaches about 63% of its new value 1.5 s later at any sampling rate.
  The smoothing state is keyed by PID and process start time, so a new
  process that lands on a reused PID does not inherit the dead one's value;
  it is rebuilt from the current sample each tick, so a process that
  disappears falls out of it. `CPU avg %` is the default sort key, chosen
  because it keeps the row order stable across brief spikes; `cpu_raw` is
  there when the spike is the point.

The I/O columns come from `/proc/[pid]/io`; a process whose rate could not
be read sorts below every measured one and carries `IOKnown` false in the
catalog.

## The availability strip

Drawn in replay under the transport row; its method is on the **Replay**
page. It is a timeline, not a plot: the bands are the stretches the
coverage query returned, the rug's intensity is mean CPU busy per bin
divided by 100, and nothing is interpolated between bins.

## What is smoothed and what is not

The smoothing in the **View** menu acts on the history plots only,
draws the raw series faintly underneath, and opens off. The average in
`CPU avg %` is always on and is the only smoothing the process table applies. PSI's
averages are the kernel's own.
