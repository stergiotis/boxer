package riskmatrix

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
)

// register is three risks, the second without an inherent rating.
func register() *Model {
	nan := math.NaN()
	return &Model{
		Ids:              []string{"R1", "R2", "R3"},
		Names:            []string{"Ransomware", "", "Warehouse fire"},
		PLo:              []float64{0.03, 0.2, 0.002},
		PHi:              []float64{0.15, 0.6, 0.01},
		ImpactLo:         []float64{800e3, 20e3, 2e6},
		ImpactHi:         []float64{12e6, 400e3, 40e6},
		InherentPLo:      []float64{0.10, nan, 0.004},
		InherentPHi:      []float64{0.35, nan, 0.02},
		InherentImpactLo: []float64{1.5e6, nan, 3e6},
		InherentImpactHi: []float64{25e6, nan, 60e6},
	}
}

// One frame renders in either reading from a zero State.
func TestRendersAFrame(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	res := Render(Input{Ids: ids, Model: register(), State: &st})
	require.NoError(t, res.Err)
	assert.EqualValues(t, defaultWidth, res.Width)
	assert.Equal(t, -1, res.Clicked)

	st.Mode, st.ShowInherent = ModeContinuous, true
	res = Render(Input{Ids: ids, ScopeKey: "narrow", Model: register(), State: &st, Width: 400, Height: 300})
	require.NoError(t, res.Err)
	assert.EqualValues(t, 400, res.Width)
}

// A matrix that cannot be drawn says why instead of drawing nothing.
func TestBrokenInputIsReported(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	assert.Error(t, Render(Input{Model: register(), State: &st}).Err, "no id stack")
	assert.Error(t, Render(Input{Ids: ids, Model: register()}).Err, "no state")
	assert.Error(t, Render(Input{Ids: ids, Model: &Model{}, State: &st}).Err, "no risks")

	m := register()
	m.PLo[1] = 0
	assert.ErrorContains(t, Render(Input{Ids: ids, Model: m, State: &st}).Err, "R2")

	m = register()
	m.InherentPHi = nil
	assert.Error(t, m.Validate(), "inherent columns are all or none")

	assert.Error(t, Render(Input{Ids: ids, Model: register(), State: &st,
		Bands: Bands{LikelihoodEdges: []float64{0.1, 0.01}}}).Err, "descending edges")
}

func formatEuro(v float64) string { return "€" + FormatCompact(v) }

// The default bands carry the geometric labels a register is read by.
func TestDefaultBandLabels(t *testing.T) {
	b, err := Bands{}.resolved()
	require.NoError(t, err)
	assert.Equal(t, []string{"< 1 in 100 yr", "1 in 30–100 yr", "1 in 10–30 yr", "1 in 3–10 yr", "> 1 in 3 yr"},
		b.likelihoodLabels())
	assert.Equal(t, []string{"< 100k", "100k–500k", "500k–2.5m", "2.5m–12.5m", "> 12.5m"},
		b.impactLabels(FormatCompact), "the default formatter assumes no unit")
	assert.Equal(t, []string{"< €100k", "€100k–500k", "€500k–2.5m", "€2.5m–12.5m", "> €12.5m"},
		b.impactLabels(formatEuro), "a formatter's leading symbol is shared across a range")
	assert.Equal(t, []string{"< €3k", "€3k–20k", "€20k–100k", "€100k–500k", "> €500k"},
		b.shadeLabels(formatEuro))
	assert.Equal(t, []string{"< CHF 100k", "CHF 100k–500k"},
		b.impactLabels(func(v float64) string { return "CHF " + FormatCompact(v) })[:2], "so is a code")
	assert.Equal(t, []string{"< 100k m", "100k m–500k m"},
		b.impactLabels(func(v float64) string { return FormatCompact(v) + " m" })[:2], "a trailing unit stays on both")

	b.LikelihoodLabels = []string{"rare", "unlikely", "possible", "likely", "almost certain"}
	assert.Equal(t, "rare", b.likelihoodLabels()[0], "labels of the right length replace the derived ones")
	b.ImpactLabels = []string{"too", "few"}
	assert.Equal(t, "< €100k", b.impactLabels(formatEuro)[0], "labels of the wrong length are ignored")
}

