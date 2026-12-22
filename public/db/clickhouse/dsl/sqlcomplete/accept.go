package sqlcomplete

import (
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
)

// accept.go is what choosing a candidate does to the buffer (ADR-0432 §SD3).
//
// A candidate replaces the whole token under the caret, not the part after
// it: the typed letters may match in another case or out of order, so there
// is no suffix that would finish them. What is written is the candidate's own
// spelling, which keeps ADR-0190 §SD1's promise — everything a completion
// puts in the buffer came from a source of truth — under loose matching.

// Edit is one replacement in [Request.Statement].
type Edit struct {
	// Range is the byte range replaced.
	Range highlight.Range
	// Text is what replaces it.
	Text string
	// Caret is the caret's byte offset once the edit is applied.
	Caret int
}

// Apply returns stmt with the edit made.
func (inst Edit) Apply(stmt string) string {
	if inst.Range.Start < 0 || inst.Range.Stop > len(stmt) || inst.Range.Stop < inst.Range.Start {
		return stmt
	}
	return stmt[:inst.Range.Start] + inst.Text + stmt[inst.Range.Stop:]
}

// acceptSite is what the engine keeps of the request for [Result.Accept].
type acceptSite struct {
	rng highlight.Range
	// inLiteral is a caret inside a string literal; terminated says the
	// literal has its closing quote.
	inLiteral  bool
	terminated bool
	// member is a caret after a dot.
	member bool
	// next is the first byte after the replaced range, zero at the end of the
	// statement; nextSignificant skips blanks. prev is the byte before the
	// range, and after the statement from the range's end on.
	next            byte
	nextSignificant byte
	prev            byte
	after           string
	// lower writes keywords in lower case.
	lower bool
}

// isNameByte reports a byte of a word: a letter, a digit, an underscore or
// part of a rune beyond ASCII.
func isNameByte(b byte) bool { return isAlnum(b) || b == '_' || b >= 0x80 }

func acceptSiteOf(req Request, rng highlight.Range, ks kwSite) (a acceptSite) {
	a.rng = rng
	if lit := req.Site.Literal; lit != nil {
		a.inLiteral = true
		a.terminated = lit.Terminated()
	}
	a.member = req.Site.Member != nil
	if a.inLiteral && !a.terminated {
		// An open literal ends at the caret as far as the site can tell, but
		// the rest of a word the caret stands in is still the token.
		for a.rng.Stop >= 0 && a.rng.Stop < len(req.Statement) && isNameByte(req.Statement[a.rng.Stop]) {
			a.rng.Stop++
		}
		rng = a.rng
	}
	if rng.Start > 0 && rng.Start <= len(req.Statement) {
		a.prev = req.Statement[rng.Start-1]
	}
	if rng.Stop >= 0 && rng.Stop < len(req.Statement) {
		a.next = req.Statement[rng.Stop]
		a.after = req.Statement[rng.Stop:]
		rest := strings.TrimLeft(a.after, " \t\r\n")
		if rest != "" {
			a.nextSignificant = rest[0]
		}
	}
	// A keyword follows the statement's own: someone typing `fr` under an
	// upper-case SELECT wants FROM. A capital in what is being typed asks for
	// capitals outright, and where no keyword has been written yet the typed
	// letters are all there is to go by.
	typed := req.Site.PartialText
	hasLower, hasUpper := false, false
	for i := 0; i < len(typed); i++ {
		hasLower = hasLower || isLower(typed[i])
		hasUpper = hasUpper || isUpper(typed[i])
	}
	switch {
	case hasUpper:
		a.lower = false
	case ks.cased:
		a.lower = ks.lower
	default:
		a.lower = hasLower
	}
	return
}

// spell is the candidate as it is written at this position: the inside of a
// literal where one is open, a quoted literal where the argument takes one
// and none is open, a keyword in the case the statement uses.
func (inst acceptSite) spell(it Item, domain sqlvocab.DomainKindE, inCall bool) string {
	switch {
	case it.Kind == ItemKeyword:
		if inst.lower {
			return strings.ToLower(it.Text)
		}
		return it.Text
	case inst.inLiteral:
		return literalBody(it.Text)
	case inCall && !inst.member && literalDomain(domain):
		// Only an argument is spelled as a literal. The same vocabulary under
		// a clause — a setting after SETTINGS, a format after FORMAT — is a
		// bare word there.
		return quoteLiteral(it.Text)
	}
	return it.Text
}

