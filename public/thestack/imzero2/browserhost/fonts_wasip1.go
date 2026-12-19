//go:build wasip1

package browserhost

import "unsafe"

// The host's faces (ADR-0419). The worker fetches the bundle's fonts for
// the Rust host, which draws in them. A module that measures text shapes it
// with the same faces, so before setup the worker asks the module for a
// buffer per face and copies the same bytes in.

const (
	// fontSlotCount is the number of the worker's font slots: main, mono,
	// phosphor, fallback, bold, in the Rust host's numbering.
	fontSlotCount = 5
	// fontMaxBytes bounds one face: a collection of the faces of several
	// scripts is tens of megabytes, and nothing larger is a font.
	fontMaxBytes = 64 << 20
)

// hostFontBytes are the buffers handed out, by the worker's slot numbering.
var hostFontBytes [fontSlotCount][]byte

// fontBuf makes room for the n bytes of the face in slot and returns its
// address, 0 for a slot or a size the module does not take. The buffer is
// a global's backing array: the collector neither moves nor frees it.
//
//go:wasmexport font_buf
func fontBuf(slot int32, n int32) int32 {
	if slot < 0 || slot >= fontSlotCount || n <= 0 || n > fontMaxBytes {
		return 0
	}
	hostFontBytes[slot] = make([]byte, n)
	return int32(uintptr(unsafe.Pointer(&hostFontBytes[slot][0])))
}

// HostFonts returns the faces the worker handed over; all empty before
// setup, under a worker older than the hand-over, and in a bundle without
// fonts.
func HostFonts() (f HostFontData) {
	return HostFontData{
		Main:     hostFontBytes[0],
		Mono:     hostFontBytes[1],
		Phosphor: hostFontBytes[2],
		Fallback: hostFontBytes[3],
		Bold:     hostFontBytes[4],
	}
}
