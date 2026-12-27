package notebookview

import (
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func timesOf(zone string, at ...time.Time) arrow.Array {
	b := array.NewTimestampBuilder(memory.DefaultAllocator, &arrow.TimestampType{Unit: arrow.Millisecond, TimeZone: zone})
	defer b.Release()
	for _, t := range at {
		if t.IsZero() {
			b.AppendNull()
			continue
		}
		b.Append(arrow.Timestamp(t.UnixMilli()))
	}
	return b.NewArray()
}

// A column's times are written as coarsely as loses nothing of any of them.
func TestTimeTextIsAsCoarseAsTheColumn(t *testing.T) {
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		last  time.Time
		first string
		text  string
		utc   bool
	}{
		{"days", day.AddDate(0, 0, 1), "2026-11-02", "2026-11-03", false},
		{"minutes", day.Add(90 * time.Minute), "2026-11-02 00:00", "2026-11-02 01:30", true},
		{"seconds", day.Add(time.Second), "2026-11-02 00:00:00", "2026-11-02 00:00:01", true},
		{"fractions", day.Add(250 * time.Millisecond), "2026-11-02 00:00:00", "2026-11-02 00:00:00.25", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arr := timesOf("UTC", day, time.Time{}, tc.last)
			defer arr.Release()
			text, utc, ok := timeText(arr)
			require.True(t, ok)
			assert.Equal(t, tc.utc, utc)
			assert.Equal(t, tc.first, text(0))
			assert.Empty(t, text(1), "a NULL is empty, as in the un-glossed cell")
			assert.Equal(t, tc.text, text(2))
		})
	}
	for _, zone := range []string{"", "Europe/Zurich"} {
		arr := timesOf(zone, day)
		_, _, ok := timeText(arr)
		arr.Release()
		assert.False(t, ok, "zone %q keeps its own spelling", zone)
	}
}
