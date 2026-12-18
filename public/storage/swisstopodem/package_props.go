// Package swisstopodem reads swisstopo swissALTI3D GeoTIFF elevation tiles,
// caches tiles from disk with an LRU cache, and computes terrain line-of-sight
// profiles, sweeps, and uncertainty ensembles.
package swisstopodem

import "github.com/stergiotis/boxer/public/packageprops"

var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/storage/swisstopodem", PackageProps)
}
