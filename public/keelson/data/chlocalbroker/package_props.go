package chlocalbroker

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// Arrow is intrinsic to what this package is for — brokering clickhouse-local
// means moving Arrow — so its verdict follows arrow-go's rather than an
// accidental import. (The edge once ran through keelson/runtime/adhocdata,
// which ADR-0240 §SD3 removed from this package.)
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMBlocked,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/keelson/data/chlocalbroker", PackageProps)
}
