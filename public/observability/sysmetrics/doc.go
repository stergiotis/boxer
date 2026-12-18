// Package sysmetrics is the entry point for the Linux system metrics
// collector tree. Subpackages cover one metric domain each (cpu, mem, disk,
// net, proc, psi, battery, sensors, container, sockets, and build-tag-gated
// gpu/{rocm,intel,nvml}) while sysmsnap holds the pure-data snapshot types.
//
// This root package provides [Bundle] and [DefaultBundleOptions] to orchestrate
// concurrent sampling across domains. The collector layer is non-interactive:
// no TUI, no global config, and no global logger singleton.
package sysmetrics
