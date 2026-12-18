// Package logging configures zerolog for boxer CLI hosts and services:
// format writers (console, JSON, indented JSON, CBOR diagnostic, and raw CBOR
// under the binary_log build tag), environment-backed CLI flags via envcli,
// and startup/exit lifecycle hooks ([Apply], [Close]).
package logging
