package ladingremote

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
//
// Blocked on wasi and wasm-unknown, where `pkg/sftp` does not compile. It
// compiles for js, but it spawns an external process and speaks SFTP over
// its pipes, which a browser cannot do.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMBlocked,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMBlocked,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/fs/lading/ladingremote", PackageProps)
}
