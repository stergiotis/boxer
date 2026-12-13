package hostshape

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// It is linked into the browser tab's wasip1 module, which measures over
// the bytes its worker hands it; the other targets are not asserted.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMUnknown,
	WASMFreestanding: packageprops.WASMUnknown,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics/hostshape", PackageProps)
}
