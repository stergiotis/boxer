// Package codectest is the executable conformance contract for
// [envelope.CodecI] implementations. A codec passes when Run is green;
// each requirement is also exposed as a Check* function returning an
// error so suites can be meta-tested against deliberately broken codecs.
//
// Implementors: a codec must be a PURE, DETERMINISTIC serialization of
// [envelope.EnvelopeV1]. It must not validate semantics (the Registry
// does), must not mutate the envelope, and must round-trip every field
// it claims to carry — at minimum the full patch (hash, author,
// description, dependencies, changes incl. contents and contexts) and
// the envelope provenance (Producer, Timestamp). Equal envelopes must
// encode to equal bytes; names are wire-frozen (see CodecI.Name docs).
package codectest

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/envelope"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// CanonicalEnvelope builds the conformance fixture: a patch exercising
// every change kind, both context slices, empty and quoted contents, a
// canonicalized multi-entry dependency set, and fixed provenance.
func CanonicalEnvelope() envelope.EnvelopeV1 {
	depA := t.PatchHash{0x01, 0x02}
	depB := t.PatchHash{0xAA}
	foreign := t.NodeID{Patch: depA, Index: 7}
	p := patch.NewPatch("codec-author", "codec description", []t.PatchHash{depB, depA, depB}, []patch.Change{
		{
			Kind:      patch.ChangeKindNewNode,
			NodeID:    t.NodeID{Patch: t.PlaceholderHash, Index: 0},
			Content:   []byte("first line\n"),
			UpContext: []t.NodeID{t.RootNodeID},
		},
		{
			Kind:        patch.ChangeKindNewNode,
			NodeID:      t.NodeID{Patch: t.PlaceholderHash, Index: 1},
			Content:     []byte(""),
			UpContext:   []t.NodeID{{Patch: t.PlaceholderHash, Index: 0}},
			DownContext: []t.NodeID{foreign},
		},
		{
			Kind:      patch.ChangeKindNewNode,
			NodeID:    t.NodeID{Patch: t.PlaceholderHash, Index: 2},
			Content:   []byte("quoted \"x\" \\ multi\nline\n"),
			UpContext: []t.NodeID{{Patch: t.PlaceholderHash, Index: 1}},
		},
		{Kind: patch.ChangeKindDeleteNode, NodeID: foreign},
		{Kind: patch.ChangeKindNewEdge, Src: t.NodeID{Patch: t.PlaceholderHash, Index: 2}, Dest: foreign},
	})
	return envelope.EnvelopeV1{
		Patch:     p,
		Producer:  "codec-producer",
		Timestamp: time.Date(2026, 6, 12, 0, 0, 0, 0, time.UTC),
	}
}

// CheckRoundTrip: decode∘encode must reproduce the envelope — identical
// patch identity, full logical equality, and Validate-clean output.
func CheckRoundTrip(c envelope.CodecI) (err error) {
	env := CanonicalEnvelope()
	payload, err := c.Encode(env)
	if err != nil {
		return eh.Errorf("encode: %w", err)
	}
	got, err := c.Decode(payload)
	if err != nil {
		return eh.Errorf("decode: %w", err)
	}
	if got.Patch == nil {
		return eh.Errorf("decoded envelope lost its patch")
	}
	if got.Patch.Hash != env.Patch.Hash {
		return eh.Errorf("identity changed: %s -> %s", env.Patch.Hash, got.Patch.Hash)
	}
	if err = envelope.Validate(got); err != nil {
		return eh.Errorf("decoded envelope fails validation: %w", err)
	}
	if !reflect.DeepEqual(normalize(env), normalize(got)) {
		return eh.Errorf("logical round-trip mismatch:\n in: %#v\nout: %#v", env, got)
	}
	return
}

// normalize maps an envelope to a comparable shape: timestamps to UTC
// (codecs may carry zone differently as long as the instant survives)
// and nil/empty slices folded.
func normalize(env envelope.EnvelopeV1) envelope.EnvelopeV1 {
	env.Timestamp = env.Timestamp.UTC()
	p := *env.Patch
	if len(p.Dependencies) == 0 {
		p.Dependencies = nil
	}
	for i := range p.Changes {
		if len(p.Changes[i].Content) == 0 {
			p.Changes[i].Content = nil
		}
		if len(p.Changes[i].UpContext) == 0 {
			p.Changes[i].UpContext = nil
		}
		if len(p.Changes[i].DownContext) == 0 {
			p.Changes[i].DownContext = nil
		}
	}
	env.Patch = &p
	return env
}

