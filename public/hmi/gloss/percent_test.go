package gloss

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPercent(t *testing.T) {
	share, percent := instFor(t, "p@gloss/percent;unit=share"), instFor(t, "p@gloss/percent;unit=percent")
	assert.Equal(t, "12.5%", share.Inline(NumberCell(0.125)).Text)
	assert.Equal(t, "0.12%", percent.Inline(NumberCell(0.125)).Text)
	assert.Equal(t, "n/a", share.Inline(TextCell{S: "n/a", K: ValueKindText}).Text)
	d, declared := Default().ParseColumn("p@gloss/percent")
	assert.True(t, declared)
	assert.Contains(t, d.Reason, "requires unit=share|percent")
}

func TestNumberFormat(t *testing.T) {
	assert.Nil(t, NumberFormat(nil))
	assert.Nil(t, NumberFormat(instFor(t, "n@text/markdown")), "a gloss that takes no numbers")
	assert.Equal(t, "1.5 GiB", NumberFormat(instFor(t, "b@gloss/bytes"))(1.5*(1<<30)))
	assert.Equal(t, "1m 05s", NumberFormat(instFor(t, "d@gloss/duration;unit=s"))(65))
	assert.Equal(t, "0.1", NumberFormat(instFor(t, "r@gloss/raw"))(0.1))

	_, ok := NumberCell(1 << 60).Int64()
	assert.False(t, ok, "past what a float64 holds exactly")
	_, ok = NumberCell(-1).Uint64()
	assert.False(t, ok)
}
