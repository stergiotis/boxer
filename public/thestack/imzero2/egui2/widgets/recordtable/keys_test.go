package recordtable

import (
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// The keys step over group lines, stop at the ends, and stay put when there
// is no record row that way.
func TestStepLine(t *testing.T) {
	const lines = "GG..G...G" // G a group line, . a record row
	leaf := func(line int64) bool { return lines[line] == '.' }
	n := int64(len(lines))
	for _, tc := range []struct {
		name      string
		cur, page int64
		key       keycodes.Code
		want      int64
	}{
		{"down", 2, 4, keycodes.ArrowDown, 3},
		{"down over a group", 3, 4, keycodes.ArrowDown, 5},
		{"down at the end", 7, 4, keycodes.ArrowDown, 7},
		{"up over a group", 5, 4, keycodes.ArrowUp, 3},
		{"up at the top", 2, 4, keycodes.ArrowUp, 2},
		{"home", 6, 4, keycodes.Home, 2},
		{"end", 2, 4, keycodes.End, 7},
		{"page down", 2, 4, keycodes.PageDown, 6},
		{"page down past the end", 5, 20, keycodes.PageDown, 7},
		{"page up onto groups", 6, 20, keycodes.PageUp, 2},
		{"another key", 6, 4, keycodes.Enter, 6},
	} {
		assert.Equal(t, tc.want, stepLine(tc.cur, n, tc.page, tc.key, leaf), tc.name)
	}
}

// A fit is made again only while it measured few rows and more now show.
func TestThinFit(t *testing.T) {
	assert.False(t, thinFit(0, 0, 100), "no record row in view yet")
	assert.True(t, thinFit(0, 3, 100), "fitted over group lines alone")
	assert.False(t, thinFit(3, 5, 100))
	assert.True(t, thinFit(3, 6, 100))
	assert.False(t, thinFit(8, 40, 100), "enough rows measured")
	assert.False(t, thinFit(2, 2, 2), "the whole record measured")
}

func TestIsCutAndNumberLike(t *testing.T) {
	assert.False(t, isCut("", 0))
	assert.False(t, isCut("abc", 200))
	assert.True(t, isCut(strings.Repeat("abc", 30), 60))
	assert.True(t, numberLike(arrow.PrimitiveTypes.Float64))
	assert.True(t, numberLike(&arrow.Decimal128Type{Precision: 10, Scale: 2}))
	assert.False(t, numberLike(arrow.FixedWidthTypes.Boolean))
	assert.False(t, numberLike(arrow.BinaryTypes.String))
}