// CheckDeterminism: equal envelopes must encode to equal bytes.
func CheckDeterminism(c envelope.CodecI) (err error) {
	a, err := c.Encode(CanonicalEnvelope())
	if err != nil {
		return eh.Errorf("encode #1: %w", err)
	}
	b, err := c.Encode(CanonicalEnvelope())
	if err != nil {
		return eh.Errorf("encode #2: %w", err)
	}
	if !bytes.Equal(a, b) {
		return eh.Errorf("encoding is not deterministic (%d vs %d bytes)", len(a), len(b))
	}
	return
}

// CheckRegistry: the codec must compose with the frame layer — a
// registry round-trip preserves identity and reports the codec's name.
func CheckRegistry(c envelope.CodecI) (err error) {
	reg, err := envelope.NewRegistry(c)
	if err != nil {
		return eh.Errorf("registry rejects codec: %w", err)
	}
	env := CanonicalEnvelope()
	framed, err := reg.Encode(c.Name(), env)
	if err != nil {
		return eh.Errorf("registry encode: %w", err)
	}
	got, name, err := reg.Decode(framed)
	if err != nil {
		return eh.Errorf("registry decode: %w", err)
	}
	if name != c.Name() {
		return eh.Errorf("frame carried name %q, codec says %q", name, c.Name())
	}
	if got.Patch.Hash != env.Patch.Hash {
		return eh.Errorf("identity changed through registry: %s -> %s", env.Patch.Hash, got.Patch.Hash)
	}
	return
}

// CheckTimestampPrecisionAndZone verifies that sub-second timestamp precision
// round-trips intact and that two representations of the same instant in
// different timezones produce byte-identical output.
func CheckTimestampPrecisionAndZone(c envelope.CodecI) (err error) {
	envUTC := CanonicalEnvelope()
	envUTC.Timestamp = time.Date(2026, 6, 12, 12, 34, 56, 123456789, time.UTC)
	envOffset := envUTC
	envOffset.Timestamp = envUTC.Timestamp.In(time.FixedZone("UTC+2", 2*3600))

	b1, err := c.Encode(envUTC)
	if err != nil {
		return eh.Errorf("encode UTC timestamp: %w", err)
	}
	b2, err := c.Encode(envOffset)
	if err != nil {
		return eh.Errorf("encode offset timestamp: %w", err)
	}
	if !bytes.Equal(b1, b2) {
		return eh.Errorf("same instant in different zones encoded to different bytes")
	}
	got, err := c.Decode(b1)
	if err != nil {
		return eh.Errorf("decode timestamp: %w", err)
	}
	if !got.Timestamp.Equal(envUTC.Timestamp) || got.Timestamp.Nanosecond() != envUTC.Timestamp.Nanosecond() {
		return eh.Errorf("timestamp lost precision: got %s want %s", got.Timestamp.Format(time.RFC3339Nano), envUTC.Timestamp.Format(time.RFC3339Nano))
	}
	return
}

// CheckNilPatch verifies that encoding an envelope with a nil Patch fails
// with envelope.ErrMissingPatch.
func CheckNilPatch(c envelope.CodecI) (err error) {
	_, eerr := c.Encode(envelope.EnvelopeV1{Producer: "alice"})
	if !errors.Is(eerr, envelope.ErrMissingPatch) {
		return eh.Errorf("Encode(nil patch) = %v, want ErrMissingPatch", eerr)
	}
	return
}

// Run executes the full conformance suite as subtests.
func Run(tt *testing.T, c envelope.CodecI) {
	tt.Helper()
	checks := []struct {
		name  string
		check func(envelope.CodecI) error
	}{
		{"RoundTrip", CheckRoundTrip},
		{"Determinism", CheckDeterminism},
		{"Registry", CheckRegistry},
		{"TimestampPrecisionAndZone", CheckTimestampPrecisionAndZone},
		{"NilPatch", CheckNilPatch},
	}
	for _, c2 := range checks {
		tt.Run(c2.name, func(tt *testing.T) {
			if err := c2.check(c); err != nil {
				tt.Fatal(err)
			}
		})
	}
}