// A cell's shade is the expected loss at its centre, so the grid darkens
// toward the high-risk corner and never by adding ranks.
func TestCellShadeIsExpectedLoss(t *testing.T) {
	b, err := Bands{}.resolved()
	require.NoError(t, err)
	assert.Equal(t, 0, b.cellShade(0, 0))
	assert.Equal(t, 4, b.cellShade(4, 4))
	for li := range 5 {
		for ii := range 4 {
			assert.LessOrEqual(t, b.cellShade(li, ii), b.cellShade(li, ii+1), "monotone in impact")
		}
	}
	// (likelihood 1 in 3–10, impact < €100k): 0.17 × 31.6k ≈ 5.5k a year.
	assert.Equal(t, 1, b.cellShade(3, 0))
}

func TestFormatCompact(t *testing.T) {
	for v, want := range map[float64]string{0: "0", 950: "950", 20e3: "20k", 2.5e6: "2.5m", 12.5e6: "12.5m", 3e9: "3bn", 1.25e3: "1.25k", 999.6e3: "1m", 0.1234: "0.123"} {
		assert.Equal(t, want, FormatCompact(v), "%v", v)
	}
	assert.Equal(t, "€500k–2.5m", amountBandLabel(500e3, 2.5e6, false, false, formatEuro))
}

// A zero Bands anchors the impact edges and the shades on the register: a
// register in the millions lands on the historical 100k, one in hours on 1, and
// its risks spread across the middle bands rather than all falling in the first.
func TestBandsFollowTheRegistersMagnitude(t *testing.T) {
	inMillions := Bands{}.forModel(register())
	assert.Equal(t, DefaultBands().ImpactEdges, inMillions.ImpactEdges, "a register in the millions keeps the default edges")
	assert.Equal(t, DefaultBands().ShadeEdges, inMillions.ShadeEdges)

	hours := register()
	for _, s := range [][]float64{hours.ImpactLo, hours.ImpactHi, hours.InherentImpactLo, hours.InherentImpactHi} {
		for i := range s {
			s[i] /= 200e3 // 800k–12m becomes 4–60 h
		}
	}
	b, err := Bands{}.forModel(hours).resolved()
	require.NoError(t, err)
	assert.Equal(t, []float64{0.1, 1, 5, 25, 125, 1000}, b.ImpactEdges)
	assert.InDeltaSlice(t, []float64{0.03, 0.2, 1, 5}, b.ShadeEdges, 1e-9)
	seen := map[int]bool{}
	for i := range hours.Len() {
		seen[bandIndex(b.ImpactEdges, gmean(hours.ImpactLo[i], hours.ImpactHi[i]))] = true
	}
	assert.GreaterOrEqual(t, len(seen), 2, "the risks do not collapse into one band")
	assert.Equal(t, DefaultBands().cellShade(3, 2), b.cellShade(3, 2), "the shading does not depend on the scale")

	keep := []float64{1, 2, 3}
	assert.Equal(t, keep, Bands{ImpactEdges: keep}.forModel(register()).ImpactEdges, "a host's edges are kept")
	assert.Equal(t, keep, Bands{ImpactEdges: []float64{1, 2}, ShadeEdges: keep}.forModel(register()).ShadeEdges)
}

func TestImpactAxisTitle(t *testing.T) {
	assert.Equal(t, "Impact if it happens (range midpoint)", impactAxisTitle(""))
	assert.Equal(t, "Impact if it happens (EUR, range midpoint)", impactAxisTitle("EUR"))
}

