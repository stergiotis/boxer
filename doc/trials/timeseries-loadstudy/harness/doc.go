// Package loadstudy is the trial harness that pulls real recorded load metrics
// and application events out of ClickHouse so the ADR-0150 detectors can be
// measured against real host traces rather than synthetic fixtures alone
// (relocated from public/analytics/timeseries/loadstudy per ADR-0430 §SD8).
//
// # What it reads
//
// Load metrics come from ClickHouse's `system.asynchronous_metric_log`,
// sampled at 1 Hz: CPU split into user, system and iowait, run-queue depth,
// resident memory, block IO in both directions, and inbound network. Per-device
// families are summed across devices at each source timestamp before binning,
// with per-sample plausibility filtering applied in SQL before aggregation.
//
// Events come from `boxer.facts`: application lifecycle, run starts and stops.
// Heartbeats are excluded because they fire on a timer rather than on workload
// transitions.
//
// # How results must be read
//
// Events are not anomaly labels. An application starting is normal behaviour;
// scoring a detector against event times measures whether it fires when the
// workload composition changed, not true anomaly accuracy. Any figure produced
// here is meaningful only relative to the one-liner baselines in adscore
// evaluated on the same post-training window.
//
// # Running it
//
// The live study is an integration test carrying `//go:build integration`
// because it needs a live ClickHouse server; it skips when CLICKHOUSE_ENDPOINT
// and CLICKHOUSE_URL are unset. Unit tests in this package verify SQL
// generation, Unix-epoch bin alignment, channel validation, and error handling
// offline.
package loadstudy
