package textmetrics

import (
	"math"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// fakeMeasurer gives every rune 10 points at any size, joins "fi" into one
// cluster, and refuses any text with a "?" in it.
type fakeMeasurer struct {
	calls int
}

func (inst *fakeMeasurer) Line(text string, f Font, into *Line) bool {
	inst.calls++
	var x float32
	for i := 0; i < len(text); {
		if text[i] == '?' {
			return false
		}
		n := 1
		if text[i] >= utf8.RuneSelf {
			_, n = utf8.DecodeRuneInString(text[i:])
		}
		adv := float32(10)
		if i+1 < len(text) && text[i:i+2] == "fi" {
			n, adv = 2, 15
		}
		into.Clusters = append(into.Clusters, Cluster{Start: i, End: i + n, X: x, Advance: adv})
		x += adv
		i += n
	}
	into.Width = x
	return true
}

func (inst *fakeMeasurer) Font(f Font) (FontMetrics, bool) {
	return FontMetrics{Ascent: f.Size, Descent: f.Size / 4, LineHeight: 1.25 * f.Size}, f.Face == FaceProportional
}

func install(t *testing.T) *fakeMeasurer {
	m := &fakeMeasurer{}
	SetMeasurer(m)
	t.Cleanup(func() { SetMeasurer(nil) })
	return m
}

func TestWithoutAMeasurerAWidthIsTheEstimate(t *testing.T) {
	SetMeasurer(nil)
	f := Proportional(10)
	require.False(t, HasMeasurer())
	require.InDelta(t, 3*10*GlyphWidthRatio, Width("abc", f), 1e-4)
	require.InDelta(t, 2*10*GlyphWidthRatio, Width("éü", f), 1e-4, "runes are counted, not bytes")
	require.InDelta(t, 2*10, Width("東京", f), 1e-4, "an East Asian wide rune is an em")
	require.Zero(t, Width("", f))
	require.False(t, Exact("abc", f))
	require.False(t, FontOf(f).Exact)
	require.InDelta(t, Width("abcdef", f), Width("ab\nabcdef\nabc", f), 1e-4, "the widest line")
}

func TestAMeasurerAnswersAndTheEstimateStandsInWhereItRefuses(t *testing.T) {
	m := install(t)
	f := Proportional(12)
	require.True(t, HasMeasurer())
	require.InDelta(t, 30, Width("abc", f), 1e-4)
	require.True(t, Exact("abc", f))
	require.InDelta(t, 3*12*GlyphWidthRatio, Width("a?c", f), 1e-4)
	require.False(t, Exact("a?c", f))
	require.True(t, FontOf(f).Exact)
	require.False(t, FontOf(Monospace(12)).Exact, "a face the measurer does not know is estimated")
	calls := m.calls
	require.Zero(t, Width("abc", Proportional(0)))
	require.Equal(t, calls, m.calls, "a size of 0 does not reach the measurer")
}

func TestAWidthIsShapedOnceAndAgainAfterTheMeasurerChanges(t *testing.T) {
	m := install(t)
	f := Proportional(12)
	Width("abc", f)
	Width("abc", f)
	Width("abc", f)
	require.Equal(t, 1, m.calls)
	Width("abc", Proportional(13))
	require.Equal(t, 2, m.calls, "another size is another text")
	Width("abc", Monospace(12))
	require.Equal(t, 3, m.calls, "and so is another face")

	SetMeasurer(nil)
	require.InDelta(t, 3*12*GlyphWidthRatio, Width("abc", f), 1e-4, "the answer of the measurer that left is not kept")
}

func TestTheWidthCacheKeepsWhatIsAskedForAgain(t *testing.T) {
	m := install(t)
	f := Proportional(12)
	Width("kept", f)
	text := make([]byte, 0, 8)
	for i := range 3 * widthCacheSize {
		text = append(text[:0], 'x', byte('a'+i%26), byte('a'+i/26%26), byte('a'+i/676%26))
		Width(string(text), f)
		if i%1000 == 0 {
			Width("kept", f)
		}
	}
	before := m.calls
	Width("kept", f)
	require.Equal(t, before, m.calls, "a text asked for throughout is still cached")
	state.mu.Lock()
	n := len(state.young) + len(state.old)
	state.mu.Unlock()
	require.LessOrEqual(t, n, 2*widthCacheSize+1)
}

func TestALinesPositionsAndAdvances(t *testing.T) {
	install(t)
	var l Line
	Shape("office", Proportional(12), &l) // o f fi c e → 10 10 15 10 10
	require.True(t, l.Exact)
	require.Len(t, l.Clusters, 5)
	require.InDelta(t, 55, l.Width, 1e-4)

	require.InDelta(t, 20, l.PositionToAdvance(2), 1e-4)
	require.InDelta(t, 20, l.PositionToAdvance(3), 1e-4, "inside the ligature is its start")
	require.InDelta(t, 35, l.PositionToAdvance(4), 1e-4)
	require.Zero(t, l.PositionToAdvance(-3))
	require.InDelta(t, 55, l.PositionToAdvance(99), 1e-4)

	require.Equal(t, 0, l.AdvanceToPosition(-5))
	require.Equal(t, 0, l.AdvanceToPosition(4))
	require.Equal(t, 1, l.AdvanceToPosition(6))
	require.Equal(t, 2, l.AdvanceToPosition(26), "the near side of the ligature")
	require.Equal(t, 4, l.AdvanceToPosition(29), "the far side: never inside it")
	require.Equal(t, 6, l.AdvanceToPosition(1000))

	require.Equal(t, 0, l.Fit(9))
	require.Equal(t, 2, l.Fit(34), "the ligature does not fit by half")
	require.Equal(t, 4, l.Fit(35))
	require.Equal(t, 6, l.Fit(55))

	Shape("ab\ncd", Proportional(12), &l)
	require.Equal(t, "ab", l.Text, "up to the first line break")
}

func TestElideCutsBetweenClustersAndFitsWhatItReturns(t *testing.T) {
	install(t)
	f := Proportional(12)
	require.Equal(t, "office", Elide("office", 55, f), "a text that fits is left alone")
	// The ellipsis is 10 wide. 44 leaves 34 for the prefix: "of", since the
	// ligature needs 35.
	got := Elide("office", 44, f)
	require.Equal(t, "of…", got)
	require.LessOrEqual(t, Width(got, f), float32(44))
	require.Equal(t, "offi…", Elide("office", 45, f))
	require.Equal(t, "", Elide("office", 19, f), "an ellipsis alone is not a label")
	require.Equal(t, "", Elide("office", 0, f))

	SetMeasurer(nil)
	got = Elide("a long label", 50, f)
	require.NotEmpty(t, got)
	require.LessOrEqual(t, Width(got, f), float32(50))
	require.Contains(t, got, Ellipsis)
}

func TestTheEstimateOfALineHasAClusterPerRune(t *testing.T) {
	SetMeasurer(nil)
	var l Line
	Shape("aé東", Proportional(10), &l)
	require.False(t, l.Exact)
	require.Equal(t, []Cluster{
		{Start: 0, End: 1, X: 0, Advance: 6.2},
		{Start: 1, End: 3, X: 6.2, Advance: 6.2},
		{Start: 3, End: 6, X: 12.4, Advance: 10},
	}, l.Clusters)
	require.InDelta(t, 22.4, l.Width, 1e-4)
}

func TestRowHeightIsAWholePixel(t *testing.T) {
	m := FontMetrics{LineHeight: 14.3}
	require.InDelta(t, 14, m.RowHeight(1), 1e-5)
	require.InDelta(t, 14.5, m.RowHeight(2), 1e-5)
	require.InDelta(t, 14, m.RowHeight(0), 1e-5)
}

func TestInvalidUTF8DoesNotPanicInElide(t *testing.T) {
	SetMeasurer(nil)
	bad := "ab\xffcd"
	var l Line
	Shape(bad, Proportional(12), &l)
	require.Equal(t, len(bad), l.Clusters[len(l.Clusters)-1].End)
	_ = Elide(bad, 20, Proportional(12))
}

func TestRTLFitAndAdvanceToPosition(t *testing.T) {
	// Visual order left-to-right for 3 RTL glyphs of 2 bytes each:
	// bytes [4:6] at X=0..10, [2:4] at X=10..20, [0:2] at X=20..30.
	l := Line{
		Text:  "אבג",
		Width: 30,
		Clusters: []Cluster{
			{Start: 4, End: 6, X: 0, Advance: 10},
			{Start: 2, End: 4, X: 10, Advance: 10},
			{Start: 0, End: 2, X: 20, Advance: 10},
		},
	}
	require.Equal(t, 4, l.Fit(22), "logical prefix [0:4] fits in 22pt (two 10pt clusters)")
	require.Equal(t, 2, l.Fit(12))
	require.Equal(t, 6, l.AdvanceToPosition(2), "left half of visual-left RTL cluster maps to logical End")
	require.Equal(t, 4, l.AdvanceToPosition(8), "right half of visual-left RTL cluster maps to logical Start")
	require.Equal(t, 0, l.AdvanceToPosition(100), "past right edge of RTL line clamps to logical start 0")
}

func TestBidiBoundaryDoesNotMisclassifyTrailingLTRCluster(t *testing.T) {
	// Visual order: LTR run [4:5], [5:6] followed by RTL run [2:4], [0:2].
	// Cluster [5:6] precedes [2:4] visually, which has a smaller Start, but is
	// not logically adjacent to it and must remain LTR.
	l := Line{
		Text:  "אבab",
		Width: 40,
		Clusters: []Cluster{
			{Start: 4, End: 5, X: 0, Advance: 10},
			{Start: 5, End: 6, X: 10, Advance: 10},
			{Start: 2, End: 4, X: 20, Advance: 10},
			{Start: 0, End: 2, X: 30, Advance: 10},
		},
	}
	require.Equal(t, 5, l.AdvanceToPosition(12), "left half of trailing LTR cluster [5:6] maps to logical Start 5")
	require.Equal(t, 6, l.AdvanceToPosition(18), "right half of trailing LTR cluster [5:6] maps to logical End 6")
	require.Equal(t, 4, l.AdvanceToPosition(22), "left half of RTL cluster [2:4] maps to logical End 4")
	require.Equal(t, 2, l.AdvanceToPosition(28), "right half of RTL cluster [2:4] maps to logical Start 2")
}

func TestWidthGuardsNaNAndNonPositiveSize(t *testing.T) {
	SetMeasurer(nil)
	require.Zero(t, Width("hello", Proportional(0)))
	require.Zero(t, Width("hello", Proportional(-5)))
	require.Zero(t, Width("hello", Proportional(float32(math.NaN()))))
}

// A caret and the advance it is drawn at agree in a right-to-left run, and a
// pointer past the end of a left-to-right line is at the text's end even when
// the line closes with such a run.
func TestCaretRoundTripsThroughARightToLeftRun(t *testing.T) {
	mixed := Line{
		Text:  "ab א" + "ב",
		Width: 50,
		Clusters: []Cluster{
			{Start: 0, End: 1, X: 0, Advance: 10},
			{Start: 1, End: 2, X: 10, Advance: 10},
			{Start: 2, End: 3, X: 20, Advance: 10},
			{Start: 5, End: 7, X: 30, Advance: 10},
			{Start: 3, End: 5, X: 40, Advance: 10},
		},
	}
	require.Equal(t, 7, mixed.AdvanceToPosition(1000))
	for _, adv := range []float32{0, 10, 20, 32, 42} {
		pos := mixed.AdvanceToPosition(adv)
		require.Equal(t, pos, mixed.AdvanceToPosition(mixed.PositionToAdvance(pos)), "advance %g", adv)
	}
	rtl := Line{
		Text: "אב", Width: 20,
		Clusters: []Cluster{{Start: 2, End: 4, X: 0, Advance: 10}, {Start: 0, End: 2, X: 10, Advance: 10}},
	}
	require.InDelta(t, 20, rtl.PositionToAdvance(0), 1e-4)
	require.InDelta(t, 10, rtl.PositionToAdvance(2), 1e-4)
	require.InDelta(t, 0, rtl.PositionToAdvance(4), 1e-4)
}