// A pointer over a dot comes back as its hit region's hover, a click on it
// as the region's click; the canvas itself is no longer read.
func TestHoverAndClickOnADot(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	m := register()
	in := Input{Ids: ids, ScopeKey: "m", Model: m, State: &st}
	var dot widgethandle.WidgetHandle
	for range c.IdScope(ids.PrepareStr("m")) {
		for range c.IdScope(ids.PrepareStr("risks")) {
			dot = widgethandle.Make(ids.PrepareSeq(2).Derive())
		}
	}
	sm := c.CurrentApplicationState.StateManager
	sm.ScriptResponse(dot, c.HoveredResponseFlags|c.PrimaryClickedResponseFlags)
	res := Render(in)
	require.NoError(t, res.Err)
	assert.Equal(t, 2, res.Hovered)
	assert.Equal(t, 2, res.Clicked)

	sm.ScriptReset()
	res = Render(in)
	assert.Equal(t, -1, res.Hovered, "no region hovered, nothing hovered")
	assert.Equal(t, -1, res.Clicked)

	st.SetSelected(1)
	assert.Equal(t, 1, st.Selected())
	st.SetSelected(-1)
	assert.Equal(t, -1, st.Selected())
}

// Every dot and every cell carries the name a reader and a scene find it by.
func TestRegionsAreNamed(t *testing.T) {
	f := newFrame(Input{Model: register(), State: &State{}}, DefaultBands())
	var dots, keys []string
	cells := 0
	for _, mk := range f.marks {
		assert.NotEmpty(t, mk.label)
		if mk.key {
			keys = append(keys, mk.label)
		} else if mk.risk >= 0 {
			dots = append(dots, mk.label)
		} else {
			cells++
		}
	}
	assert.Equal(t, []string{"R1 · Ransomware", "R2", "R3 · Warehouse fire"}, dots)
	assert.Equal(t, []string{"Key: R1 · Ransomware", "Key: R3 · Warehouse fire", "Key: R2"}, keys,
		"the key lists the largest expected loss first")
	assert.Equal(t, 25, cells)
}

// appetites is register with an appetite each: R1 (about 208k a year) and R3
// (about 40k) are over theirs, R2 (about 31k) is not.
func appetites() *Model {
	m := register()
	m.Appetite = []float64{100e3, 100e3, 20e3}
	return m
}

func TestOutsideAppetite(t *testing.T) {
	m := appetites()
	require.NoError(t, m.Validate())
	assert.InDelta(t, 207.8e3, m.ExpectedLoss(0), 100)
	assert.True(t, m.OutsideAppetite(0))
	assert.False(t, m.OutsideAppetite(1))
	assert.True(t, m.OutsideAppetite(2))
	outside, of := m.AppetiteCount()
	assert.Equal(t, [2]int{2, 3}, [2]int{outside, of})
	assert.Equal(t, []int{0, 2, 1}, m.keyOrder(), "outside appetite first, the largest loss first")
	_, ok := m.commonAppetite()
	assert.False(t, ok, "different appetites are no one line")

	m.Appetite = []float64{100e3, math.NaN(), 100e3}
	a, ok := m.commonAppetite()
	assert.True(t, ok, "a risk that states none does not disagree")
	assert.EqualValues(t, 100e3, a)
	assert.False(t, m.OutsideAppetite(1), "no appetite stated, nothing to be outside of")
	outside, of = m.AppetiteCount()
	assert.Equal(t, [2]int{1, 2}, [2]int{outside, of})

	m.Appetite = m.Appetite[:2]
	assert.ErrorContains(t, m.Validate(), "Appetite")
	assert.Equal(t, []int{0, 2, 1}, register().keyOrder(), "with no appetite the losses alone decide")
}

// The tooltip says what the matrix is about: the loss a risk's ranges come to,
// and that loss against its appetite.
func TestRiskTip(t *testing.T) {
	f := labelFrame(t, Input{Model: appetites(), State: &State{}, FormatImpact: formatEuro})
	assert.Equal(t, "Likelihood 3%–15% / yr, 1 in 6.7–33 yr\nImpact €800k–€12m\n"+
		"Expected loss about €210k / yr\nAppetite €100k / yr · outside\nInherent 10%–35% / yr, €1.5m–€25m", f.riskTip(0))
	assert.Contains(t, f.riskTip(1), "Appetite €100k / yr · within")
	f = labelFrame(t, Input{Model: register(), State: &State{}})
	assert.NotContains(t, f.riskTip(0), "Appetite")
	assert.Empty(t, periodRangeText(0.5, 3), "more than once a year has no period")
	assert.Equal(t, "1 in 20 yr", periodRangeText(0.05, 0.05))
}

