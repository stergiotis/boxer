package adr

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// Expect a runtime failure on wasm regardless of the compile verdict: the
// command walks the filesystem and shells out to clickhouse-local.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
	Kind:             packageprops.KindTool,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/app/commands/adr", PackageProps)
}
