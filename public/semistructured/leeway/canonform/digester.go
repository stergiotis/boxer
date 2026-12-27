package canonform

import (
	"crypto/sha3"
	"hash"
	"io"

	"lukechampine.com/blake3"
)

// DigesterI supplies the two hashers of the form (ADR-0201 SD7): one per
// attribute item (the leaf) and one per entity item (the record). The leaf
// digests are embedded in the entity item, so Size is part of the form.
//
// The hash function is a parameter so the decision can be revisited without
// touching the form; the default is keyed BLAKE3. Two parties computing
// digests must agree on the digester as they must on the classifier and the
// plains selection.
type DigesterI interface {
	// NewLeaf returns a fresh hasher for one attribute item.
	NewLeaf() hash.Hash
	// NewRecord returns a fresh hasher for one entity item.
	NewRecord() hash.Hash
	// Size is the digest length in bytes, the same for both levels.
	Size() int
	// Name identifies the hash construction and its keying, for storing
	// beside digests (Encoder.FormPin). It must change whenever the digests
	// change — a different function, key or context string is a different
	// name.
	Name() string
}

// The context strings the digesters separate their two levels with name the
// form, the level and the version: a later form version changes every digest
// without colliding with this one, and an attribute item can never be
// mistaken for an entity item. The BLAKE3 derived key bytes are pinned by a
// golden in this package.
const (
	// ContextLeafV1 separates the attribute-level (leaf) domain.
	ContextLeafV1 = "github.com/stergiotis/boxer leeway canonform v1 attribute"
	// ContextRecordV1 separates the entity-level (record) domain.
	ContextRecordV1 = "github.com/stergiotis/boxer leeway canonform v1 record"
)

// Blake3DigestSize is the digest length of Blake3Digester.
const Blake3DigestSize = 32

// Blake3Digester is the default digester: BLAKE3-256 in keyed mode, the keys
// derived once (BLAKE3 derive_key) from ContextLeafV1 / ContextRecordV1.
// Keyed mode is BLAKE3's own domain-separation mechanism.
type Blake3Digester struct {
	leafKey   [Blake3DigestSize]byte
	recordKey [Blake3DigestSize]byte
}

var _ DigesterI = (*Blake3Digester)(nil)

// NewBlake3Digester derives the two keys and returns the digester.
func NewBlake3Digester() (inst *Blake3Digester) {
	inst = &Blake3Digester{}
	blake3.DeriveKey(inst.leafKey[:], ContextLeafV1, nil)
	blake3.DeriveKey(inst.recordKey[:], ContextRecordV1, nil)
	return
}

// LeafKey returns the derived attribute-level key (for pinning).
func (inst *Blake3Digester) LeafKey() [Blake3DigestSize]byte { return inst.leafKey }

// RecordKey returns the derived entity-level key (for pinning).
func (inst *Blake3Digester) RecordKey() [Blake3DigestSize]byte { return inst.recordKey }

func (inst *Blake3Digester) NewLeaf() hash.Hash { return blake3.New(Blake3DigestSize, inst.leafKey[:]) }
func (inst *Blake3Digester) NewRecord() hash.Hash {
	return blake3.New(Blake3DigestSize, inst.recordKey[:])
}
func (inst *Blake3Digester) Size() int { return Blake3DigestSize }

// Name names keyed BLAKE3-256 under the v1 context strings
// (ContextLeafV1 / ContextRecordV1), whose derived keys a golden pins.
func (inst *Blake3Digester) Name() string { return "keyed-blake3-256/v1" }

// CShake256DigestSize is the digest length of CShake256Digester.
const CShake256DigestSize = 32

// CShake256Digester is the NIST SP 800-185 cSHAKE256 digester: 24-round
// Keccak-f[1600] with 256-bit output and native customization strings
// ContextLeafV1 / ContextRecordV1 (ADR-0443 §SD2, proposed).
type CShake256Digester struct{}

var _ DigesterI = (*CShake256Digester)(nil)

// NewCShake256Digester returns a cSHAKE256 digester.
func NewCShake256Digester() (inst *CShake256Digester) { return &CShake256Digester{} }

func (inst *CShake256Digester) NewLeaf() hash.Hash   { return newCShake256Hash(ContextLeafV1) }
func (inst *CShake256Digester) NewRecord() hash.Hash { return newCShake256Hash(ContextRecordV1) }
func (inst *CShake256Digester) Size() int            { return CShake256DigestSize }

// Name names cSHAKE256 with 256-bit output under the v1 context strings.
func (inst *CShake256Digester) Name() string { return "cshake256/v1" }

// cshake256Hash adapts *sha3.SHAKE to a fixed-length 32-byte hash.Hash whose
// Sum does not mutate the absorbing sponge state.
type cshake256Hash struct {
	s       *sha3.SHAKE
	scratch *sha3.SHAKE
}

var _ hash.Hash = (*cshake256Hash)(nil)

func newCShake256Hash(custom string) *cshake256Hash {
	return &cshake256Hash{s: sha3.NewCSHAKE256(nil, []byte(custom))}
}

func (inst *cshake256Hash) Write(p []byte) (int, error) { return inst.s.Write(p) }
func (inst *cshake256Hash) Reset()                      { inst.s.Reset() }
func (inst *cshake256Hash) Size() int                   { return CShake256DigestSize }
func (inst *cshake256Hash) BlockSize() int              { return inst.s.BlockSize() }

func (inst *cshake256Hash) Sum(b []byte) []byte {
	var buf [512]byte
	state, err := inst.s.AppendBinary(buf[:0])
	if err != nil {
		panic("canonform: marshal cshake256 state: " + err.Error())
	}
	if inst.scratch == nil {
		// UnmarshalBinary checks that the receiver is a cSHAKE256 instance
		// (matching dsbyte and rate) before restoring the serialized state.
		inst.scratch = sha3.NewCSHAKE256(nil, []byte{0})
	}
	if err = inst.scratch.UnmarshalBinary(state); err != nil {
		panic("canonform: unmarshal cshake256 state: " + err.Error())
	}
	var out [CShake256DigestSize]byte
	_, _ = inst.scratch.Read(out[:])
	return append(b, out[:]...)
}

// NewRecordingDigester wraps a digester so that every byte written to a leaf
// hasher is also copied to leaves and every byte written to a record hasher to
// records (either may be nil). The digests are unchanged. This is how tests
// and debugging obtain the canonical items, which otherwise exist only on the
// way into the hashers; production code does not materialize them.
func NewRecordingDigester(inner DigesterI, leaves io.Writer, records io.Writer) DigesterI {
	return &recordingDigester{inner: inner, leaves: leaves, records: records}
}

type recordingDigester struct {
	inner   DigesterI
	leaves  io.Writer
	records io.Writer
}

func (inst *recordingDigester) NewLeaf() hash.Hash {
	return teeHash{Hash: inst.inner.NewLeaf(), w: inst.leaves}
}

func (inst *recordingDigester) NewRecord() hash.Hash {
	return teeHash{Hash: inst.inner.NewRecord(), w: inst.records}
}

func (inst *recordingDigester) Size() int { return inst.inner.Size() }

// Name is the inner digester's: recording changes no digest.
func (inst *recordingDigester) Name() string { return inst.inner.Name() }

// teeHash forwards every write to an extra writer; Sum / Size / Reset come
// from the embedded hasher unchanged.
type teeHash struct {
	hash.Hash
	w io.Writer
}

func (inst teeHash) Write(p []byte) (n int, err error) {
	if inst.w != nil {
		if _, err = inst.w.Write(p); err != nil {
			return
		}
	}
	return inst.Hash.Write(p)
}
