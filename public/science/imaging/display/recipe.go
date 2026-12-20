package display

import (
	"math"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/imaging"
	"github.com/stergiotis/boxer/public/science/imaging/stats"
)

// TransferE is the transfer function of a recipe. The zero value is linear.
type TransferE uint8

const (
	TransferLinear TransferE = iota
	TransferLog
	TransferSqrt
	TransferAsinh
	TransferGamma
)

// AllTransfers lists the transfer functions.
var AllTransfers = []TransferE{TransferLinear, TransferLog, TransferSqrt, TransferAsinh, TransferGamma}

var transferNames = [...]string{"linear", "log", "sqrt", "asinh", "gamma"}

func (inst TransferE) String() string {
	if int(inst) < len(transferNames) {
		return transferNames[inst]
	}
	return "unknown"
}

// MarshalText writes the function's name, so a stored recipe reads as text.
func (inst TransferE) MarshalText() ([]byte, error) {
	if int(inst) >= len(transferNames) {
		return nil, eb.Build().Uint8("transfer", uint8(inst)).Errorf("transfer function has no name")
	}
	return []byte(transferNames[inst]), nil
}

// UnmarshalText reads a function's name.
func (inst *TransferE) UnmarshalText(text []byte) error {
	for i, name := range transferNames {
		if string(text) == name {
			*inst = TransferE(i)
			return nil
		}
	}
	return eb.Build().Str("name", string(text)).Errorf("no transfer function of that name")
}

// DefaultParam is the parameter a transfer function uses when a recipe gives
// none; 0 for a function that takes none.
func (inst TransferE) DefaultParam() float64 {
	switch inst {
	case TransferLog:
		return 1000
	case TransferAsinh:
		return 0.1
	case TransferGamma:
		return 1
	}
	return 0
}

// Apply evaluates the function at x in [0, 1] with parameter param, or the
// function's default when param is not positive. The formulas are in the
// package documentation.
func (inst TransferE) Apply(x, param float64) float64 {
	if !(param > 0) {
		param = inst.DefaultParam()
	}
	switch inst {
	case TransferLog:
		return math.Log1p(param*x) / math.Log1p(param)
	case TransferSqrt:
		return math.Sqrt(x)
	case TransferAsinh:
		inv := 1 / param
		if math.IsInf(inv, 0) {
			if !(x > 0) {
				return 0
			}
			// Asymptotic limit of asinh(x/p)/asinh(1/p) as 1/p overflows float64.
			denom := math.Ln2 - math.Log(param)
			return max(0, (math.Ln2+math.Log(x)-math.Log(param))/denom)
		}
		return math.Asinh(x*inv) / math.Asinh(inv)
	case TransferGamma:
		return math.Pow(x, param)
	}
	return x
}

// LimitsSourceE says how a recipe's limits were obtained. The zero value is
// typed in by a person.
type LimitsSourceE uint8

const (
	LimitsSourceManual LimitsSourceE = iota
	// LimitsSourceNominal: the whole range the sample kind can hold.
	LimitsSourceNominal
	// LimitsSourceData: the smallest and largest valid value of the data.
	LimitsSourceData
	// LimitsSourcePercentile: the values at two percentiles of the data,
	// recorded in [Limits.PercentLo] and [Limits.PercentHi].
	LimitsSourcePercentile
	// LimitsSourceZScale: the range zscale finds around the bulk of the
	// values from a sample of them ([ZScaleLimits]), its contrast and sample
	// count recorded in [Limits.ZScaleContrast] and [Limits.ZScaleSamples].
	LimitsSourceZScale
)

// AllLimitsSources lists the ways limits are obtained.
var AllLimitsSources = []LimitsSourceE{LimitsSourceManual, LimitsSourceNominal, LimitsSourceData, LimitsSourcePercentile, LimitsSourceZScale}

var limitsSourceNames = [...]string{"manual", "nominal", "data", "percentile", "zscale"}

func (inst LimitsSourceE) String() string {
	if int(inst) < len(limitsSourceNames) {
		return limitsSourceNames[inst]
	}
	return "unknown"
}

// MarshalText writes the source's name.
func (inst LimitsSourceE) MarshalText() ([]byte, error) {
	if int(inst) >= len(limitsSourceNames) {
		return nil, eb.Build().Uint8("source", uint8(inst)).Errorf("limits source has no name")
	}
	return []byte(limitsSourceNames[inst]), nil
}

// UnmarshalText reads a source's name.
func (inst *LimitsSourceE) UnmarshalText(text []byte) error {
	for i, name := range limitsSourceNames {
		if string(text) == name {
			*inst = LimitsSourceE(i)
			return nil
		}
	}
	return eb.Build().Str("name", string(text)).Errorf("no limits source of that name")
}

