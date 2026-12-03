package ladingsftp

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// Its own closure also carries `pkg/sftp` (and with it `golang.org/x/crypto/ssh`
// and `os/user`) for a convenience constructor this package never calls, since
// the transport is a pipe (§SD9); static mode does not flag either.
//
// Blocked on js: TinyGo 0.44.0 panics ("unknown type: T") on
// a Go 1.27 generic method the closure reaches (2026-12-03).
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMBlocked,
	WASMJS:           packageprops.WASMBlocked,
	WASMFreestanding: packageprops.WASMBlocked,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/fs/lading/ladingsftp", PackageProps)
}
