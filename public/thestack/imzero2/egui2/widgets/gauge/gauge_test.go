package gauge

import (
	"math"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

func approx(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }

func TestInputDefaults(t *testing.T) {
	d := (Input{}).resolve()
	if d.min != 0 || d.max != 100 {
		t.Errorf("range = [%v,%v], want [0,100]", d.min, d.max)
	}
	if !approx(d.startDeg, 225) || !approx(d.endDeg, -45) {
		t.Errorf("sweep = [%v,%v], want [225,-45]", d.startDeg, d.endDeg)
	}
	if d.size != SizeMd {
		t.Errorf("size = %v, want SizeMd", d.size)
	}
	if !d.showTicks || !d.showValue {
		t.Errorf("showTicks=%v showValue=%v, want both true", d.showTicks, d.showValue)
	}
	if d.formatFunc == nil {
		t.Fatal("formatFunc is nil; must be usable by default")
	}
	if got := d.formatFunc(0); got != "0" {
		t.Errorf("default formatFunc(0) = %q, want 0", got)
	}
	// An explicit range that happens to start at zero is not the default.
	if d := (Input{Min: 0, Max: 5}).resolve(); d.max != 5 {
		t.Errorf("explicit max lost: %v", d.max)
	}
	if (Input{}).scopeKey() != "gauge" || (Input{ScopeKey: "cpu"}).scopeKey() != "cpu" {
		t.Error("scope key default")
	}
}

func TestInputFlagsInvertToDefaults(t *testing.T) {
	d := (Input{HideTicks: true, HideValue: true, Size: SizeLg, Suffix: "%"}).resolve()
	if d.showTicks || d.showValue || d.size != SizeLg || d.suffix != "%" {
		t.Errorf("resolve lost fields: %+v", d)
	}
}

func TestValueToAngle(t *testing.T) {
	const start, end float32 = 225, -45
	cases := []struct {
		name string
		v    float64
		want float32
	}{
		{"min", 0, 225},
		{"max", 100, -45},
		{"mid", 50, 90},
		{"below clamps to start", -25, 225},
		{"above clamps to end", 250, -45},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := valueToAngle(c.v, 0, 100, start, end); !approx(got, c.want) {
				t.Errorf("valueToAngle(%v) = %v, want %v", c.v, got, c.want)
			}
		})
	}
	if got := valueToAngle(5, 10, 10, start, end); !approx(got, start) {
		t.Errorf("degenerate range = %v, want start %v", got, start)
	}
	if got := valueToAngle(math.NaN(), 0, 100, start, end); !approx(got, start) {
		t.Errorf("NaN reading = %v, want start %v", got, start)
	}
	if got := valueToAngle(5, math.NaN(), 100, start, end); !approx(got, start) {
		t.Errorf("NaN range = %v, want start %v", got, start)
	}
}

func TestResolveZones(t *testing.T) {
	if resolveZones(nil, ZoneAbsolute, 0, 100) != nil {
		t.Error("empty zones should resolve to nil")
	}
	abs := resolveZones([]Zone{{From: 60, To: 85}}, ZoneAbsolute, 0, 100)
	if len(abs) != 1 || abs[0].From != 60 || abs[0].To != 85 {
		t.Errorf("absolute passthrough wrong: %+v", abs)
	}
	pct := resolveZones([]Zone{{From: 0.6, To: 0.85}}, ZonePercentage, 0, 200)
	if len(pct) != 1 || !approx(float32(pct[0].From), 120) || !approx(float32(pct[0].To), 170) {
		t.Errorf("percentage expansion wrong: %+v", pct)
	}
}

func TestZoneAt(t *testing.T) {
	zones := []Zone{
		{From: 0, To: 60, Tone: styletokens.ToneSuccess},
		{From: 85, To: 100, Tone: styletokens.ToneError},  // gap 60..85
		{From: 84, To: 70, Tone: styletokens.ToneWarning}, // reversed bounds
	}
	if z, ok := zoneAt(30, zones); !ok || z.Tone != styletokens.ToneSuccess {
		t.Errorf("zoneAt(30) = %v,%v want Success", z.Tone, ok)
	}
	if z, ok := zoneAt(75, zones); !ok || z.Tone != styletokens.ToneWarning {
		t.Errorf("zoneAt(75) = %v,%v want Warning (reversed bounds)", z.Tone, ok)
	}
	if _, ok := zoneAt(62, zones); ok {
		t.Error("zoneAt(62) should miss (in the 60..70 gap)")
	}
}

