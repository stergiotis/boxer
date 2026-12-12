package pointlabel

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded to match implot, which the layout was part of; curate, then
// reconcile with `boxer code analysis golang wasmsurvey props verify`.
//
// No stability tier is declared (ADR-0389): the package is new and outside
// the compatibility promise, and a tier of Experimental would bar graphview,
// which is Stable, from importing it.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel", PackageProps)
}
