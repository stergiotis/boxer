// Package swisstopoudf provides ClickHouse SQL user-defined functions for
// Swiss LV95/LV03 <-> WGS84 coordinate transformations.
package swisstopoudf

import "github.com/stergiotis/boxer/public/packageprops"

var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/db/clickhouse/swisstopoudf", PackageProps)
}
