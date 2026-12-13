package widgets

import (
	"fmt"
	"math"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// =============================================================================
// turned text demo — PaintText(...).Angle(radians)
//
// A text is turned clockwise about its anchor: the anchor point of the
// text's box stays on the position given. Every sample is drawn with a
// cross at its position and with the box Go computes for it — the text's
// measured width and line height, placed by the anchor and turned by the
// angle — so a text that is turned about another point shows as a text
// outside its box.
// =============================================================================

func init() {
	registry.Register(registry.Demo{
		Name:     "painter_text_angle",
		Category: "Graphics & canvas",
		Title:    icons.IconPaintBucket + " turned text",
		Stage:    [2]float32{980, 640},
		Kind:     registry.DemoKindUX,
		Flags:    registry.DemoFlagNeedsLargeArea,
		Description: "PaintText(...).Angle(radians) turns a text clockwise about its anchor: " +
			"the anchor point of the text's box stays on the position given, which the cross " +
			"marks. The box around each text is computed on the Go side from the text's " +
			"measured width and line height (package textmetrics), placed by the anchor and " +
			"turned by the angle. The first row turns one text through a set of angles about " +
			"its centre; the second gives a quarter turn about each of the nine anchors; the " +
			"third is the monospace face.",
		Render: demoTextAngle,
	})
}

var textAngleShowBoxes = true

// textAngleDegrees is the first row: negative angles turn counter-clockwise,
// so -90 reads bottom to top, as the label of a vertical axis does.
var textAngleDegrees = [...]float32{-90, -60, -30, 0, 30, 60, 90, 180}

func demoTextAngle(ids *c.WidgetIdStack) {
	const (
		size  = float32(14)
		cellW = float32(118)
		padX  = float32(16)
	)
	textCol := color.Hex(styletokens.NeutralTextPrimary.AsHex())
	boxCol := color.Hex(styletokens.AccentDefault.AsHex())
	markCol := color.Hex(styletokens.ToneWarning.Fill().AsHex())
	weakCol := color.Hex(styletokens.NeutralTextSecondary.AsHex())

	n := 0
	draw := func(x float32, y float32, ah uint8, av uint8, text string, mono bool, deg float32) {
		n++
		rad := deg * math.Pi / 180
		f := textmetrics.Proportional(size)
		if mono {
			f = textmetrics.Monospace(size)
		}
		if textAngleShowBoxes {
			w, h := textmetrics.Width(text, f), textmetrics.FontOf(f).LineHeight
			// The box as upright text has it, relative to the anchor point.
			x0, y0 := -w*float32(ah)/2, -h*float32(av)/2
			sin, cos := math.Sincos(float64(rad))
			var xs, ys [4]float32
			for i, p := range [4][2]float32{{x0, y0}, {x0 + w, y0}, {x0 + w, y0 + h}, {x0, y0 + h}} {
				xs[i] = x + p[0]*float32(cos) - p[1]*float32(sin)
				ys[i] = y + p[0]*float32(sin) + p[1]*float32(cos)
			}
			for i := range 4 {
				j := (i + 1) % 4
				c.PaintLine(xs[i], ys[i], xs[j], ys[j], boxCol, styletokens.StrokeHair).Send()
			}
		}
		t := c.PaintText(x, y, ah, av, text, size, textCol)
		if mono {
			t = t.Monospace()
		}
		t.Angle(rad).Send()
		c.PaintLine(x-4, y, x+4, y, markCol, styletokens.StrokeHair).Send()
		c.PaintLine(x, y-4, x, y+4, markCol, styletokens.StrokeHair).Send()
	}
	caption := func(x float32, y float32, text string) {
		c.PaintText(x, y, 1, 0, text, 11, weakCol).Send()
	}

	// Row 1: one text through the angles, about its centre.
	y := float32(70)
	for i, deg := range textAngleDegrees {
		x := padX + cellW/2 + float32(i)*cellW
		draw(x, y, 1, 1, "Revenue (kEUR)", false, deg)
		caption(x, y+64, fmt.Sprintf("%g°", deg))
	}

	// Row 2: a quarter turn about each anchor.
	y = 250
	names := [3]string{"left", "centre", "right"}
	vnames := [3]string{"top", "centre", "bottom"}
	k := 0
	for av := range uint8(3) {
		for ah := range uint8(3) {
			x := padX + cellW/2 + float32(k)*(cellW-14)
			draw(x, y, ah, av, "Latency p99", false, -90)
			caption(x, y+90, names[ah]+" "+vnames[av])
			k++
		}
	}

	// Row 3: the monospace face.
	y = 470
	for i, deg := range [...]float32{-90, -45, 0, 45} {
		x := padX + cellW + float32(i)*cellW*2
		draw(x, y, 1, 1, "−1,234.5 ms", true, deg)
		caption(x, y+64, fmt.Sprintf("mono %g°", deg))
	}

	c.Label(fmt.Sprintf("Turned text: %d samples", n)).Send()
	c.Checkbox(ids.PrepareStr("boxes"), textAngleShowBoxes, "Go's boxes").SendRespVal(&textAngleShowBoxes)
	c.PaintCanvas(ids.PrepareStr("canvas"), 2*padX+8*cellW, 560).Send()
}
