package evidence

import (
	"crypto/rand"
	"crypto/sha3"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"

	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonform"
)

// OpeningSize is an opening's length in bytes.
const OpeningSize = 32

// CommitConstruction names the default commitment construction: NIST SP 800-185
// cSHAKE256 customized per scheme over the length-prefixed opening and item.
// Without the opening the commitment is a pseudorandom value, so a vault row
// destroyed with its opening leaves nothing retained that reveals the content;
// with it, the item that opens the commitment is the item that was committed to.
const CommitConstruction = "commit/cshake256/v1"

// CommitConstructionBlake3 names the legacy BLAKE3 commitment construction used
// by retired BLAKE3 schemes (NewBlake3Scheme).
const CommitConstructionBlake3 = "commit/blake3-keyed/v2"

type schemeKindE uint8

const (
	schemeKindUnspecified schemeKindE = iota
	schemeKindCShake256
	schemeKindBlake3
)

// Scheme is the hash constructions a store's digests outlive the build
// under: domain-separated chain, content, row, and seal digests, and a
// commitment context of the scheme's own. Its name is recorded beside every
// digest (on the row's key id, on a seal, and on the anchor), so a verifier
// dispatches on it; two schemes never share a commitment context, so a
// commitment under one does not open under another.
type Scheme struct {
	name          string
	kind          schemeKindE
	digester      canonform.DigesterI
	chainCustom   string
	contentCustom string
	rowCustom     string
	sealCustom    string
	commitContext string
}

// NewScheme is the scheme name names, under the default conservative
// construction (NewCShake256Scheme). name is a store's own, versioned by the
// store when its canonical item or hash construction changes: `agentrun-chain/v5`.
func NewScheme(name string) (inst Scheme) {
	return NewCShake256Scheme(name)
}

// NewCShake256Scheme is the scheme name names, over NIST SP 800-185 cSHAKE256
// with distinct per-operation and per-scheme customization strings
// (ADR-0443 §SD3, proposed).
func NewCShake256Scheme(name string) (inst Scheme) {
	return Scheme{
		name:          name,
		kind:          schemeKindCShake256,
		digester:      canonform.NewCShake256Digester(),
		chainCustom:   "github.com/stergiotis/boxer evidence chain cshake256/v1 " + name,
		contentCustom: "github.com/stergiotis/boxer evidence content cshake256/v1 " + name,
		rowCustom:     "github.com/stergiotis/boxer evidence row cshake256/v1 " + name,
		sealCustom:    "github.com/stergiotis/boxer evidence seal cshake256/v1 " + name,
		commitContext: "github.com/stergiotis/boxer evidence " + CommitConstruction + " " + name,
	}
}

// NewBlake3Scheme is the legacy BLAKE3-256 scheme name names, kept as
// verify-only code for evidence.Retired entries covering historical rows and
// seals written before ADR-0443 (proposed).
func NewBlake3Scheme(name string) (inst Scheme) {
	return Scheme{
		name:          name,
		kind:          schemeKindBlake3,
		digester:      canonform.NewBlake3Digester(),
		commitContext: "github.com/stergiotis/boxer evidence " + CommitConstructionBlake3 + " " + name,
	}
}

// Name is the digester's name and the scheme's, what a row, a seal, and an
// anchor record.
func (inst Scheme) Name() string { return inst.digester.Name() + "/" + inst.name }

// IsZero says the scheme was not made by a constructor.
func (inst Scheme) IsZero() bool { return inst.digester == nil }

// ChainDigest is the digest over the predecessor's digest and a row's
// canonical item (law L31).
func (inst Scheme) ChainDigest(prev string, item []byte) string {
	if inst.kind == schemeKindCShake256 {
		return cshake256Hex(inst.chainCustom, []byte(prev), []byte{0}, item)
	}
	h := inst.digester.NewRecord()
	_, _ = h.Write([]byte(prev))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(item)
	return hex.EncodeToString(h.Sum(nil))
}

// ContentDigest is the digest of content alone, as an endorsement or a
// copy record names it.
func (inst Scheme) ContentDigest(content []byte) string {
	if inst.kind == schemeKindCShake256 {
		return cshake256Hex(inst.contentCustom, content)
	}
	h := inst.digester.NewLeaf()
	_, _ = h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

// RowDigest is the digest of a row's canonical item alone, as a seal names
// the row (ADR-0327 §SD5).
func (inst Scheme) RowDigest(item []byte) string {
	if inst.kind == schemeKindCShake256 {
		return cshake256Hex(inst.rowCustom, item)
	}
	h := inst.digester.NewRecord()
	_, _ = h.Write(item)
	return hex.EncodeToString(h.Sum(nil))
}

// Commit is the commitment to item under opening.
func (inst Scheme) Commit(opening []byte, item []byte) (commitment string) {
	if inst.kind == schemeKindCShake256 {
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(opening)))
		return cshake256Hex(inst.commitContext, lenBuf[:], opening, item)
	}
	var key [OpeningSize]byte
	blake3.DeriveKey(key[:], inst.commitContext, opening)
	h := blake3.New(32, key[:])
	_, _ = h.Write(item)
	return hex.EncodeToString(h.Sum(nil))
}

// Opens says item is what commitment commits to under opening.
func (inst Scheme) Opens(opening []byte, item []byte, commitment string) bool {
	if len(opening) != OpeningSize || commitment == "" {
		return false
	}
	got := inst.Commit(opening, item)
	return subtle.ConstantTimeCompare([]byte(got), []byte(commitment)) == 1
}

func cshake256Hex(custom string, parts ...[]byte) string {
	h := sha3.NewCSHAKE256(nil, []byte(custom))
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	var out [canonform.CShake256DigestSize]byte
	_, _ = h.Read(out[:])
	return hex.EncodeToString(out[:])
}

// NewOpening draws an opening; a test replaces it with a deterministic
// one.
var NewOpening = func() (opening []byte) {
	opening = make([]byte, OpeningSize)
	if _, err := rand.Read(opening); err != nil {
		panic("evidence: the system's random source failed: " + err.Error())
	}
	return
}

// OpeningText is the opening as a wire and a vault row carry it, hex;
// empty for none.
func OpeningText(opening []byte) string { return hex.EncodeToString(opening) }

// OpeningOf is the inverse of OpeningText; a malformed text is no opening.
func OpeningOf(text string) (opening []byte) {
	if text == "" {
		return nil
	}
	opening, err := hex.DecodeString(text)
	if err != nil || len(opening) != OpeningSize {
		return nil
	}
	return
}
