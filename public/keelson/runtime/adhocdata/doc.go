// Package adhocdata is the ad-hoc dataset capability (ADR-0240, ADR-0407):
// running apps publish tabular Arrow results as sealed ephemeral files
// (`sealed.File`) exposed under `keelson('<alias>')` handles for cross-window
// SQL queries and optional loopback token-authenticated exposure, without
// creating durable public tables or plaintext files at rest.
package adhocdata
