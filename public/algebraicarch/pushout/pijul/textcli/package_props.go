package textcli

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Shells out to the external `pijul` CLI binary via os/exec and extbin.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMBlocked,
	WASMJS:           packageprops.WASMBlocked,
	WASMFreestanding: packageprops.WASMBlocked,
	Kind:             packageprops.KindDemo,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/algebraicarch/pushout/pijul/textcli", PackageProps)
}
