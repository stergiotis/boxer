// Package disk samples filesystem mounts and per-block-device I/O state.
//
// Two complementary views land in each [sysmsnap.DiskSnapshot]:
//
//   - [sysmsnap.DiskMount] describes one /proc/self/mounts entry: device, mountpoint,
//     filesystem type, and the [sysmsnap.DiskCapacity] computed via `statvfs(3)`.
//   - [sysmsnap.BlockDevice] describes one /sys/class/block/{name}/stat counter
//     line: cumulative-read-rate, cumulative-write-rate, and the
//     io_ticks-derived busy percent. Multiple Mounts that share a block
//     device (bind mounts, multiple partitions, etc.) reference the
//     same BlockDevice via [sysmsnap.DiskMount.BlockName].
//
// The collector is stateful: I/O rate fields are derived from the prior
// [Collector.Sample]'s sector counters and io_ticks. The first call after [New]
// reports zero rates; subsequent calls report deltas / wall-clock.
//
// Provenance: btop src/linux/btop_collect.cpp:2210-2521. The "real fs"
// filter uses /proc/filesystems; ZFS pool I/O via
// /proc/spl/kstat/zfs/{pool}/io is deferred to a follow-up milestone.
//
// # See also
//
//   - doc/adr/0019-observability-sysmetrics-linux-collector.md (M2).
package disk
