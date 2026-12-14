package linediff

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func ops(d []Line) (out []OpE) {
	for _, l := range d {
		out = append(out, l.Op)
	}
	return
}

func TestDiffKeepsContextAndCutsTheRest(t *testing.T) {
	d := Diff("a\nb\nc\nd\ne\nf\ng\n", "a\nb\nC\nd\ne\nf\ng\nh\n")
	add, del := Counts(d)
	assert.Equal(t, 2, add)
	assert.Equal(t, 1, del)
	assert.Equal(t, []OpE{OpSame, OpSame, OpDel, OpAdd, OpSame, OpSame, OpSame, OpSame, OpAdd}, ops(d))

	d = Diff("1\n2\n3\n4\n5\n6\n7\n8\nx\n", "1\n2\n3\n4\n5\n6\n7\n8\ny\n")
	assert.Equal(t, OpGap, d[0].Op)
	assert.Empty(t, d[0].Text)
}

func TestDiffOfEqualTextsIsOneGap(t *testing.T) {
	d := Diff("same\n", "same\n")
	assert.Equal(t, []OpE{OpGap}, ops(d))
	assert.Empty(t, Diff("", ""))
}

func TestDiffFromAndToNothing(t *testing.T) {
	assert.Equal(t, []OpE{OpAdd, OpAdd}, ops(Diff("", "a\nb\n")))
	assert.Equal(t, []OpE{OpDel}, ops(Diff("a", "")))
}

// Past the table bound the middle is removed and added whole: coarse, and
// still a diff of the two texts.
func TestDiffPastTheTableBoundIsCoarse(t *testing.T) {
	old := strings.Repeat("o\n", 2100)
	new := strings.Repeat("n\n", 2100)
	add, del := Counts(Diff(old, new))
	assert.Equal(t, 2100, add)
	assert.Equal(t, 2100, del)
}
