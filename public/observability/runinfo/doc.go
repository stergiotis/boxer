// Package runinfo captures the identity of a single process boot — a "run" —
// and makes it discoverable to every app launched inside that run via two
// channels: the BOXER_RUN_ID environment variable, and a zerolog field on the
// base logger that app loggers derive from.
//
// Init() is called once from the runtime entry point. It inherits BOXER_RUN_ID
// when set or allocates a nanoid run_id (exporting it to the process
// environment and refreshing the RunId env-spec cache), captures hostname,
// PID, start time, Go version, VCS revision, module path, and executable build
// digest, and stores the result in a process singleton. Subsequent Get() calls
// return the same Inst. Call TagLogger(base, inst) to derive a zerolog.Logger
// carrying the run_id field so per-app loggers inherit it automatically.
//
// Persistence of the runtime-start event lives in the caller so runinfo stays
// usable from contexts without persistence wired (tests, headless CLI tools).
package runinfo