func TestCellRisksText(t *testing.T) {
	assert.Equal(t, "No risk here", cellRisksText(nil))
	assert.Equal(t, "1 risk: R1", cellRisksText([]string{"R1"}))
	assert.Equal(t, "8 risks: a, b, c, d, e, f and 2 more", cellRisksText([]string{"a", "b", "c", "d", "e", "f", "g", "h"}))
}

// Long ids keep their distinguishing end in the key, and what has no room is
// said to be the smaller part.
func TestKeyOfALongRegister(t *testing.T) {
	m := &Model{}
	for i := range 45 {
		m.Ids = append(m.Ids, fmt.Sprintf("RISK-2026-%03d", i))
		m.Names = append(m.Names, "Key supplier becomes insolvent during the peak season")
		m.PLo, m.PHi = append(m.PLo, 0.03), append(m.PHi, 0.15)
		m.ImpactLo, m.ImpactHi = append(m.ImpactLo, 1e3*float64(i+1)), append(m.ImpactHi, 1e4*float64(i+1))
	}
	f := labelFrame(t, Input{Model: m, State: &State{}, Width: 980, Height: 380})
	require.NotEmpty(t, f.keyRows)
	assert.Equal(t, 44, f.keyRows[0], "the largest loss leads")
	assert.Equal(t, 45, len(f.keyRows)+f.keyMore)
	assert.Equal(t, m.Ids[44], monoElide(m.Ids[44], f.keyIdW), "the id is whole")
	assert.LessOrEqual(t, f.keyW, float32(980*0.34)+0.01)
	assert.Equal(t, "+37 more, smaller losses", keyMoreText(37, 0, 0))
	assert.Equal(t, "+37 more, 5 outside appetite", keyMoreText(37, 5, 45))
	assert.Equal(t, "+37 more, none outside appetite", keyMoreText(37, 0, 45))
}

// The appetite's line is named inside the plot wherever it runs.
func TestAppetiteLabelStaysInThePlot(t *testing.T) {
	f := labelFrame(t, Input{Model: register(), State: &State{Mode: ModeContinuous}, Width: 900, Height: 400})
	for a := 1.0; a < 1e10; a *= 10 {
		x, y, ok := f.appetiteLabelAt(a)
		crosses := a > f.xMin*f.yMin*(1+1e-6) && a < f.xMax*f.yMax*(1-1e-6)
		assert.Equal(t, crosses, ok, "%g", a)
		if ok {
			assert.True(t, x >= f.ml && x <= f.ml+f.pw && y >= f.mt && y <= f.mt+f.ph, "%g at (%v,%v)", a, x, y)
		}
	}

	// A dot where the label would stand moves it down the line.
	x, y, _ := f.appetiteLabelAt(1e5)
	f.res[0] = [2]float32{x + 20, y + 5}
	x2, y2, ok := f.appetiteLabelAt(1e5)
	assert.True(t, ok)
	assert.Greater(t, y2, y)
	assert.True(t, f.clearOfDots(x2, y2, x2+40, y2+10))
}

// Pointing at a row of the key is pointing at its dot.
func TestKeyRowIsItsDot(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var row widgethandle.WidgetHandle
	for range c.IdScope(ids.PrepareStr("k")) {
		for range c.IdScope(ids.PrepareStr("key")) {
			row = widgethandle.Make(ids.PrepareSeq(2).Derive())
		}
	}
	c.CurrentApplicationState.StateManager.ScriptResponse(row, c.HoveredResponseFlags|c.PrimaryClickedResponseFlags)
	res := Render(Input{Ids: ids, ScopeKey: "k", Model: appetites(), State: &State{}})
	require.NoError(t, res.Err)
	assert.Equal(t, 2, res.Hovered)
	assert.Equal(t, 2, res.Clicked)
}

