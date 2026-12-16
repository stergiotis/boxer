package projection

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func partsOf(pieces []Piece, size int) (parts []string) {
	for len(pieces) > 0 {
		var part string
		part, pieces = NextPart(pieces, size)
		parts = append(parts, part)
	}
	return
}

// Whatever the span and the size: the parts end, none is over the size,
// each is valid text, and every word of the person's and the model's is in
// one, in order.
func TestPartsHoldTheWholeSpanWithinTheirSize(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		var span []Message
		var want []string
		n := rapid.IntRange(1, 12).Draw(rt, "messages")
		for i := range n {
			role := rapid.SampledFrom([]string{RoleUser, RoleAssistant, RoleTool}).Draw(rt, "role")
			words := rapid.IntRange(0, 900).Draw(rt, "words")
			sep := rapid.SampledFrom([]string{" ", "\n", "é", ""}).Draw(rt, "sep")
			var sb strings.Builder
			for w := range words {
				sb.WriteString("w" + strconv.Itoa(i) + "x" + strconv.Itoa(w) + sep)
			}
			span = append(span, Message{Part: PartBody, Ordinal: uint32(i + 1), Role: role, Content: sb.String()})
			if role != RoleTool {
				want = append(want, sb.String())
			}
		}
		size := rapid.IntRange(MinPartBytes, 8000).Draw(rt, "size")
		pieces := SpanPieces("", span, 0)
		parts := partsOf(pieces, size)
		assert.Len(rt, parts, CountParts(pieces, size))
		for _, p := range parts {
			assert.LessOrEqual(rt, len(p), size)
			assert.NotEmpty(rt, p)
			assert.True(rt, utf8.ValidString(p))
		}
		all := strings.ReplaceAll(strings.Join(parts, ""), "\n[this message goes on in the next part][the message above, going on]\n", "")
		at := 0
		for _, w := range want {
			i := strings.Index(all[at:], w)
			require.GreaterOrEqual(rt, i, 0, "a message is missing or cut")
			at += i + len(w)
		}
	})
}

func TestALongToolResultIsCutWithItsOrdinal(t *testing.T) {
	span := []Message{
		{Part: PartBody, Ordinal: 3, Role: RoleUser, Content: "look"},
		{Part: PartBody, Ordinal: 5, Role: RoleTool, ToolCallId: "c1", Content: strings.Repeat("row\n", 5000)},
		{Part: PartBody, Ordinal: 6, Role: RoleAssistant, Content: "found it"},
	}
	parts := partsOf(SpanPieces("the standing summary", span, 0), 2048)
	require.Len(t, parts, 3)
	assert.Contains(t, parts[0], "the standing summary")
	assert.Contains(t, parts[0], "look")
	assert.Contains(t, parts[1], "recall(5)")
	assert.Contains(t, parts[2], "found it")

	stubbed := partsOf(SpanPieces("", span, 512), 2048)
	require.Len(t, stubbed, 1, "a stub in place of the result")
	assert.Contains(t, stubbed[0], "recall(5)")
}

func TestASizeUnderTheLeastStillEnds(t *testing.T) {
	assert.NotZero(t, CountParts([]Piece{{Text: strings.Repeat("a", 5000)}}, 0))
	assert.Zero(t, CountParts(nil, 0))
}
