package sqlcomplete

import (
	"slices"
)

// match.go is how the typed text is compared with a candidate (ADR-0432 §SD2).
//
// Matching filters and orders a list whose members are already exact: every
// candidate came from a source of truth (ADR-0190 §SD1), and no tier here adds
// one. What a loose tier changes is which of them a few typed letters reach,
// and accepting one always writes the candidate's own spelling over what was
// typed ([Result.Accept]), so a match that ignores case never leaves the
// buffer holding the wrong case.

// TierE says how the typed text matches a candidate. Lower is better;
// [TierNone] is no match.
//
//codelint:enum-prefix=Tier
type TierE uint8

const (
	// TierNone is no match.
	TierNone TierE = iota
	// TierExact is the candidate itself, case included.
	TierExact
	// TierExactFold is the candidate in another case.
	TierExactFold
	// TierPrefix is the candidate's beginning, case included.
	TierPrefix
	// TierPrefixFold is the candidate's beginning in another case.
	TierPrefixFold
	// TierWordStart is every typed letter at the start of one of the
	// candidate's words, or running on from the letter before it: `tdt` and
	// `datetime` both reach `toDateTime`, `lwc` reaches `LW_COMPONENT`.
	TierWordStart
	// TierSubsequence is the typed letters in order, the first of them at the
	// start of a word.
	TierSubsequence
)

func (inst TierE) String() string {
	switch inst {
	case TierNone:
		return "none"
	case TierExact:
		return "exact"
	case TierExactFold:
		return "exact, case ignored"
	case TierPrefix:
		return "prefix"
	case TierPrefixFold:
		return "prefix, case ignored"
	case TierWordStart:
		return "word starts"
	case TierSubsequence:
		return "subsequence"
	}
	return "unknown"
}