// TestLabelSitsOppositeTheArrow: the label continues the arrow's direction
// past the residual dot, so the shaft arriving from the inherent position
// never crosses it.
func TestLabelSitsOppositeTheArrow(t *testing.T) {
	res := [2]float32{100, 100}
	cases := []struct {
		inh    [2]float32
		ah, av uint8
	}{
		{[2]float32{160, 40}, anchorEnd, anchorTop},      // moved down-left: label below-left
		{[2]float32{40, 100}, anchorStart, anchorCenter}, // moved right: label right
		{[2]float32{100, 40}, anchorMiddle, anchorTop},   // moved straight down: label below
	}
	for _, tc := range cases {
		x, y, ah, av := labelAwayFromArrow(tc.inh, res, dotR)
		if ah != tc.ah || av != tc.av {
			t.Errorf("inherent %v: anchors (%d,%d), want (%d,%d)", tc.inh, ah, av, tc.ah, tc.av)
		}
		// The label point lies on the far side of the dot from the inherent mark.
		toInh := (tc.inh[0]-res[0])*(x-res[0]) + (tc.inh[1]-res[1])*(y-res[1])
		if toInh >= 0 {
			t.Errorf("inherent %v: label at (%.1f,%.1f) is on the arrow's side", tc.inh, x, y)
		}
	}
}

// labelFrame is the frame Render would build for the input.
func labelFrame(t *testing.T, in Input) *frame {
	t.Helper()
	bands, err := in.Bands.forModel(in.Model).resolved()
	require.NoError(t, err)
	return newFrame(in, bands)
}

// labelRect is the box a placed label's text takes.
func labelRect(m *Model, pl pointlabel.Placement) (x0, y0, x1, y1 float32) {
	w := implot.EstimateTextWidth(m.Ids[pl.Index], styletokens.CaptionPt)
	h := float32(styletokens.CaptionPt) + 2
	x0 = pl.X - float32(pl.AnchorH)*w/2
	y0 = pl.Y - float32(pl.AnchorV)*h/2
	return x0, y0, x0 + w, y0 + h
}

// Risks rated alike share a spot. Each is still named, no label over
// another or over a dot.
func TestLabelsOfDotsThatShareASpotAreAllDrawn(t *testing.T) {
	const n = 5
	m := &Model{}
	for i := range n {
		m.Ids = append(m.Ids, "R"+string(rune('1'+i)))
		m.PLo, m.PHi = append(m.PLo, 0.03), append(m.PHi, 0.15)
		m.ImpactLo, m.ImpactHi = append(m.ImpactLo, 800e3), append(m.ImpactHi, 12e6)
	}
	for _, mode := range []ModeE{ModeBanded, ModeContinuous} {
		st := State{Mode: mode}
		f := labelFrame(t, Input{Model: m, State: &st})
		place, placed := f.layoutLabels()
		require.Len(t, place, n, "mode %d", mode)
		for i := range n {
			assert.True(t, placed[i])
		}
		for a := range place {
			ax0, ay0, ax1, ay1 := labelRect(m, place[a])
			for b := a + 1; b < len(place); b++ {
				bx0, by0, bx1, by1 := labelRect(m, place[b])
				assert.False(t, ax0 < bx1 && bx0 < ax1 && ay0 < by1 && by0 < ay1, "labels %d and %d overlap", a, b)
			}
			dx, dy := f.res[0][0], f.res[0][1]
			nx, ny := min(max(dx, ax0), ax1), min(max(dy, ay0), ay1)
			assert.Greater(t, float32(math.Hypot(float64(nx-dx), float64(ny-dy))), dotR, "label %d covers the dot", a)
		}
		// The first has the place a lone dot's label has: right of it.
		assert.Zero(t, place[0].Leader)
		x0, y0, _, y1 := labelRect(m, place[0])
		assert.InDelta(t, f.res[0][0]+dotR+labelGap, x0, 0.01)
		assert.InDelta(t, f.res[0][1], (y0+y1)/2, 0.01)
	}
}

