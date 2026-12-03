package codevol

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// Compiles on every WASM target, where ReadSelfSymbols returns an error: a
// WASM module has no ELF executable of its own to read.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
	Kind:             packageprops.KindTool,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/code/analysis/golang/codevol", PackageProps)
}
