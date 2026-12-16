package spectrumdisplay

import (
	"github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// AxisUnitE selects the family of units an axis is labelled in.
type AxisUnitE uint8

const (
	AxisUnitHertz   AxisUnitE = iota // Hz -> Hz/kHz/MHz/GHz/THz
	AxisUnitDecibel                  // bare dB numbers (the unit goes in the axis caption)
	AxisUnitSeconds                  // s -> s/ms/µs/ns
	AxisUnitGeneric                  // bare numbers, no SI suffix
)

// units maps the enumeration onto the shared unit families (ADR-0423 SD5).
func (inst AxisUnitE) units() finddivisions.Units {
	switch inst {
	case AxisUnitHertz:
		return finddivisions.UnitsSI("Hz")
	case AxisUnitSeconds:
		return finddivisions.UnitsSeconds
	}
	return finddivisions.UnitsNone
}

// defaultDesiredTicks is the tick-count target when AxisSpec.DesiredTicks is unset.
const defaultDesiredTicks = 6

// tickLabelGapPx is the least distance between two labels of an axis.
const tickLabelGapPx = 8

// AxisTicks computes tick positions (in data space) and labels for the axis,
// as many as AxisSpec.DesiredTicks asks for and without regard to the room
// their labels have. The ticks lie inside the axis, and every label is in the
// same unit. A degenerate range (max <= min) yields the two endpoints.
func AxisTicks(a AxisSpec) (positions []float64, labels []string) {
	var ax axisTicks
	ax.locate(a, finddivisions.ViewportOptions{AxisLengthPx: 1})
	return ax.layout.TickValues, ax.layout.TickLabels
}

// axisTicks is what the display keeps of one axis between frames: the layout,
// what it was made for, and with it the step the next search holds on to.
type axisTicks struct {
	layout finddivisions.AxisLayout
	spec   AxisSpec
	length float64
	font   float64
	exact  bool
}

// along locates the ticks of an axis lengthPx long whose labels lie along it.
func (inst *axisTicks) along(a AxisSpec, lengthPx float32, fontSize float32) *finddivisions.AxisLayout {
	return inst.locate(a, finddivisions.ViewportOptions{
		AxisLengthPx: float64(lengthPx),
		Measurer:     tickMeasurer{},
		FontSizePt:   float64(fontSize),
		Dpi:          72, // the canvas's points
		LabelGapPx:   tickLabelGapPx,
	})
}

// across is along for an axis whose labels are lines lying across it.
func (inst *axisTicks) across(a AxisSpec, lengthPx float32, fontSize float32) *finddivisions.AxisLayout {
	return inst.locate(a, finddivisions.ViewportOptions{
		AxisLengthPx:  float64(lengthPx),
		FontSizePt:    float64(fontSize),
		Dpi:           72,
		LabelExtentPx: float64(textmetrics.FontOf(textmetrics.Proportional(fontSize)).RowHeight(1)),
		LabelGapPx:    2,
	})
}

func (inst *axisTicks) locate(a AxisSpec, opts finddivisions.ViewportOptions) *finddivisions.AxisLayout {
	exact := textmetrics.HasMeasurer()
	if len(inst.layout.TickValues) > 0 && inst.spec == a && inst.length == opts.AxisLengthPx &&
		inst.font == opts.FontSizePt && inst.exact == exact {
		return &inst.layout
	}
	if a.Max > a.Min {
		desired := a.DesiredTicks
		if desired < 2 {
			desired = defaultDesiredTicks
		}
		opts.SpacingPx = opts.AxisLengthPx / float64(desired-1)
		opts.Weights = finddivisions.ViewportDensityOnly
		opts.Notator = a.Unit.units()
		opts.PrevStep = inst.layout.Step
		inst.layout = finddivisions.Viewport(a.Min, a.Max, opts, inst.layout)
	} else {
		inst.layout = finddivisions.AxisLayout{TickValues: []float64{a.Min, a.Max}}
		inst.layout.Notation, inst.layout.TickLabels = finddivisions.NotateTicks(inst.layout.TickValues, a.Unit.units())
	}
	inst.spec, inst.length, inst.font, inst.exact = a, opts.AxisLengthPx, opts.FontSizePt, exact
	return &inst.layout
}

// tickMeasurer gives the tick search the widths axisruler draws labels with.
type tickMeasurer struct{}

// MeasureSingleLine implements finddivisions.TextMeasurerI.
func (tickMeasurer) MeasureSingleLine(s string, fontSizePt float64, _ float64) float64 {
	return float64(textmetrics.Width(s, textmetrics.Proportional(float32(fontSizePt))))
}
