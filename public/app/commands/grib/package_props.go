package grib

import "github.com/stergiotis/boxer/public/packageprops"

var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMBlocked,
	WASMJS:           packageprops.WASMBlocked,
	WASMFreestanding: packageprops.WASMBlocked,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/app/commands/grib", PackageProps)
}
