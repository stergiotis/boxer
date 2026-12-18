package keelsonfieldtest

import "github.com/stergiotis/boxer/public/packageprops"

// PackageProps records this package's curated properties (ADR-0080).
var PackageProps = packageprops.Props{
	Kind: packageprops.KindTestSupport,
}

func init() {
	packageprops.Register("github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonfield/keelsonfieldtest", PackageProps)
}