// With nothing in the way a label is where it was before it was placed:
// right of its dot, or past the dot on the arrow's line.
func TestALabelWithRoomSitsAtItsHome(t *testing.T) {
	m := register()
	st := State{ShowInherent: true}
	f := labelFrame(t, Input{Model: m, State: &st})
	place, _ := f.layoutLabels()
	require.Len(t, place, m.Len())
	for _, pl := range place {
		i := int(pl.Index)
		x, y, ah, av := f.labelHome(i)
		w := implot.EstimateTextWidth(m.Ids[i], styletokens.CaptionPt)
		h := float32(styletokens.CaptionPt) + 2
		x0, y0, _, _ := labelRect(m, pl)
		assert.InDelta(t, x-float32(ah)*w/2, x0, 0.01, "risk %d", i)
		assert.InDelta(t, y-float32(av)*h/2, y0, 0.01, "risk %d", i)
		assert.Zero(t, pl.Leader)
	}
	// The same frame again gives the same layout.
	again, _ := labelFrame(t, Input{Model: m, State: &st}).layoutLabels()
	assert.Equal(t, place, again)
}

// A line of equal loss that does not cross the plot has no place for its
// label, which would be drawn over the axis labels or outside the frame.
func TestIsoLabelsStayInThePlot(t *testing.T) {
	narrow := &Model{Ids: []string{"R1"}, PLo: []float64{1.5e-4}, PHi: []float64{8e-4},
		ImpactLo: []float64{1.5e5}, ImpactHi: []float64{8e5}}
	for name, in := range map[string]Input{
		"wide":   {Model: register(), State: &State{Mode: ModeContinuous}, Width: 600, Height: 400},
		"narrow": {Model: narrow, State: &State{Mode: ModeContinuous}, Width: 600, Height: 400},
	} {
		f := labelFrame(t, in)
		f.xMin, f.xMax, f.yMin, f.yMax = 1e5, 1e6, 1e-4, 1e-3
		if name == "wide" {
			f = labelFrame(t, in)
		}
		drawn := 0
		for e := 1e-3; e < 1e12; e *= 10 {
			x, y, _, _, ok := f.isoLabelAt(e)
			crosses := e > f.xMin*f.yMin*(1+1e-6) && e < f.xMax*f.yMax*(1-1e-6)
			if ok != crosses {
				t.Errorf("%s: loss %g crosses the plot: %v, labelled: %v", name, e, crosses, ok)
			}
			if !ok {
				continue
			}
			drawn++
			if x < f.ml || x > f.ml+f.pw+4 || y < f.mt-4 || y > f.mt+f.ph+4 {
				t.Errorf("%s: loss %g is labelled at (%v,%v), outside the plot", name, e, x, y)
			}
		}
		assert.NotZero(t, drawn, name)
	}
}

// On a narrow canvas the likelihood labels keep their whole text, and the
// impact axis names its boundaries where the ranges have no room.
func TestNarrowAxisLabels(t *testing.T) {
	f := labelFrame(t, Input{Model: appetites(), State: &State{}, Width: 496, Height: 320, FormatImpact: formatEuro})
	assert.False(t, f.key)
	for _, l := range f.bands.likelihoodLabels() {
		assert.Equal(t, l, monoElide(l, f.ml-axisLabelGap-4))
	}
	assert.False(t, f.impactLabelsFit(f.bands.impactLabels(formatEuro)))
	wide := labelFrame(t, Input{Model: appetites(), State: &State{}, Width: 980, Height: 380, FormatImpact: formatEuro})
	assert.True(t, wide.impactLabelsFit(wide.bands.impactLabels(formatEuro)))
	assert.Len(t, wide.keyRows, 3)
}
