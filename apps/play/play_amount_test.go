package play

import (
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/hmi/gloss"
)

// A unit is spaced off the number only when it is a word, and a gloss goes
// before it.
func TestAmountText(t *testing.T) {
	assert.Equal(t, "72.5%", amountText(nil, 72.5, "%"))
	assert.Equal(t, "9G bytes", amountText(nil, 9e9, "bytes"))
	assert.Equal(t, "1,500", amountText(nil, 1500, ""))
	assert.Equal(t, "x", amountText(func(float64) string { return "x" }, 1500, "bytes"))
}

// The chart writes a value as the Table writes it: by the same resolution,
// from the column's alias or from a directive.
func TestAmountGlossIsTheTables(t *testing.T) {
	app := &PlayApp{}
	var cache glossResolution
	number := arrow.PrimitiveTypes.Float64
	schema := glossSchema(
		arrow.Field{Name: "stack", Type: arrow.ListOf(arrow.BinaryTypes.String)},
		arrow.Field{Name: "value@gloss/bytes", Type: number},
		arrow.Field{Name: "color", Type: number},
		arrow.Field{Name: "qs@gloss/duration;unit=s", Type: arrow.ListOf(number)},
		arrow.Field{Name: "name@text/markdown", Type: arrow.BinaryTypes.String},
	)
	value := app.amountGlossOf(&cache, schema, "value")
	require.NotNil(t, value.format)
	assert.Equal(t, app.glossColumns(schema)[1].inst.Inline(gloss.NumberCell(1536)).Text, value.format(1536))
	assert.Equal(t, "1.5 KiB", value.text(1536))
	assert.Equal(t, "-1.5 KiB", value.difference(-1536))
	assert.Nil(t, app.amountGlossOf(&cache, schema, "color").format)
	assert.Nil(t, app.amountGlossOf(&cache, schema, "absent").format)
	assert.Nil(t, app.amountGlossOf(&cache, schema, "name").format)
	assert.Nil(t, app.amountGlossOf(&cache, nil, "value").format)
	assert.Equal(t, "1m 05s", app.amountGlossOf(&cache, schema, "qs").text(65), "a list column's gloss is its items'")
	assert.Same(t, schema, cache.forSchema)
}

// Moments are positions: no amount, and as far apart as a span.
func TestAmountGlossOfMoments(t *testing.T) {
	app := &PlayApp{}
	var cache glossResolution
	g := app.amountGlossOf(&cache, glossSchema(arrow.Field{Name: "qs@gloss/epoch;unit=ms", Type: arrow.PrimitiveTypes.Float64}), "qs")
	require.NotNil(t, g.format)
	assert.Nil(t, g.amountOnly().format)
	assert.Equal(t, "-2m 00s", g.difference(-float64((2 * time.Minute).Milliseconds())))
	assert.Nil(t, g.notation())
}

func TestAmountNotation(t *testing.T) {
	app := &PlayApp{}
	for name, want := range map[string]bool{
		"v@gloss/bytes": true, "v@gloss/percent;unit=share": true, "v@gloss/percent;unit=percent": true,
		"v@gloss/duration;unit=s": true, "v@gloss/duration;unit=ms": false, "v@gloss/money;unit=EUR": false, "v": false,
	} {
		var cache glossResolution
		g := app.amountGlossOf(&cache, glossSchema(arrow.Field{Name: name, Type: arrow.PrimitiveTypes.Float64}), "v")
		assert.Equal(t, want, g.notation() != nil, name)
	}
}
