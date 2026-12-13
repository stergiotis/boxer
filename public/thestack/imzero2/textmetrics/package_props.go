package textmetrics

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080). It
// imports the standard library only.
//
// No stability tier is declared (ADR-0389): the package is new and outside
// the compatibility promise, and a tier of Experimental would bar the
// Stable widgets that measure text from importing it.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics", PackageProps)
}
