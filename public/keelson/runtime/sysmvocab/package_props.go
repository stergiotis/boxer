package sysmvocab

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
// Seeded by `boxer code analysis golang wasmsurvey props generate`; curate by
// hand. The same group's `props verify` reconciles it.
//
// This package's own code is pure declaration, but the verdict is over the
// transitive closure: sysmvocab → leeway/namemint/registry → leeway/common →
// arrow/array.
//
// The first version of this file said "pure registry declarations over the
// leeway naming/identity packages; no syscalls, no I/O" and declared all
// three targets amenable. That reasoning was about this package's own code
// and was correct about it — the verdict it produced was still unfounded,
// because no reader computes a transitive closure by inspection. Which is
// what the survey is for, and why `props verify` gates it.
var PackageProps = packageprops.Props{
	WASMWASI:         packageprops.WASMCompiles,
	WASMJS:           packageprops.WASMCompiles,
	WASMFreestanding: packageprops.WASMCompiles,
	Stability:        packageprops.StabilityExperimental,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/keelson/runtime/sysmvocab", PackageProps)
}
