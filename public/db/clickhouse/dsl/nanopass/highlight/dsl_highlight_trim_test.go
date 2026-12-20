package highlight

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// trimRangeScan is trimRange as a walk over every span, the reference the
// bounded walk must agree with.
func trimRangeScan(spans []Span, r Range) (out Range) {
	if r.Stop <= r.Start {
		return Range{Start: r.Start, Stop: r.Start}
	}
	found := false
	for i := range spans {
		s := spans[i]
		if s.Stop <= r.Start || s.Start >= r.Stop || !significant(s) {
			continue
		}
		out.Start = max(s.Start, r.Start)
		found = true
		break
	}
	if !found {
		return Range{Start: r.Start, Stop: r.Start}
	}
	for i := len(spans) - 1; i >= 0; i-- {
		s := spans[i]
		if s.Stop <= r.Start || s.Start >= r.Stop || !significant(s) {
			continue
		}
		out.Stop = min(s.Stop, r.Stop)
		break
	}
	if out.Stop < out.Start {
		out.Stop = out.Start
	}
	return
}

// Trimming a range reads the spans inside it alone, and answers as a walk
// over all of them does, for every range of a few statements.
func TestTrimRangeAgreesWithAWalkOverAllSpans(t *testing.T) {
	for _, sql := range []string{
		"SELECT f( a , /* c */ b ,\n  g(1, 2) ) FROM t",
		"SELECT * FROM values('a Int64, b String', (1, 'x'), ( 2 , 'y' ) , (3,'z'))",
		"  -- only a comment\n  ",
		"SELECT CAST(x AS String), [1, 2, 3][2]",
		"",
	} {
		spans := HighlightLex(sql)
		for start := -1; start <= len(sql)+1; start++ {
			for stop := start - 1; stop <= len(sql)+1; stop++ {
				r := Range{Start: start, Stop: stop}
				require.Equal(t, trimRangeScan(spans, r), trimRange(spans, r), "%q %v", sql, r)
			}
		}
	}
}

// The completion site of a buffer of many arguments is found in time that
// grows with the buffer, not with its square: a notebook's records are
// values lists of thousands of rows.
func TestSiteAtIsNotQuadraticInTheArguments(t *testing.T) {
	var b strings.Builder
	b.WriteString("SELECT * FROM values('a Float64, b String, c Nullable(Float64)',\n")
	for i := 0; i < 6000; i++ {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString("  (" + strconv.Itoa(i) + ".5, 'row " + strconv.Itoa(i) + "', NULL)")
	}
	b.WriteString(")")
	sql := b.String()
	// The walk over all spans takes tens of seconds here.
	const limit = 2 * time.Second
	// The fastest of three: one alone can be held up by a busy machine.
	fastest := time.Hour
	for try := 0; try < 3 && fastest >= limit; try++ {
		t0 := time.Now()
		site := SiteAtIn(sql, len(sql)/2)
		fastest = min(fastest, time.Since(t0))
		assert.NotEmpty(t, site.Frames)
	}
	assert.Less(t, fastest, limit, "SiteAt over %d bytes", len(sql))
}
