package play

import (
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for `chart_opts.colors`: the palette colors it gives to series.

func TestParseChartColors(t *testing.T) {
	picks, notes := parseChartColors(" best open = 3, a=b=1 ,,open=0, open=8, open, =2, open=x")
	assert.Equal(t, []chartColorPick{{"best open", 2}, {"a=b", 0}}, picks, "the last = splits")
	assert.Len(t, notes, 5)
	assert.Contains(t, notes[0], "from 1 to 7")
}

func TestChartColorsNameTheirSeries(t *testing.T) {
	schema, rec := stepRecord(t)
	defer rec.Release()
	d, _ := chartFold(t, schema, rec)
	os := arrow.NewSchema([]arrow.Field{{Name: "colors", Type: arrow.BinaryTypes.String}}, nil)
	opts := chartRecord(t, os, func(b *array.RecordBuilder) {
		b.Field(0).(*array.StringBuilder).Append("best open=3, nope=1, open=9")
	})
	defer opts.Release()
	claim, reason := chartPanel{}.AcceptForChannel(chChartOpts, os, nil)
	require.Empty(t, reason)
	for range 2 { // the second frame reads the same row
		d.readOpts(opts, claim.(chartOptsClaim))
		slot, ok := d.colorOf(&d.lanes[1])
		assert.True(t, ok)
		assert.Equal(t, 2, slot)
		_, ok = d.colorOf(&d.lanes[0])
		assert.False(t, ok, "an entry past the palette gives no color")
		for _, line := range []string{d.statusLine(), d.staticWarning()} {
			assert.Contains(t, line, "names no series \"nope\"")
			assert.Contains(t, line, "\"open=9\" is not a series and a color")
		}
	}
	// A row without the column takes them back.
	d.readOpts(opts, noChartOptsClaim())
	assert.Empty(t, d.optsColors)
	assert.NotContains(t, d.statusLine(), "colors")
}

func TestAPictureHasNoSlackAndTakesNoInput(t *testing.T) {
	assert.Equal(t, float32(8), pageWheel.slack(8))
	assert.Zero(t, plotWheel{inert: true}.slack(8))
}
