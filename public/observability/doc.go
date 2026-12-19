// Package observability groups boxer's diagnostic, telemetry, and process
// identity primitives under one roof.
//
// Subpackages are organized into four layers:
//
//   - Error & panic foundations: eh (structured stack-carrying errors),
//     eh/eb (fluent CBOR fact builders), eh/eb/ebtest (test assertions),
//     ph (top-level panic recovery).
//   - Structured logging & process identity: logging (zerolog configuration,
//     CBOR/JSON/console writers), vcs (build info and module versions),
//     runinfo (per-process run_id and benchmark take identity).
//   - Runtime diagnostics: profiling (CPU profile files),
//     profiling/pprofhttp (opt-in /debug/pprof HTTP listener),
//     profiling/pprofarrow (pprof-to-Arrow conversion), tracing (execution
//     trace iteration and flight recorder), coverage and coverage/covsnap
//     (live coverage sampling and binary decoding), goruntime (zero-alloc
//     runtime/metrics snapshots).
//   - Host & hardware telemetry: sysmetrics and its domain collectors (cpu,
//     mem, disk, net, proc, psi, battery, sensors, container, sockets, gpu/*)
//     plus the pure-data sysmetrics/sysmsnap snapshot model.
//
// CLI hosts follow a two-phase lifecycle: call logging.Apply followed by
// ApplyRuntime (or Apply) in Before, and tear down runtime diagnostics with
// HandleExit in After. logging.Close comes last, after the error Run returned
// was logged. Hosts that opt into
// profiling/pprofhttp call pprofhttp.Apply and pprofhttp.HandleExit alongside
// these hooks so lightweight binaries do not pull in net/http/pprof.
package observability
