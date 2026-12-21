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
	// statement; nextSignificant skips blanks.
	next            byte
	nextSignificant byte
	// lower writes keywords in lower case.
	lower bool
}

func acceptSiteOf(req Request, rng highlight.Range, ks kwSite) (a acceptSite) {
	a.rng = rng
	if lit := req.Site.Literal; lit != nil {
		a.inLiteral = true
		a.terminated = lit.Terminated()
	}
	a.member = req.Site.Member != nil
	if rng.Stop >= 0 && rng.Stop < len(req.Statement) {
		a.next = req.Statement[rng.Stop]
		rest := strings.TrimLeft(req.Statement[rng.Stop:], " \t\r\n")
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

// Accept is the edit that writes candidate i over the token under the caret.
//
// Beyond the candidate's spelling it writes what must follow it: the closing
// quote of a literal that has none, the opening parenthesis of a function, a
// space after a keyword. Each is left out where the buffer already has it,
// and the caret lands after it either way.
func (inst Result) Accept(i int) (e Edit, ok bool) {
	if i < 0 || i >= len(inst.Items) {
		return
	}
	it := inst.Items[i]
	a := inst.accept
	e.Range = a.rng
	e.Text = it.Insert
	e.Caret = a.rng.Start + len(e.Text)
	ok = true
	switch {
	case a.inLiteral:
		if a.terminated {
			// Step over the quote that is already there.
			e.Caret++
		} else {
			e.Text += "'"
			e.Caret++
		}
	case it.Kind == ItemFunction:
		if a.nextSignificant != '(' {
			e.Text += "("
			e.Caret++
		}
	case it.Kind == ItemKeyword:
		switch a.next {
		case ' ':
			e.Caret++
		case '\t', '\r', '\n', ')':
		default:
			e.Text += " "
			e.Caret++
		}
	}
	return
}

// Written reports whether the token under the caret already is candidate i's
// spelling, so that accepting it would add at most what follows a candidate.
func (inst Result) Written(i int, stmt string) bool {
	if i < 0 || i >= len(inst.Items) {
		return false
	}
	r := inst.accept.rng
	if r.Start < 0 || r.Stop > len(stmt) || r.Stop <= r.Start {
		return false
	}
	return stmt[r.Start:r.Stop] == inst.Items[i].Insert
}