// Limits is the range of values a recipe shows, in the image's values — the
// stored samples through their value transform — with a record of where the
// two numbers came from.
//
// Lo and Hi are what a mapper compiles with, whatever the source. For
// [LimitsSourcePercentile] they are the two percentiles' values, found from a
// histogram by [PercentileLimits]; this package does not count one, so a
// recipe that names percentiles without their values cannot be compiled
// until something resolves it — the image viewer widget does, in its
// SetRecipe. [LimitsSourceZScale] is the same: [ZScaleLimits] finds Lo and
// Hi from the samples, and a recipe naming zscale without them is refused
// like any other empty range.
type Limits struct {
	Lo, Hi float64
	Source LimitsSourceE
	// PercentLo and PercentHi are the percentiles, 0 to 100, for
	// [LimitsSourcePercentile]; zero otherwise.
	PercentLo float64
	PercentHi float64
	// ZScaleContrast and ZScaleSamples are the contrast and the number of
	// grid points zscale was asked for, for [LimitsSourceZScale]; zero
	// otherwise. Zero asked of [ZScaleLimits] takes [ZScaleContrast] and
	// [ZScaleSamples], and what is recorded is the number used.
	ZScaleContrast float64
	ZScaleSamples  int32
}

// Recipe is how an image is shown. It is a plain value: it can be compared,
// stored and sent, and no operation on an image reads one. The zero value is
// not usable, because its limits are empty; start from [DefaultRecipe].
type Recipe struct {
	Limits   Limits
	Transfer TransferE
	// Param is the transfer function's parameter; 0 takes its default.
	Param float64
	// Invert shows the highest value in the lowest colour.
	Invert bool
	// FlagClipped draws values outside the limits in the palette's colours
	// for them instead of the ends of the ramp. It applies to a single
	// plane; a colour image has no colour to spare for a flag.
	FlagClipped bool
	// Palette names the colour map of a single plane; empty is the grey
	// ramp. The name is resolved to a [Palette] by whoever compiles the
	// recipe: this package holds the grey ramp only.
	Palette string
}

// Validate reports why a recipe cannot be compiled, in terms a person can
// act on.
func (inst Recipe) Validate() error {
	l := inst.Limits
	if math.IsNaN(l.Lo) || math.IsNaN(l.Hi) || math.IsInf(l.Lo, 0) || math.IsInf(l.Hi, 0) {
		return eb.Build().Float64("lo", l.Lo).Float64("hi", l.Hi).Errorf("display limits must be finite numbers")
	}
	if !(l.Hi > l.Lo) {
		return eb.Build().Float64("lo", l.Lo).Float64("hi", l.Hi).Errorf("upper display limit must be above the lower one")
	}
	if int(inst.Transfer) >= len(transferNames) {
		return eb.Build().Uint8("transfer", uint8(inst.Transfer)).Errorf("recipe names no known transfer function")
	}
	if math.IsNaN(inst.Param) || math.IsInf(inst.Param, 0) || inst.Param < 0 {
		return eb.Build().Float64("param", inst.Param).Errorf("transfer parameter must be a positive number, or 0 for the default")
	}
	if int(l.Source) >= len(limitsSourceNames) {
		return eb.Build().Uint8("source", uint8(l.Source)).Errorf("recipe names no known limits source")
	}
	if l.Source == LimitsSourcePercentile {
		if !(l.PercentLo >= 0 && l.PercentLo < l.PercentHi && l.PercentHi <= 100) {
			return eb.Build().Float64("percentLo", l.PercentLo).Float64("percentHi", l.PercentHi).
				Errorf("percentile limits need an ascending pair in [0, 100]")
		}
	}
	if l.Source == LimitsSourceZScale && (!(l.ZScaleContrast >= 0) || math.IsInf(l.ZScaleContrast, 0) || l.ZScaleSamples < 0) {
		return eb.Build().Float64("contrast", l.ZScaleContrast).Int32("samples", l.ZScaleSamples).
			Errorf("zscale needs a positive contrast and sample count, or 0 for the defaults")
	}
	return nil
}

// position returns where value sits between the limits, clamped to [0, 1],
// and whether it lay below or above them.
func (inst Recipe) position(value float64) (x float64, under, over bool) {
	if value < inst.Limits.Lo {
		return 0, true, false
	}
	if value > inst.Limits.Hi {
		return 1, false, true
	}
	span := inst.Limits.Hi - inst.Limits.Lo
	if math.IsInf(span, 0) {
		x = (value*0.5 - inst.Limits.Lo*0.5) / (inst.Limits.Hi*0.5 - inst.Limits.Lo*0.5)
	} else {
		x = (value - inst.Limits.Lo) / span
	}
	if x < 0 {
		return 0, true, false
	}
	if x > 1 {
		return 1, false, true
	}
	return x, false, false
}

