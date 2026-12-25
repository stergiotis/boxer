package impacttolerance

import (
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// services is four services under three scenarios, one estimate missing.
func services() *Model {
	return &Model{
		Services:       []string{"Order intake", "Warehouse dispatch", "Payroll", "Customer support"},
		ToleranceHours: []float64{24, 12, 72, 48},
		Scenarios:      []string{"Ransomware", "Cloud region outage", "Key supplier failure"},
		RecoveryHours: []float64{
			72, 10, 4,
			48, 6, 30,
			60, 8, math.NaN(),
			30, 20, 1,
		},
	}
}

// One frame renders from a zero State, its height following the rows.
func TestRendersAFrame(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	res := Render(Input{Ids: ids, Model: services(), State: &st})
	require.NoError(t, res.Err)
	assert.EqualValues(t, defaultWidth, res.Width)
	assert.Greater(t, res.Height, 4*defaultRowHeight)
	assert.Equal(t, NoPoint, res.Clicked)

	narrow := Render(Input{Ids: ids, ScopeKey: "narrow", Model: services(), State: &st, Width: 360, HideLegend: true})
	require.NoError(t, narrow.Err)
	assert.Less(t, narrow.Height, res.Height, "no legend row")
}

// A chart that cannot be drawn says why instead of drawing nothing.
func TestBrokenInputIsReported(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	assert.Error(t, Render(Input{Model: services(), State: &st}).Err, "no id stack")
	assert.Error(t, Render(Input{Ids: ids, Model: services()}).Err, "no state")
	assert.Error(t, Render(Input{Ids: ids, Model: &Model{}, State: &st}).Err, "no services")

	m := services()
	m.RecoveryHours = m.RecoveryHours[:5]
	assert.Error(t, Render(Input{Ids: ids, Model: m, State: &st}).Err, "a ragged matrix")

	m = services()
	m.ToleranceHours[2] = 0
	assert.ErrorContains(t, Render(Input{Ids: ids, Model: m, State: &st}).Err, "Payroll")

	assert.Error(t, Render(Input{Ids: ids, Model: services(), State: &st, MinHours: 10, MaxHours: 5}).Err)
}

// The breach count is per service and leaves out a scenario with no estimate.
func TestBreaches(t *testing.T) {
	m := services()
	over, of := m.breaches(0)
	assert.Equal(t, [2]int{1, 3}, [2]int{over, of})
	over, of = m.breaches(1)
	assert.Equal(t, [2]int{2, 3}, [2]int{over, of})
	over, of = m.breaches(2)
	assert.Equal(t, [2]int{0, 2}, [2]int{over, of})
	assert.Equal(t, "all within", breachText(0, 2))
	assert.Equal(t, "2 of 3 breach", breachText(2, 3))
}

// The axis runs from a duration rung at or below the data to one well past it.
func TestAxisRange(t *testing.T) {
	lo, hi := axisRange(1, 72)
	assert.Equal(t, [2]float64{1, 336}, [2]float64{lo, hi})
	lo, hi = axisRange(1.0/7200, 20000)
	assert.Equal(t, [2]float64{1.0 / 7200, 20000}, [2]float64{lo, hi}, "data past the ladder widens it")
	lo, _ = axisRange(0.1, 1)
	assert.Equal(t, 5.0/60, lo, "the rungs reach below an hour, for a column that declares minutes or seconds")
	assert.Equal(t, "30 s", FormatHours(30.0/3600))
	assert.Equal(t, "1 min", FormatHours(1.0/60))
	assert.Equal(t, "15 min", FormatHours(0.25))
	assert.Equal(t, "4 h", FormatHours(4))
	assert.Equal(t, "3 d", FormatHours(72))
	assert.Equal(t, "1.5 d", FormatHours(36))
}

// A pointer over an estimate comes back as its hit region's hover, a click
// on it as the region's click.
func TestHoverAndClickOnAPoint(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	in := Input{Ids: ids, ScopeKey: "t", Model: services(), State: &st}
	var pt widgethandle.WidgetHandle
	for range c.IdScope(ids.PrepareStr("t")) {
		for range c.IdScope(ids.PrepareStr("estimates")) {
			for range c.IdScope(ids.PrepareSeq(1)) {
				pt = widgethandle.Make(ids.PrepareSeq(2).Derive())
			}
		}
	}
	sm := c.CurrentApplicationState.StateManager
	sm.ScriptResponse(pt, c.HoveredResponseFlags|c.PrimaryClickedResponseFlags)
	res := Render(in)
	require.NoError(t, res.Err)
	assert.Equal(t, Point{Service: 1, Scenario: 2}, res.Hovered)
	assert.Equal(t, Point{Service: 1, Scenario: 2}, res.Clicked)

	sm.ScriptReset()
	res = Render(in)
	assert.Equal(t, NoPoint, res.Hovered)
	assert.Equal(t, NoPoint, res.Clicked)

	st.SetSelected(Point{Service: 1, Scenario: 2})
	assert.Equal(t, Point{Service: 1, Scenario: 2}, st.Selected())
	st.SetSelected(NoPoint)
	assert.Equal(t, NoPoint, st.Selected())
}

// Every estimate and tolerance line carries the name a reader and a scene
// find it by; the missing estimate declares nothing.
func TestRegionsAreNamed(t *testing.T) {
	f := newFrame(Input{Model: services(), State: &State{}})
	var labels []string
	for _, mk := range f.marks {
		labels = append(labels, mk.label)
	}
	assert.Len(t, labels, 3+4+4+11, "the scenarios, the service names, the tolerance lines and the estimates")
	assert.Contains(t, labels, "Scenario: Ransomware")
	assert.Contains(t, labels, "Payroll")
	assert.Contains(t, labels, "Warehouse dispatch · Key supplier failure")
	assert.Contains(t, labels, "Payroll · tolerance")
	assert.NotContains(t, labels, "Payroll · Key supplier failure")
}

// A service's line answers how much slack it has, and a service with no
// estimate is not said to be within its tolerance.
func TestSummarySaysTheSlack(t *testing.T) {
	m := services()
	assert.Equal(t, "1 of 3 breach, 2 d over", m.summary(0, false))
	assert.Equal(t, "all within, 12 h to spare", m.summary(2, false), "against the worst scenario, not the best")
	assert.Equal(t, "all within", m.summary(2, true))
	assert.Equal(t, "Impact tolerance 3 d\nWithin it under every estimate\nWorst: Ransomware, 2.5 d, 12 h to spare\nNo estimate for 1 of 3 scenarios", m.serviceTip(2))
	assert.Equal(t, "Impact tolerance 1 d\nBreached in 1 of 3\nWorst: Ransomware, 3 d, 2 d over", m.serviceTip(0))
	for k := range m.Scenarios {
		m.RecoveryHours[2*len(m.Scenarios)+k] = math.NaN()
	}
	assert.Equal(t, "no estimate", m.summary(2, false))
	assert.Contains(t, m.serviceTip(2), "No recovery estimate yet")
	assert.Equal(t, "none to spare", spareText(0))
}

// The estimate's tooltip states its distance from the tolerance.
func TestEstimateTip(t *testing.T) {
	f := newFrame(Input{Model: services(), State: &State{}})
	tips := map[string]string{}
	for _, mk := range f.marks {
		tips[mk.label] = mk.tip
	}
	assert.Equal(t, "Recovery about 1.3 d\nTolerance 12 h · breached by 18 h", tips["Warehouse dispatch · Key supplier failure"])
	assert.Equal(t, "Recovery about 10 h\nTolerance 1 d · 14 h to spare", tips["Order intake · Cloud region outage"])
	assert.Equal(t, "Breaches 2 of 4 services", tips["Scenario: Ransomware"])
}

// A name with no room is cut, and its region still carries all of it; a tall
// chart keeps room for tick labels above its rows.
func TestLongNamesAndManyRows(t *testing.T) {
	long := "Order intake and confirmation for wholesale customers in the northern region"
	m := &Model{Scenarios: []string{"Fire"}}
	for range manyRows {
		m.Services = append(m.Services, long)
		m.ToleranceHours, m.RecoveryHours = append(m.ToleranceHours, 24), append(m.RecoveryHours, 12)
	}
	f := newFrame(Input{Model: m, State: &State{}, Width: 500, HideLegend: true})
	assert.LessOrEqual(t, f.ml, float32(500*0.4))
	assert.NotEqual(t, long, nameElide(long, f.ml-14))
	found := false
	for _, mk := range f.marks {
		found = found || mk.kind == markKindService && mk.label == long
	}
	assert.True(t, found)
	short := newFrame(Input{Model: services(), State: &State{}, Width: 500, HideLegend: true})
	assert.True(t, f.tall)
	assert.False(t, short.tall)
	assert.Equal(t, tickLabelH, f.mt-short.mt)
}

// Pointing at a legend entry brings its scenario forward; the frame renders
// with more scenarios than the cycle has colours.
func TestLegendHoverAndMarkerShapes(t *testing.T) {
	t.Cleanup(egui2test.Install())
	assert.Equal(t, styletokens.QualitativeCycle(0), styletokens.QualitativeCycle(scenarioHues), "the cycle repeats where the shape changes")
	ids := c.NewWidgetIdStack()
	m := &Model{Services: []string{"Payroll"}, ToleranceHours: []float64{24}}
	for k := range 3*scenarioHues + 1 {
		m.Scenarios = append(m.Scenarios, "Scenario "+strconv.Itoa(k))
		m.RecoveryHours = append(m.RecoveryHours, float64(k+1))
	}
	var entry widgethandle.WidgetHandle
	for range c.IdScope(ids.PrepareStr("l")) {
		for range c.IdScope(ids.PrepareStr("legend")) {
			entry = widgethandle.Make(ids.PrepareSeq(8).Derive())
		}
	}
	c.CurrentApplicationState.StateManager.ScriptResponse(entry, c.HoveredResponseFlags)
	res := Render(Input{Ids: ids, ScopeKey: "l", Model: m, State: &State{}})
	require.NoError(t, res.Err)
	assert.Equal(t, NoPoint, res.Hovered, "a legend entry is no estimate")
}