func TestTickValues(t *testing.T) {
	majors, minors := tickValues(0, 100, 5, 0)
	want := []float64{0, 25, 50, 75, 100}
	if len(majors) != len(want) {
		t.Fatalf("majors len = %d, want %d", len(majors), len(want))
	}
	for i, w := range want {
		if !approx(float32(majors[i]), float32(w)) {
			t.Errorf("major[%d] = %v, want %v", i, majors[i], w)
		}
	}
	if len(minors) != 0 {
		t.Errorf("minors = %v, want none", minors)
	}
	// major < 2 falls back to the default; minor subdivides each gap.
	majors2, minors2 := tickValues(0, 100, 0, 1)
	if len(majors2) != defaultMajorTicks {
		t.Errorf("default majors = %d, want %d", len(majors2), defaultMajorTicks)
	}
	if len(minors2) != (defaultMajorTicks-1)*1 {
		t.Errorf("minors = %d, want %d", len(minors2), defaultMajorTicks-1)
	}
}

func TestDiameterFor(t *testing.T) {
	cases := []struct {
		size SizeE
		d    styletokens.DensityE
		want float32
	}{
		{SizeSm, styletokens.DensityTight, 88},
		{SizeMd, styletokens.DensityStandard, 144},
		{SizeLg, styletokens.DensityRoomy, 240},
		{SizeE(99), styletokens.DensityStandard, 144}, // out-of-range size -> Md
	}
	for _, c := range cases {
		if got := diameterFor(c.size, c.d); !approx(got, c.want) {
			t.Errorf("diameterFor(%v,%v) = %v, want %v", c.size, c.d, got, c.want)
		}
	}
}