// foldByte lowers an ASCII letter. Bytes outside ASCII compare as they are:
// the names matched here are SQL identifiers and registry keys, and a rune
// fold would cost an allocation or a decode per comparison over a list that
// runs to thousands.
func foldByte(b byte) byte {
	if 'A' <= b && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func isLower(b byte) bool { return 'a' <= b && b <= 'z' }
func isUpper(b byte) bool { return 'A' <= b && b <= 'Z' }
func isDigit(b byte) bool { return '0' <= b && b <= '9' }
func isAlnum(b byte) bool { return isLower(b) || isUpper(b) || isDigit(b) || b >= 0x80 }

// wordStart reports whether text[i] begins a word: the first byte, a letter or
// digit after a separator (`_`, `.`, `:`, `/`, a space), a capital after a
// lower-case letter or a digit, a capital that opens a lower-case run inside
// capitals (the `D` of `toIPv4Default`), and a digit after a letter.
func wordStart(text string, i int) bool {
	if i == 0 {
		return true
	}
	cur, prev := text[i], text[i-1]
	if !isAlnum(cur) {
		return false
	}
	if !isAlnum(prev) {
		return true
	}
	if isUpper(cur) {
		if isLower(prev) || isDigit(prev) {
			return true
		}
		return i+1 < len(text) && isLower(text[i+1])
	}
	if isDigit(cur) {
		return !isDigit(prev)
	}
	return false
}

// MatchText reports how typed matches text. An empty typed matches everything
// as a prefix.
func MatchText(text string, typed string) (tier TierE) {
	if len(typed) > len(text) {
		return TierNone
	}
	if len(typed) == 0 {
		return TierPrefix
	}
	exactCase, fold := true, true
	for i := 0; i < len(typed); i++ {
		if text[i] == typed[i] {
			continue
		}
		exactCase = false
		if foldByte(text[i]) != foldByte(typed[i]) {
			fold = false
			break
		}
	}
	if fold {
		whole := len(typed) == len(text)
		switch {
		case whole && exactCase:
			return TierExact
		case whole:
			return TierExactFold
		case exactCase:
			return TierPrefix
		}
		return TierPrefixFold
	}
	if wordStartWalk(text, typed, nil) {
		return TierWordStart
	}
	if subsequenceWalk(text, typed, nil) {
		return TierSubsequence
	}
	return TierNone
}

// wordStartWalk matches each typed byte against the byte after the previous
// match, or failing that against the next word start. Greedy: a candidate
// only a backtracking walk would reach is left to the subsequence tier.
func wordStartWalk(text string, typed string, pos *[]int) bool {
	at := -1
	for i := 0; i < len(typed); i++ {
		want := foldByte(typed[i])
		if next := at + 1; at >= 0 && next < len(text) && foldByte(text[next]) == want {
			at = next
		} else {
			found := -1
			for j := at + 1; j < len(text); j++ {
				if foldByte(text[j]) == want && wordStart(text, j) {
					found = j
					break
				}
			}
			if found < 0 {
				return false
			}
			at = found
		}
		if pos != nil {
			*pos = append(*pos, at)
		}
	}
	return true
}

// subsequenceWalk matches the first typed byte at a word start and the rest in
// order after it, trying each word start in turn.
func subsequenceWalk(text string, typed string, pos *[]int) bool {
	first := foldByte(typed[0])
	for start := 0; start < len(text); start++ {
		if foldByte(text[start]) != first || !wordStart(text, start) {
			continue
		}
		if pos != nil {
			*pos = append((*pos)[:0], start)
		}
		at := start
		ok := true
		for i := 1; i < len(typed); i++ {
			want := foldByte(typed[i])
			found := -1
			for j := at + 1; j < len(text); j++ {
				if foldByte(text[j]) == want {
					found = j
					break
				}
			}
			if found < 0 {
				ok = false
				break
			}
			at = found
			if pos != nil {
				*pos = append(*pos, at)
			}
		}
		if ok {
			return true
		}
	}
	if pos != nil {
		*pos = (*pos)[:0]
	}
	return false
}

// MatchPositions appends to dst the byte offsets in text that typed matched,
// in order, for a list that emphasises them. Nothing is appended when typed is
// empty or does not match.
func MatchPositions(dst []int, text string, typed string) (out []int) {
	out = dst
	switch MatchText(text, typed) {
	case TierNone:
		return
	case TierExact, TierExactFold, TierPrefix, TierPrefixFold:
		for i := range len(typed) {
			out = append(out, i)
		}
		return
	case TierWordStart:
		base := len(out)
		if !wordStartWalk(text, typed, &out) {
			out = out[:base]
		}
		return
	}
	var pos []int
	if subsequenceWalk(text, typed, &pos) {
		out = append(out, pos...)
	}
	return
}

// NearE says how close a candidate's source is to the statement being written.
// It orders candidates the typed text matches equally well (ADR-0432 §SD2):
// the statement's own columns before the names this build declares, and those
// before the rest of the endpoint's catalogue.
//
//codelint:enum-prefix=Near
type NearE int8

const (
	// NearStatement is a name the statement itself brings into reach: a
	// column of its source, an alias, a common table expression.
	NearStatement NearE = -1
	// NearDefault is everything a provider does not place: a closed domain's
	// members, this build's vocabulary, a keyword.
	NearDefault NearE = 0
	// NearEndpoint is the endpoint's own catalogue at large — its functions.
	NearEndpoint NearE = 1
)

// rank orders the matching candidates, best first: by tier, then by nearness,
// then — past the prefix tiers, where the provider's order no longer says
// anything about the match — by length, and last by the provider's own order.
func rank(items []Item, typed string) (matches []int) {
	type scored struct {
		idx  int
		tier TierE
	}
	sc := make([]scored, 0, len(items))
	for i := range items {
		if t := MatchText(items[i].Text, typed); t != TierNone {
			sc = append(sc, scored{idx: i, tier: t})
		}
	}
	slices.SortStableFunc(sc, func(a scored, b scored) int {
		if typed != "" && a.tier != b.tier {
			return int(a.tier) - int(b.tier)
		}
		ia, ib := &items[a.idx], &items[b.idx]
		if ia.Near != ib.Near {
			return int(ia.Near) - int(ib.Near)
		}
		if typed != "" && a.tier >= TierWordStart && len(ia.Text) != len(ib.Text) {
			return len(ia.Text) - len(ib.Text)
		}
		return a.idx - b.idx
	})
	matches = make([]int, len(sc))
	for i := range sc {
		matches[i] = sc[i].idx
	}
	return
}
