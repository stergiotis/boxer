package mdblocks

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps declares the package's build posture (ADR-0080).
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMBlocked,
	Stability:        packageprops.StabilityStable,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/mdblocks", PackageProps)
}