// level returns the transfer function's output for a position, inverted when
// the recipe says so, in [0, 1].
func (inst Recipe) level(x float64) float64 {
	y := inst.Transfer.Apply(x, inst.Param)
	y = min(max(y, 0), 1)
	if inst.Invert {
		y = 1 - y
	}
	return y
}

// Level is the level a value is drawn at, in [0, 1]: its position between
// the limits, clamped, through the transfer function and the inversion. A
// single plane looks the level up in its palette; a colour bar draws it.
func (inst Recipe) Level(value float64) float64 {
	x, _, _ := inst.position(value)
	return inst.level(x)
}

// NominalLimits is the whole range an integer sample kind can hold, signed or
// unsigned, through the value transform. A float kind has none and reports
// ok false.
func NominalLimits(kind imaging.SampleKindE, transform imaging.ValueTransform) (limits Limits, ok bool) {
	lo, hi, ok := kind.NominalRange()
	if !ok {
		return limits, false
	}
	a, b := transform.Apply(lo), transform.Apply(hi)
	return Limits{Lo: min(a, b), Hi: max(a, b), Source: LimitsSourceNominal}, true
}

// DataLimits is the range of a plane's valid values, non-finite floats and a
// declared invalid value left out. A plane whose valid samples are all equal,
// or which has none, has no range to show and reports ok false.
func DataLimits(plane imaging.Plane) (limits Limits, ok bool) {
	lo, hi, ok := plane.StoredRange()
	if !ok || lo == hi {
		return limits, false
	}
	a, b := plane.Transform().Apply(lo), plane.Transform().Apply(hi)
	return Limits{Lo: min(a, b), Hi: max(a, b), Source: LimitsSourceData}, true
}

// PercentileLimits is the range between two percentiles of a plane's values,
// by its histogram: a stretch that a handful of extreme samples cannot pull
// wide. The percentiles are recorded in the limits. It reports ok false when
// the histogram counted nothing, the percentiles are not an ascending pair
// within 0 … 100, or both land on the same value.
func PercentileLimits(h stats.Histogram, percentLo, percentHi float64) (limits Limits, ok bool) {
	if !(percentLo < percentHi) {
		return limits, false
	}
	lo, okA := h.Percentile(percentLo)
	hi, okB := h.Percentile(percentHi)
	if !okA || !okB || !(hi > lo) {
		return limits, false
	}
	return Limits{Lo: lo, Hi: hi, Source: LimitsSourcePercentile, PercentLo: percentLo, PercentHi: percentHi}, true
}

// DefaultRecipe is the view an image opens in (ADR-0373 §SD4): a colour image
// over the nominal range of its sample kind, a single plane over the range of
// its data, both linear. Where that range does not exist — a constant plane,
// a colour image of a float kind — it falls back to the other (for a colour
// image, spanning all colour planes), and to [0, 1] when neither does;
// [Limits.Source] says which was used.
func DefaultRecipe(img imaging.Image) Recipe {
	first := img.Plane(0)
	nominal, hasNominal := NominalLimits(img.Kind(), first.Transform())
	data, hasData := colorDataLimits(img)
	var limits Limits
	switch {
	case img.Model().IsColor() && hasNominal:
		limits = nominal
	case !img.Model().IsColor() && hasData:
		limits = data
	case hasNominal:
		limits = nominal
	case hasData:
		limits = data
	default:
		limits = Limits{Lo: 0, Hi: 1, Source: LimitsSourceManual}
	}
	return Recipe{Limits: limits}
}

func colorDataLimits(img imaging.Image) (limits Limits, ok bool) {
	n := 1
	if img.Model().IsColor() {
		n = 3
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	found := false
	for i := range min(n, img.PlaneCount()) {
		p := img.Plane(i)
		slo, shi, pok := p.StoredRange()
		if !pok {
			continue
		}
		a, b := p.Transform().Apply(slo), p.Transform().Apply(shi)
		lo, hi = min(lo, min(a, b)), max(hi, max(a, b))
		found = true
	}
	if !found || !(hi > lo) {
		return limits, false
	}
	return Limits{Lo: lo, Hi: hi, Source: LimitsSourceData}, true
}

// DefaultPlaneRecipe is the view one plane opens in when it is shown by
// itself, whatever image it belongs to: the range of its data, linear, with
// the same fallbacks as [DefaultRecipe].
func DefaultPlaneRecipe(plane imaging.Plane) Recipe {
	if limits, ok := DataLimits(plane); ok {
		return Recipe{Limits: limits}
	}
	if limits, ok := NominalLimits(plane.Kind(), plane.Transform()); ok {
		return Recipe{Limits: limits}
	}
	return Recipe{Limits: Limits{Lo: 0, Hi: 1, Source: LimitsSourceManual}}
}