// literalLen is the length of the string literal s starts with, quotes
// included, or zero when s starts with none or the literal does not end.
func literalLen(s string) int {
	if s == "" || s[0] != '\'' {
		return 0
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			return i + 1
		}
	}
	return 0
}

// followsFold reports whether s, after its leading blanks, goes on with the
// given words in order, whatever their case.
func followsFold(s string, words []string) bool {
	for _, w := range words {
		s = strings.TrimLeft(s, " \t\r\n")
		if len(s) < len(w) || !strings.EqualFold(s[:len(w)], w) {
			return false
		}
		s = s[len(w):]
		if s != "" && isNameByte(s[0]) {
			return false
		}
	}
	return true
}

// Accept is the edit that writes candidate i over the token under the caret.
//
// Beyond the candidate's spelling it writes what must follow it: the closing
// quote of a literal that has none, the opening parenthesis of a function, a
// space after a keyword. Each is left out where the buffer already has it,
// and the caret then steps over the one that is there.
func (inst Result) Accept(i int) (e Edit, ok bool) {
	if i < 0 || i >= len(inst.Items) {
		return
	}
	it := inst.Items[i]
	a := inst.accept
	e.Range = a.rng
	e.Text = it.Insert
	ok = true
	// after is what follows the candidate; over what of the buffer the caret
	// steps across behind it.
	after, over := "", 0
	switch {
	case a.inLiteral:
		if a.terminated {
			over = 1
		} else {
			after = "'"
		}
	case it.Kind == ItemFunction:
		switch {
		case a.next == '(':
			over = 1
		case a.nextSignificant != '(':
			after = "("
		}
	case it.Kind == ItemKeyword:
		// A keyword of several words whose later ones are already written
		// takes only the ones that are missing: `ord| BY a`.
		if words := strings.Fields(e.Text); len(words) > 1 {
			for k := 1; k < len(words); k++ {
				if followsFold(a.after, words[k:]) {
					e.Text = strings.Join(words[:k], " ")
					break
				}
			}
		}
		switch a.next {
		case ' ':
			over = 1
		case '\t', '\r', '\n', ')', ',', ';':
		default:
			after = " "
		}
	case a.rng.Start == a.rng.Stop && strings.HasPrefix(e.Text, "'"):
		// A quoted candidate in front of a literal that is already there —
		// the caret before its opening quote — replaces it.
		e.Range.Stop += literalLen(a.after)
	}
	if a.rng.Start == a.rng.Stop && e.Text != "" && isNameByte(e.Text[0]) {
		// Nothing is replaced, so what stands right before the caret is not
		// part of the candidate. A word that ends there — the `IS` of
		// `a IS|` — would run into it, and a keyword reads as one only when
		// it stands apart.
		apart := a.prev == 0 || a.prev == ' ' || a.prev == '\t' || a.prev == '\r' || a.prev == '\n' || a.prev == '('
		if isNameByte(a.prev) || (it.Kind == ItemKeyword && !apart) {
			e.Text = " " + e.Text
		}
	}
	e.Text += after
	e.Caret = e.Range.Start + len(e.Text) + over
	return
}

// Written reports whether the token under the caret already is candidate i's
// spelling, so that accepting it would add at most what follows a candidate.
// A keyword is written whatever case it is in.
func (inst Result) Written(i int, stmt string) bool {
	if i < 0 || i >= len(inst.Items) {
		return false
	}
	r := inst.accept.rng
	if r.Start < 0 || r.Stop > len(stmt) || r.Stop <= r.Start {
		return false
	}
	it := inst.Items[i]
	if it.Kind == ItemKeyword {
		return strings.EqualFold(stmt[r.Start:r.Stop], it.Insert)
	}
	return stmt[r.Start:r.Stop] == it.Insert
}
