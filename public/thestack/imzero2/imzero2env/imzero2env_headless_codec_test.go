package imzero2env

import (
	"github.com/stergiotis/boxer/public/config/env/envtest"
	"testing"
)

// TestHeadlessCodec_Values pins the codec strings. They are a cross-language
// contract: the Rust client's VideoCodec::parse (codeclane.rs) maps these
// canonical spellings when reading IMZERO2_HEADLESS_CODEC, so a rename here
// must be matched there. Pinning surfaces a drift as a test failure rather
// than a silent Go/Rust mismatch.
func TestHeadlessCodec_Values(t *testing.T) {
	if HeadlessCodecH264 != "h264" {
		t.Errorf("HeadlessCodecH264: got %q want h264", HeadlessCodecH264)
	}
	if HeadlessCodecVP9 != "vp9" {
		t.Errorf("HeadlessCodecVP9: got %q want vp9", HeadlessCodecVP9)
	}
	if HeadlessCodecAV1 != "av1" {
		t.Errorf("HeadlessCodecAV1: got %q want av1", HeadlessCodecAV1)
	}
	if HeadlessCodecAV1444 != "av1-444" {
		t.Errorf("HeadlessCodecAV1444: got %q want av1-444", HeadlessCodecAV1444)
	}
	if HeadlessCodecMesh != "mesh" {
		t.Errorf("HeadlessCodecMesh: got %q want mesh", HeadlessCodecMesh)
	}
}

func TestHeadlessCodec_DefaultsToH264(t *testing.T) {
	envtest.Set(t, HeadlessCodec, "")
	if got := HeadlessCodec.Get(); got != HeadlessCodecH264 {
		t.Errorf("HeadlessCodec default: got %q want %q", got, HeadlessCodecH264)
	}
}

func TestHeadlessCodec_AcceptsAllDeclaredCodecs(t *testing.T) {
	for _, want := range []string{HeadlessCodecVP9, HeadlessCodecAV1, HeadlessCodecAV1444, HeadlessCodecMesh} {
		envtest.Set(t, HeadlessCodec, want)
		if got := HeadlessCodec.Get(); got != want {
			t.Errorf("HeadlessCodec %s: got %q want %q", want, got, want)
		}
	}
}

func TestHeadlessCodec_OutOfSetFallsBackToDefault(t *testing.T) {
	// An unrecognised value is user error; Get falls back to the default
	// (same convention as the other categorial vars — see CategorialStringVar.Get).
	envtest.Set(t, HeadlessCodec, "bogus")
	if got := HeadlessCodec.Get(); got != HeadlessCodecH264 {
		t.Errorf("HeadlessCodec out-of-set: got %q want default %q", got, HeadlessCodecH264)
	}
}
