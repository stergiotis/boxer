// Package gribtest provides synthetic GRIB2 test builders and corpus location
// configuration for GRIB reader and table tests.
package gribtest

import "github.com/stergiotis/boxer/public/packageprops"

var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMUnknown,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/science/geo/grib/gribtest", PackageProps)
}
