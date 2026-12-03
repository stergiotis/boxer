package evaluator

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// Follows chlocalbroker's verdict, and only transitively: the evaluator
// resolves range expressions through it — evaluator →
// keelson/data/chlocalbroker → keelson/runtime/adhocdata → arrow/ipc.
// Nothing here imports arrow directly.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMBlocked,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker/evaluator", PackageProps)
}
