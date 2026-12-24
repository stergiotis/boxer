---
type: explanation
audience: operator
status: draft
title: Watching the Go runtime
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Watching the Go runtime

For someone who builds or runs this program and sees it use too much memory or
stutter, and who needs to know whether its heap, its garbage collector or its
scheduler is the cause. Knows Go; need not know `runtime/metrics`.

The app's id and its launch name are `imzrt`. It shows the Go runtime of the
process it runs in, read through `runtime/metrics` and drawn as sliding-window
plots. It changes no runtime tunable (ADR-0061). What it shows is this process's
own telemetry, which the introspection tables also carry for other consumers;
its operations catalog, on the **Operations** page, lets an agent read the
latest sample and the view and set the interval, the freeze, the smoothing and
the tab through the same handlers the controls use. The one act it performs on
purpose is on the **Profiles** tab, which has its own page.

## One sampler for the process

There is one Go runtime per process, so there is one sampler: a goroutine
that reads the collector every interval and publishes a snapshot every
imzrt window draws. It keeps recording while every window is hidden, and
two windows show the same history. The default interval is one second, and
the history window is ten minutes. The **Time** menu offers intervals from
100 ms to a minute; `set_interval` takes any in that range. A shorter interval costs more of
what the plots show, because sampling runs inside the process it measures;
a longer one smooths the plots and misses short spikes.

**Freeze** stops the sampler for every imzrt window; the plots hold their
last sample, and **Go live** restarts it. While frozen the collector is not
read at all, so the dashboard's own cost drops to its rendering. Pause, the
host's act on one window, is a different thing and leaves the sampler
running.

The top row also has the figures that hold on every tab: heap, allocation rate,
collections, goroutines and the p99 scheduling latency. The **View** menu smooths
the rate and latency plots, more or less; the raw series stays faintly
underneath, and smoothing opens off.

The status row at the foot of the window carries what is wrong, when something
is, and *⊙ self-measured*: the window runs inside the process it measures, so its
own sampling and rendering are in these numbers. After that come the time of the
last sample, the interval, `GOMAXPROCS` against the CPU count, `GOGC` (or *off*),
the memory limit (or *off*), and the Go version and platform. A count of *metrics
not available* appears when the running Go version lacks some of the curated
metrics.

## What is sampled

Every tick reads the collector once and derives from it:

- **Memory** — live bytes, heap objects, the GC goal, total mapped memory,
  released memory and the object count, as instants; the allocation rate
  and GC rate as differences against the previous tick; and when
  `GOMEMLIMIT` is set, a gauge of mapped memory against it. Two plots: the
  *Heap between collections*, heap in use climbing toward the GC goal; and
  *What the memory is used for*, the mapped total stacked into objects, idle (free, unused and
  released), stacks (heap and OS), runtime metadata and other.
- **Garbage collection** — cycles, forced cycles and cycles per second; the pause
  distribution of the current interval as the difference of the cumulative
  pause histogram against the previous tick, read off as p50, p99 and max
  with the count of pauses in the window; allocation rate in bytes and
  objects per second. Plots of the pause percentiles, the GC rate (forced
  cycles stay raw under smoothing, being a spike train) and the allocation
  rate. On the first tick the delta is empty, so the percentiles read zero
  rather than spiking.
- **Scheduler** — goroutines, `GOMAXPROCS`, the p99 scheduling latency of
  the interval and, where the Go version exposes them, the stop-the-world
  counts for GC and other causes. A goroutine-count plot, a
  scheduling-latency spectrogram (one column per interval, latency on a log
  axis, colour the number of goroutines that waited that long, on a log
  scale, with the extreme always-empty bins clipped), and the p99 as a
  line.

Memory plots label their axes in KiB, MiB or GiB, whichever fits; the time axis is shared by every series.

## What is not here

No per-goroutine view, no runtime tunable, no persisted state, and no
history by operation: the series behind the plots stay in the window, and
`get_sample` reads only the latest sample's scalars. Captured profiles are
the only thing the window writes, and they go to the ad-hoc dataset store
rather than to disk; the **Profiles** page says how.
