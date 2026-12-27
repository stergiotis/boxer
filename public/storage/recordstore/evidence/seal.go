package evidence

import (
	"slices"
	"strconv"
	"strings"
)

// SealedRow is one row a seal names: its key and its row digest, the
// digest of its canonical item (Scheme.RowDigest).
type SealedRow struct {
	Id     uint64
	Digest string
}

// Seal is one seal of a sealed store (ADR-0327 §SD5): the row
// it is, the seal it follows in its stream (zero for the stream's first),
// its digest, the scheme it was computed under (empty defaults to the
// verifier's current scheme), and the rows it names. A store's seal
// component converts to it.
type Seal struct {
	Id     uint64
	Prev   uint64
	Digest string
	Scheme string
	Rows   []SealedRow
}

// SealItem is what a seal's digest is over: the rows sorted by id, one
// line each, `id digest`. Rows that repeat an id collapse to one line, so
// a seal cannot name a row twice.
func SealItem(rows []SealedRow) (item []byte) {
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b SealedRow) int {
		if a.Id != b.Id {
			if a.Id < b.Id {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Digest, b.Digest)
	})
	sorted = slices.Compact(sorted)
	var sb strings.Builder
	for _, r := range sorted {
		sb.WriteString(strconv.FormatUint(r.Id, 10))
		sb.WriteByte(' ')
		sb.WriteString(r.Digest)
		sb.WriteByte('\n')
	}
	return []byte(sb.String())
}

// SealDigest is the digest of a seal that follows the seal at prevDigest
// — the seed for a stream's first — and names rows.
func (inst Scheme) SealDigest(prevDigest string, rows []SealedRow) string {
	if inst.kind == schemeKindCShake256 {
		return cshake256Hex(inst.sealCustom, []byte(prevDigest), []byte{0}, SealItem(rows))
	}
	return inst.ChainDigest(prevDigest, SealItem(rows))
}

// SealBreakE says why a seal stream breaks.
type SealBreakE uint8

const (
	// SealBreakNone is a stream that holds.
	SealBreakNone SealBreakE = iota
	// SealBreakOrder is a fork: a second seal following the same seal.
	SealBreakOrder
	// SealBreakPrev is a seal that follows no seal of the stream.
	SealBreakPrev
	// SealBreakDigest is a seal whose digest is not over its rows and its
	// predecessor.
	SealBreakDigest
	// SealBreakRowMissing is a named row that is not on the store.
	SealBreakRowMissing
	// SealBreakRowDigest is a named row whose digest on the store is not
	// the one the seal names.
	SealBreakRowDigest
	// SealBreakRowTwice is a row two seals name.
	SealBreakRowTwice
	// SealBreakScheme is a seal recording a scheme the verifier's lineage
	// does not know.
	SealBreakScheme
)

var sealBreakNames = []string{"none", "order", "prev", "digest", "row-missing", "row-digest", "row-twice", "scheme"}

func (inst SealBreakE) String() (s string) {
	if int(inst) < len(sealBreakNames) {
		return sealBreakNames[inst]
	}
	return "unknown"
}

// SealBreak is where a seal stream breaks: the seal, why, and the row
// when the reason names one.
type SealBreak struct {
	Seal uint64
	Why  SealBreakE
	Row  uint64
}

// VerifySeals is law L34 over one seal stream: seals, in any order, that
// chain by Prev from the stream's first (Prev zero) under seed; present
// the store's rows other than seals, by id, with their row digests. It
// returns the first break walking the chain, or a zero SealBreak when the
// stream holds, and the present rows no seal names — the gaps a sealed
// store reports, each either a row that never landed with its seal or a
// row something else wrote. Each seal is verified under the scheme it
// records through LineageOf(scheme); a stream spanning multiple schemes
// with different row-digest functions should use VerifySealItems.
func VerifySeals(scheme Scheme, seed string, seals []Seal, present map[uint64]string) (broken SealBreak, unnamed []uint64) {
	lineage := LineageOf(scheme)
	ordered, broken := OrderSeals(seals)
	if broken.Why != SealBreakNone {
		return broken, nil
	}
	named := make(map[uint64]bool, len(present))
	prevDigest := seed
	for _, s := range ordered {
		sealScheme, known := lineage.ResolveScheme(s.Scheme)
		if !known {
			return SealBreak{Seal: s.Id, Why: SealBreakScheme}, nil
		}
		if s.Digest != sealScheme.SealDigest(prevDigest, s.Rows) {
			return SealBreak{Seal: s.Id, Why: SealBreakDigest}, nil
		}
		for _, r := range s.Rows {
			got, ok := present[r.Id]
			switch {
			case !ok:
				return SealBreak{Seal: s.Id, Why: SealBreakRowMissing, Row: r.Id}, nil
			case got != r.Digest:
				return SealBreak{Seal: s.Id, Why: SealBreakRowDigest, Row: r.Id}, nil
			case named[r.Id]:
				return SealBreak{Seal: s.Id, Why: SealBreakRowTwice, Row: r.Id}, nil
			}
			named[r.Id] = true
		}
		prevDigest = s.Digest
	}
	for id := range present {
		if !named[id] {
			unnamed = append(unnamed, id)
		}
	}
	slices.Sort(unnamed)
	return
}

// VerifySealItems is VerifySeals over raw canonical row items rather than
// pre-hashed row digests, dispatching both SealDigest and RowDigest on the
// scheme each seal records through LineageOf(scheme) (ADR-0443 §SD4, proposed).
func VerifySealItems(scheme Scheme, seed string, seals []Seal, items map[uint64][]byte) (broken SealBreak, unnamed []uint64) {
	return VerifySealItemsLineage(LineageOf(scheme), seed, seals, items)
}

// VerifySealItemsLineage is VerifySealItems under an explicit lineage.
func VerifySealItemsLineage(lineage Lineage, seed string, seals []Seal, items map[uint64][]byte) (broken SealBreak, unnamed []uint64) {
	ordered, broken := OrderSeals(seals)
	if broken.Why != SealBreakNone {
		return broken, nil
	}
	named := make(map[uint64]bool, len(items))
	prevDigest := seed
	for _, s := range ordered {
		sealScheme, known := lineage.ResolveScheme(s.Scheme)
		if !known {
			return SealBreak{Seal: s.Id, Why: SealBreakScheme}, nil
		}
		if s.Digest != sealScheme.SealDigest(prevDigest, s.Rows) {
			return SealBreak{Seal: s.Id, Why: SealBreakDigest}, nil
		}
		for _, r := range s.Rows {
			item, ok := items[r.Id]
			switch {
			case !ok:
				return SealBreak{Seal: s.Id, Why: SealBreakRowMissing, Row: r.Id}, nil
			case sealScheme.RowDigest(item) != r.Digest:
				return SealBreak{Seal: s.Id, Why: SealBreakRowDigest, Row: r.Id}, nil
			case named[r.Id]:
				return SealBreak{Seal: s.Id, Why: SealBreakRowTwice, Row: r.Id}, nil
			}
			named[r.Id] = true
		}
		prevDigest = s.Digest
	}
	for id := range items {
		if !named[id] {
			unnamed = append(unnamed, id)
		}
	}
	slices.Sort(unnamed)
	return
}
