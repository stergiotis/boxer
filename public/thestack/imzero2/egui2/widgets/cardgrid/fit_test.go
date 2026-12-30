package cardgrid

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// Every line drawn fits its slot, the lines stay in budget, and what is left
// out ends in an ellipsis.
func TestFitLines(t *testing.T) {
	f := textmetrics.Proportional(13)
	const avail = 180
	path := "/srv/archive/2026/03/02/sensors/north-pier/anemometer/raw/" + strings.Repeat("0", 60) + "17.parquet"
	for _, tc := range []struct {
		name, text string
		lines      int
		cut        bool
	}{
		{"empty", "", 2, false},
		{"fits", "Harbour at dusk", 1, false},
		{"one line of a sentence", "a sentence that goes on for longer than its slot", 1, true},
		{"wraps within the budget", "a sentence that takes two lines", 2, false},
		{"a path with no spaces", path, 2, true},
		{"no break opportunity at all", strings.Repeat("0", 400), 3, true},
		{"line breaks count", "one\ntwo\nthree\nfour", 3, true},
		{"a trailing line break is not a cut", "one\ntwo\n", 2, false},
		{"a long body", strings.Repeat("words and more words ", 5000), 4, true},
		{"wide glyphs", strings.Repeat("日本語", 40), 2, true},
	} {
		var st State
		out, cut := st.fitLines(tc.text, avail, f, tc.lines)
		assert.Equal(t, tc.cut, cut, tc.name)
		assert.Equal(t, tc.cut, strings.HasSuffix(out, textmetrics.Ellipsis), "%s: %q", tc.name, out)
		assert.NotContains(t, out, " "+textmetrics.Ellipsis, tc.name)
		lines := strings.Split(out, "\n")
		assert.LessOrEqual(t, len(lines), tc.lines, tc.name)
		for _, l := range lines {
			assert.LessOrEqual(t, textmetrics.Width(l, f), float32(avail), "%s: %q", tc.name, l)
		}
		if !tc.cut {
			assert.Equal(t, strings.Join(strings.Fields(tc.text), " "), strings.Join(strings.Fields(out), " "), tc.name)
		}
		again, cutAgain := st.fitLines(tc.text, avail, f, tc.lines)
		assert.Equal(t, out, again)
		assert.Equal(t, cut, cutAgain)
	}
}

func TestBreakAt(t *testing.T) {
	for _, tc := range []struct {
		s    string
		fit  int
		want int
	}{
		{"two words", 6, 4}, // after the space
		{"two words", 3, 3}, // the space itself falls to the next line
		{"/srv/archive", 8, 5},
		{"abcdef", 3, 3},
		{"日本", 0, 3}, // always a rune further
		{"short", 9, 5},
	} {
		assert.Equal(t, tc.want, breakAt(tc.s, tc.fit), "%q at %d", tc.s, tc.fit)
	}
}

func TestMoreFacts(t *testing.T) {
	m := &Model{FactLabel: []string{"a", "b", "c"}, FactValue: []string{"1", "2", "3"}}
	assert.Equal(t, "b: 2\nc: 3", m.moreFacts(1, 3, 0))
	assert.Equal(t, "c: 3\nand 1 further value", m.moreFacts(2, 3, 1))
	assert.Equal(t, "4 further values", m.moreFacts(3, 3, 4))
}

func TestScrollPoint(t *testing.T) {
	for _, tc := range []struct {
		name           string
		offset, lo, hi float32
		middle         float32
		ok             bool
	}{
		{"a card in view moves nothing", 100, 150, 350, 0, false},
		{"a card below comes in at the foot", 100, 350, 550, 400, true},
		{"a card above comes in at the head", 300, 100, 300, 250, true},
		{"a card taller than the view shows its head", 0, 400, 900, 550, true},
	} {
		middle, ok := scrollPoint(tc.offset, 300, tc.lo, tc.hi)
		assert.Equal(t, tc.ok, ok, tc.name)
		assert.Equal(t, tc.middle, middle, tc.name)
	}
}

func TestRenderEmptyAndSelected(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var st State
	res := Render(Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Model: &Model{}, State: &st})
	assert.Equal(t, Result{Clicked: -1, Moved: -1, Toggled: -1}, res)

	m := &Model{Count: 2, Slots: SlotsTitle | SlotsFacts, Title: []string{"one", strings.Repeat("two ", 100)},
		FactOff: []int32{0, 1, 9}}
	for range 9 {
		m.FactLabel = append(m.FactLabel, "label")
		m.FactValue = append(m.FactValue, "value")
	}
	st.SetSelected(1)
	res = Render(Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Model: m, State: &st})
	assert.Equal(t, int32(-1), res.Clicked)
	assert.NotEmpty(t, st.fit, "what the slots draw is remembered")
}
