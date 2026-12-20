package browserhost

// HostFontData are the bytes of the faces the Rust browser host draws in,
// by what it uses each for; empty is a face the bundle has no file for.
// The slices are the module's only copy and must not be written to.
type HostFontData struct {
	Main     []byte
	Mono     []byte
	Phosphor []byte
	Fallback []byte
	Bold     []byte
}

// Any reports whether the worker handed over any face.
func (inst HostFontData) Any() bool {
	return len(inst.Main)+len(inst.Mono)+len(inst.Phosphor)+len(inst.Fallback)+len(inst.Bold) > 0
}
