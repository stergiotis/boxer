// Package agent is the host's side of the app operations contract (ADR-0269):
// the `runtime.agent.*` services through which a coordinator running a model's
// tool loop discovers app operations, requests human-approved task grants,
// dispatches commands and queries, manages desktop windows and overlays,
// receives app notifications, and mints grant-carrying `boxer:` links.
//
// Every call past `describe`, `help`, and `request` is checked by the host
// dispatcher against the live task grant, the conversation ceiling (ADR-0280),
// consent destinations, and confinement labels (ADR-0311). Apps declare their
// operations on `app.Manifest.Operations` via package `appops`.
package agent
