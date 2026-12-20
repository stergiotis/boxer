package lwlens_test

import (
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/lwlens"
	"github.com/stergiotis/boxer/public/semistructured/leeway/lwread"
	"github.com/stretchr/testify/require"
)

func TestModelFromRead_DerivesRowsSlotsAndSeries(t *testing.T) {
	rm := &lwread.Model{
		Records: []lwread.Record{
			{
				Label: "entity-1",
				Attributes: []lwread.Attribute{
					{
						Plain:   true,
						Section: "entity-timestamp",
						Values:  []lwread.Value{{Column: "ts", Type: "u64", Shape: lwread.ShapeScalar, Items: []lwread.Item{{Text: "100", Raw: "100"}}}},
					},
					{
						Section: "f64",
						Named:   &lwread.Membership{Text: "watts"},
						Values:  []lwread.Value{{Column: "value", Type: "f64", Shape: lwread.ShapeScalar, Items: []lwread.Item{{Text: "42.5", Raw: "42.5"}}}},
					},
					{
						Section: "samples",
						Named:   &lwread.Membership{Text: "trace"},
						Values: []lwread.Value{{
							Column: "value",
							Type:   "f64",
							Shape:  lwread.ShapeList,
							Items:  []lwread.Item{{Text: "1", Raw: "1"}, {Text: "2.5", Raw: "2.5"}},
						}},
					},
				},
			},
		},
	}

	m := lwlens.ModelFromRead(rm)
	require.Len(t, m.Rows, 1)
	require.Equal(t, "entity-1", m.Rows[0].Label)
	require.Equal(t, []string{lwlens.PlainSection, "f64", "samples"}, m.Sections)
	require.Len(t, m.Slots, 3)

	require.True(t, m.Slots[0].Plain)
	require.True(t, m.Slots[0].NumericType)
	require.Equal(t, "f64·watts", m.Slots[1].Label())
	require.True(t, m.Slots[1].NumericType)

	cWatts, ok := m.Rows[0].Cell(1)
	require.True(t, ok)
	require.True(t, cWatts.HasNum)
	require.InDelta(t, 42.5, cWatts.Num, 1e-9)

	cTrace, ok := m.Rows[0].Cell(2)
	require.True(t, ok)
	require.Equal(t, []float64{1, 2.5}, cTrace.Series)
}
