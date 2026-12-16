package projection

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// A span too large for one summariser request is read in parts (ADR-0428
// (proposed) §SD5): SpanPieces renders it, NextPart cuts the next part that
// fits, and the summariser carries its summary from one to the next. The
// parts in order hold everything the span's messages say but what NextPart
// cuts from a tool result, which a recall brings back.

// Piece is one message of a span as the summariser reads it.
type Piece struct {
	Text string
	// Recall is the ordinal a recall names to bring the text back, set for
	// a tool's result; zero for text only the journal's reader has.
	Recall uint32
}

// SpanPieces renders the standing summary and the span. Tool results of
// stubBytes or more are stubs, as an elision has them; zero keeps every
// result whole. An image is named and not shown.
func SpanPieces(previous string, span []Message, stubBytes int) (pieces []Piece) {
	if previous != "" {
		pieces = append(pieces, Piece{Text: "What came before, as already compacted:\n" + previous})
	}
	for _, m := range span {
		p := Piece{Text: elidePiece(m, stubBytes)}
		if m.Role == RoleTool {
			p.Recall = m.Ordinal
		}
		if n := len(ParseAttachments(m.Attachments)); n > 0 {
			p.Text += "\n[" + strconv.Itoa(n) + " image(s) came with this message and are not shown here]"
		}
		pieces = append(pieces, p)
	}
	return
}

// MinPartBytes is the least a part may hold: room for a cut's mark and
// some text beside it.
const MinPartBytes = 1024

// NextPart takes the next part of at most size bytes off pieces, and
// returns what is left. A tool's result longer than a whole part is cut,
// with a mark that names its ordinal; other text longer than a part goes on
// in the next. A size under MinPartBytes is read as MinPartBytes, so every
// call takes something.
func NextPart(pieces []Piece, size int) (part string, rest []Piece) {
	size = max(size, MinPartBytes)
	var sb strings.Builder
	for len(pieces) > 0 {
		p := pieces[0]
		room := size - sb.Len()
		if sb.Len() > 0 {
			room -= len(elideSeparator)
		}
		if len(p.Text) > room {
			if sb.Len() > 0 {
				// The next part starts with it, whole if it fits there.
				break
			}
			if p.Recall != 0 {
				mark := "\n[cut here: " + strconv.Itoa(len(p.Text)) + " bytes in all; recall(" + strconv.FormatUint(uint64(p.Recall), 10) + ") brings the result back]"
				return headOf(p.Text, size-len(mark)) + mark, pieces[1:]
			}
			const goesOn = "\n[this message goes on in the next part]"
			head := headOf(p.Text, size-len(goesOn))
			rest = append([]Piece{{Text: "[the message above, going on]\n" + p.Text[len(head):]}}, pieces[1:]...)
			return head + goesOn, rest
		}
		if sb.Len() > 0 {
			sb.WriteString(elideSeparator)
		}
		sb.WriteString(p.Text)
		pieces = pieces[1:]
	}
	return sb.String(), pieces
}

// CountParts is how many parts of size bytes pieces make.
func CountParts(pieces []Piece, size int) (n int) {
	for len(pieces) > 0 {
		_, pieces = NextPart(pieces, size)
		n++
	}
	return
}

// headOf is the start of s, at most n bytes, cut on a rune and at a line's
// end where one is in its second half.
func headOf(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	if i := strings.LastIndexByte(s[:n], '\n'); i > n/2 {
		n = i + 1
	}
	return s[:n]
}
