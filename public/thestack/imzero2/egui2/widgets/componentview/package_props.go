package componentview

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// Rendering leeway components means reading them reflectively, and the
// reflective marshaller's closure reaches arrow-go — componentview →
// leeway/marshall/go/marshallreflect → arrow/array. The dependency is what
// the widget is for.
//
// Declared amenable at the 2026-06-12 rollout, which was true then; the
// marshallreflect edge came later and nothing was checking.
//
// Blocked on every WASM target: TinyGo 0.44.0 panics ("unknown type: T") on
// a Go 1.27 generic method the closure reaches (2026-12-03).
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMBlocked,
	WASMJS:           packageprops.WASMBlocked,
	WASMFreestanding: packageprops.WASMBlocked,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/componentview", PackageProps)
}
