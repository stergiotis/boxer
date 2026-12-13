//go:build !wasip1

package browserhost

// HostFonts returns no faces off wasip1: a native run's client is launched
// with font files, and the launcher measures with those.
func HostFonts() (f HostFontData) { return }