func TestDefaultFormat(t *testing.T) {
	cases := map[float64]string{
		72:   "72",
		0:    "0",
		100:  "100",
		72.5: "72.5",
		-3:   "-3",
	}
	for v, want := range cases {
		if got := defaultFormat(v); got != want {
			t.Errorf("defaultFormat(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestResolveDiameterOverride(t *testing.T) {
	if got := (Input{Diameter: 200}).resolve().resolveDiameter(); !approx(got, 200) {
		t.Errorf("explicit diameter = %v, want 200", got)
	}
	// Diameter 0 is no override -> the Size preset.
	got := (Input{Size: SizeLg}).resolve().resolveDiameter()
	if !approx(got, diameterFor(SizeLg, styletokens.ActiveDensity())) {
		t.Errorf("no override = %v, want Size preset", got)
	}
	if diameterFor(SizeSm, styletokens.DensityStandard) >= diameterFor(SizeMd, styletokens.DensityStandard) ||
		diameterFor(SizeMd, styletokens.DensityStandard) >= diameterFor(SizeLg, styletokens.DensityStandard) {
		t.Error("presets are not ordered Sm < Md < Lg")
	}
}

func TestPolarCardinals(t *testing.T) {
	// Convention: 0° = 3 o'clock, CCW positive, screen y down (sine negated).
	const cx, cy, r float32 = 100, 100, 50
	cases := []struct {
		name         string
		deg          float32
		wantX, wantY float32
	}{
		{"east (3 o'clock)", 0, 150, 100},
		{"top (12 o'clock)", 90, 100, 50},
		{"west (9 o'clock)", 180, 50, 100},
		{"bottom (6 o'clock)", 270, 100, 150},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x, y := polar(cx, cy, r, c.deg)
			if !approx(x, c.wantX) || !approx(y, c.wantY) {
				t.Errorf("polar(%v°) = (%v,%v), want (%v,%v)", c.deg, x, y, c.wantX, c.wantY)
			}
		})
	}
}

func TestArcPoints(t *testing.T) {
	const cx, cy, r float32 = 100, 100, 50
	// Default sweep 225 -> -45 at 2°/step: n = ceil(270/2) = 135 -> 136 points,
	// running from startDeg to endDeg inclusive.
	xs, ys := arcPoints(cx, cy, r, defaultStartDeg, defaultEndDeg, arcStepDeg)
	if len(xs) != len(ys) || len(xs) != 136 {
		t.Fatalf("len = %d/%d, want 136", len(xs), len(ys))
	}
	x0, y0 := polar(cx, cy, r, defaultStartDeg)
	if !approx(xs[0], x0) || !approx(ys[0], y0) {
		t.Errorf("first point = (%v,%v), want start (%v,%v)", xs[0], ys[0], x0, y0)
	}
	xn, yn := polar(cx, cy, r, defaultEndDeg)
	if !approx(xs[len(xs)-1], xn) || !approx(ys[len(ys)-1], yn) {
		t.Errorf("last point = (%v,%v), want end (%v,%v)", xs[len(xs)-1], ys[len(ys)-1], xn, yn)
	}
	// Zero-span arc still yields >= 2 points (the n = max(1, …) clamp).
	if xs2, _ := arcPoints(cx, cy, r, 90, 90, arcStepDeg); len(xs2) < 2 {
		t.Errorf("zero-span arc len = %d, want >= 2", len(xs2))
	}
}

func TestFitFontForWidth(t *testing.T) {
	const base float32 = 22
	// Fits already (measured <= avail): no shrink, and never upscale.
	if got := fitFontForWidth(60, base, 100); got != base {
		t.Errorf("fits: got %v, want base %v (no upscale)", got, base)
	}
	if got := fitFontForWidth(100, base, 100); got != base {
		t.Errorf("exact fit: got %v, want base %v", got, base)
	}
	// Overflows: shrink proportionally to avail/measured.
	if got := fitFontForWidth(120, base, 90); !approx(got, base*90.0/120.0) {
		t.Errorf("overflow: got %v, want %v", got, base*90.0/120.0)
	}
	// Extreme overflow clamps at the min-font floor, never below.
	if got := fitFontForWidth(1000, base, 50); !approx(got, base*readoutMinFontFrac) {
		t.Errorf("clamp: got %v, want floor %v", got, base*readoutMinFontFrac)
	}
	// Degenerate inputs leave the font untouched (width not yet measured, or a
	// dial with no inner room).
	if got := fitFontForWidth(0, base, 100); got != base {
		t.Errorf("unmeasured width: got %v, want base %v", got, base)
	}
	if got := fitFontForWidth(120, base, 0); got != base {
		t.Errorf("zero avail: got %v, want base %v", got, base)
	}
}

func TestReadoutAvailWidth(t *testing.T) {
	// The usable width is readoutFitSafety × the inner-edge chord at yOff.
	const innerR, yOff float32 = 54, 18
	wantChord := 2 * float32(math.Sqrt(float64(innerR*innerR-yOff*yOff)))
	if got := readoutAvailWidth(innerR, yOff); !approx(got, wantChord*readoutFitSafety) {
		t.Errorf("avail = %v, want %v", got, wantChord*readoutFitSafety)
	}
	// A readout offset at or beyond the inner radius has no room: returns 0.
	if got := readoutAvailWidth(20, 20); got != 0 {
		t.Errorf("degenerate avail = %v, want 0", got)
	}
	if got := readoutAvailWidth(20, 30); got != 0 {
		t.Errorf("offset past inner radius avail = %v, want 0", got)
	}
}

func TestReadoutMeasureIdIsPerDial(t *testing.T) {
	// The measure slot is derived under the dial's scope (ADR-0267 W7): stable
	// across frames for one dial, distinct for two dials under one host.
	seq := func(key string) (s uint64) {
		ids := c.NewWidgetIdStack()
		for range c.IdScope(ids.PrepareStr("host")) {
			for range c.IdScope(ids.PrepareStr(key)) {
				s = ids.ProbeSeq("readout")
			}
		}
		return
	}
	if a, b := seq("battery"), seq("battery"); a != b {
		t.Errorf("measure id not stable across frames: %#x vs %#x", a, b)
	}
	if seq("battery") == seq("cpu") {
		t.Error("two dials share a measure slot")
	}
}

func TestFitReadoutFontWithoutState(t *testing.T) {
	// No State: the approximation, and no panic.
	if got := fitReadoutFont(nil, 1, "8500 mAh", 20, 30); got >= 20 || got < 20*readoutMinFontFrac {
		t.Errorf("approximate fit = %v, want shrunk within bounds", got)
	}
}

func TestApproxReadoutWidthCountsRunes(t *testing.T) {
	// Rune-counted, not byte-counted: "88°C" is 4 runes though "°" is 2 bytes.
	if got, want := approxReadoutWidth("88°C", 10), float64(textmetrics.Width("88°C", textmetrics.Proportional(10))); !approx(float32(got), float32(want)) {
		t.Errorf("approx(\"88°C\") = %v, want %v (4 runes)", got, want)
	}
}

// TestRenderHeadless is the W19 smoke test: one frame under the discard
// channel, from a zero State, without a host.
func TestRenderHeadless(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	res := Render(Input{Ids: ids, ScopeKey: "t", Value: 42, Label: "cpu", Suffix: "%", Zones: TrafficLight(0, 100), State: &st})
	if res.Diameter <= 0 {
		t.Fatalf("nothing drawn: %+v", res)
	}
	if Render(Input{Value: 1}).Diameter != 0 {
		t.Error("a nil Ids must draw nothing")
	}
}

// The value's zone is said in words, and a value the needle cannot point at is
// said to be off the scale.
func TestStatusText(t *testing.T) {
	d := (Input{Min: 0, Max: 100, Zones: TrafficLight(0, 100), Suffix: "%"}).resolve()
	for v, want := range map[float64]string{10: "ok", 50: "warn", 78: "critical", -1: "below scale", 140: "above scale"} {
		if got := d.statusText(v, d.zones); got != want {
			t.Errorf("statusText(%v) = %q, want %q", v, got, want)
		}
	}
	if got := d.statusText(math.NaN(), d.zones); got != "no reading" {
		t.Errorf("statusText(NaN) = %q", got)
	}
	if got := d.statusText(50, nil); got != "" {
		t.Errorf("a plain dial has no status on the scale, got %q", got)
	}
	if got := (Input{Min: 5, Max: 5}).resolve().statusText(7, nil); got != "" {
		t.Errorf("a degenerate range has no outside, got %q", got)
	}
}

func TestTip(t *testing.T) {
	d := (Input{Min: 0, Max: 90, Zones: TrafficLight(0, 90), Suffix: "%"}).resolve()
	if got, want := d.tip(78, "critical", d.zones), "78% · critical\nScale 0–90%\nok: 0–30%\nwarn: 30–60%\ncritical: 60–90%"; got != want {
		t.Errorf("tip = %q, want %q", got, want)
	}
	if got, want := d.tip(math.NaN(), "no reading", nil), "– · no reading\nScale 0–90%"; got != want {
		t.Errorf("tip = %q, want %q", got, want)
	}
}

func TestDefaultFormatSeparatesThousands(t *testing.T) {
	for v, want := range map[float64]string{8500: "8,500", 1250.55: "1,250.5", 999.5: "999.5", -12000: "-12,000"} {
		if got := defaultFormat(v); got != want {
			t.Errorf("defaultFormat(%v) = %q, want %q", v, got, want)
		}
	}
}

// A tick label's box clears the tick whichever way the tick points.
func TestTickLabelClearsItsTick(t *testing.T) {
	const clearR, font float32 = 50, 11
	const text = "10,000"
	w := textmetrics.Width(text, textmetrics.Proportional(font))
	for _, a := range []float32{225, 180, 157.5, 90, 45, 0, -45} {
		r := tickLabelR(clearR, a, text, font)
		x, y := polar(0, 0, r, a)
		// The tick's inner end lies at clearR; the box must not reach it.
		tx, ty := polar(0, 0, clearR+0.5, a)
		if math.Abs(float64(tx-x)) < float64(w/2) && math.Abs(float64(ty-y)) < float64(font/2) {
			t.Errorf("angle %v: the label at (%v,%v) covers the tick's end (%v,%v)", a, x, y, tx, ty)
		}
	}
}

// The needle gives way to the digits only where it runs through them.
func TestNeedleCrossesReadout(t *testing.T) {
	const r, tip, font float32 = 64, 46, 22
	for _, tc := range []struct {
		angle float32
		text  string
		want  bool
	}{
		{90, "12,500", false}, // straight up
		{0, "12,500", false},  // level, above the digits
		{-45, "12,500", true}, // the scale's end, down and right
		{225, "12,500", true}, // its start
		{-45, "8", false},     // past a short readout
	} {
		if got := needleCrossesReadout(tc.angle, r, tip, tc.text, font); got != tc.want {
			t.Errorf("angle %v, %q: got %v", tc.angle, tc.text, got)
		}
	}
}
