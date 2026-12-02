// Package servicehost mounts headless apps — services — at boot and stops
// them at shutdown (ADR-0352). It does for an app whose manifest
// declares SurfaceHeadless what windowhost does for a windowed one: a bus
// client minted from the declared caps, an instance key, the app-lifecycle
// rows, a lifetime scope drained before the bus closes, and the closing
// edge in ADR-0188's order — leave, unmount, drain, unload. Frame is never
// called; a service's work starts in Mount, ends with Cancel() and is
// released in Unmount.
//
// Which headless apps run is a predicate over keelson.apps,
// KEELSON_SERVICES_WHERE ([Where]), evaluated once at boot on
// clickhouse-local after the launch limit (ADR-0272) has been applied, as
//
//	SELECT id FROM apps WHERE surface = 'headless' AND launchable AND (<expr>)
//
// so the launch limit stays a ceiling and the service predicate chooses
// within it ([Select]). Unset, no service runs at boot. The result and each
// service's state are keelson('services') ([RegisterIntrospect]).
//
// A service also starts and stops while the host runs (ADR-0414).
// Each mount is a run with its own instance key, bus client and
// lifetime scope, made from the app's factory; at most one run of a service
// is live in a process. A run exists while something claims the service
// ([Inst.Claim], [Inst.Release]): the boot predicate ([ClaimBoot]), a start
// that was asked ([Inst.StartService], [ClaimAsked]), or an open window
// whose manifest names it in NeedsServices ([WindowClaim]). The first claim
// starts a run without waiting for its Mount; when the last one is released
// the run goes on for the linger (KEELSON_SERVICES_LINGER, [Linger]) and is
// then stopped as idle. [Inst.StopService] ends a run at once and drops its
// claims; [Inst.Pause] and [Inst.Resume] reach an app that implements
// app.PausableAppI. Each of the four takes who asked, and the host records
// it: on the run's row as started_by and on every audit event ([Event.By]),
// so a service the boot predicate started, one a person started and one an
// agent's task started read differently.
//
// A second predicate, KEELSON_SERVICES_DENY_WHERE ([DenyWhere],
// [SelectDenied]), names the headless apps that never start in the process,
// whatever claims them; it is evaluated once at boot like the first.
package servicehost
