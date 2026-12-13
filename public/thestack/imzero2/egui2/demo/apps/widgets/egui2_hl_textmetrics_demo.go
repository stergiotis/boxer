package widgets

import (
	"fmt"
	"math"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// =============================================================================
// text metrics demo — what Go says a text measures, beside what the host says
// (ADR-0419)
//
// Every sample is measured twice: by package textmetrics, in Go and within
// the frame, and by the host's MeasureTextSize, which answers a frame later.
// The status line states how far the two are apart over the samples Go
// called exact; the demo's scene fails when that is more than the host's
// rounding. The canvas draws each sample with Go's figures over it: the
// advance box, the baseline, the box of the ink and a tick at each cluster
// boundary, so a figure that is off shows as a box that misses its text.
// =============================================================================

func init() {
	registry.Register(registry.Demo{
		Name:     "textmetrics",
		Category: "Text & code",
		Title:    icons.IconBracketsCurly + " text metrics (Go and host)",
		Stage:    [2]float32{1100, 900},
		Kind:     registry.DemoKindUX,
		Flags:    registry.DemoFlagNeedsLargeArea,
		Description: "Text measured on the Go side, within the frame, by shaping with the font " +
			"files the host draws in (package textmetrics, ADR-0419), beside the host's own " +
			"MeasureTextSize of the same text. The status line states the widest difference " +
			"over the samples Go called exact, and how far the 0.62 em estimate is off for " +
			"the same samples. Each sample is drawn with Go's advance box, baseline, ink box " +
			"and cluster boundaries over it. A sample with a character the host's font files " +
			"lack is drawn by a face built into the client; Go says it estimates that one.",
		Render: demoTextMetrics,
	})
}

// textMetricsSamples exercise what makes a width more than a sum of
// characters: kerning pairs, ligatures, digits and signs, marks, the
// faces behind the main one, and the characters the host sizes itself.
var textMetricsSamples = [...]string{
	"AVATAR Wave To. Ty, LT P.",
	"office fjord affluent fi fl ffi",
	"−1,234,567.89 % ±0.5 µm",
	"Zürich — Genève · Ångström",
	"e\u0301le\u0300ve, n\u0303, a\u030a",
	"Ελληνικά Привет мир",
	"東京都 서울 中文",
	"a\tb\tc",
	"12\u2009kg 5\u202fm",
	icons.IconChartLine + " latency p99",
	"svc 114 → svc 242",
	"The quick brown fox jumps over the lazy dog",
	"مرحبا بالعالم",
	"smile 😀",
}

var textMetricsSizes = [...]float32{9, 11, 13, 18, 26}

const textMetricsN = len(textMetricsSamples) * len(textMetricsSizes) * 2

// textMetricsHost holds the host's answers; the databindings write here.
var textMetricsHost struct {
	w, h [textMetricsN]float64
}

var (
	textMetricsShowBoxes = true
	// textMetricsShown is the index of the size the canvas draws; every
	// size is measured.
	textMetricsShown = 3
)

func demoTextMetrics(ids *c.WidgetIdStack) {
	textCol := color.Hex(styletokens.NeutralTextPrimary.AsHex())
	boxCol := color.Hex(styletokens.AccentDefault.AsHex())
	inkCol := color.Hex(styletokens.ToneWarning.Fill().AsHex())
	weakCol := color.Hex(styletokens.NeutralBorderDefault.AsHex())

	var (
		measured, exact, estimated int
		worst, worstH              float64
		worstText                  string
		estErr, estErrMax          float64
		line                       textmetrics.Line
	)
	const (
		colW = 520
		padX = 12
	)
	ppp := c.CurrentApplicationState.StateManager.GetPixelsPerPoint()
	var y [2]float32
	i := 0
	estimatedTexts := map[string]bool{}
	for si, sz := range textMetricsSizes {
		for fi := range 2 {
			f := textmetrics.Font{Face: textmetrics.FaceE(fi), Size: sz}
			fm := textmetrics.FontOf(f)
			for ti, text := range textMetricsSamples {
				k := i
				i++
				c.MeasureTextSizeBind(
					ids.ProbeSeq(fmt.Sprintf("w%d-%d-%d", si, fi, ti)),
					ids.ProbeSeq(fmt.Sprintf("h%d-%d-%d", si, fi, ti)),
					text, sz, fi == 1, &textMetricsHost.w[k], &textMetricsHost.h[k])
				textmetrics.Shape(text, f, &line)
				host := textMetricsHost.w[k]
				if host > 0 {
					measured++
					if line.Exact {
						exact++
						if d := math.Abs(float64(line.Width) - host); d > worst {
							worst, worstText = d, fmt.Sprintf("%q at %g pt", text, sz)
						}
						if d := math.Abs(float64(fm.RowHeight(ppp)) - textMetricsHost.h[k]); d > worstH {
							worstH = d
						}
						e := math.Abs(float64(textmetrics.Estimate(text, sz))-host) / host
						estErr += e
						estErrMax = max(estErrMax, e)
					} else {
						estimated++
						estimatedTexts[text] = true
					}
				}
				if si != textMetricsShown {
					continue
				}

				x0, y0 := float32(padX+fi*colW), y[fi]+4
				draw := c.PaintText(x0, y0, 0, 0, text, sz, textCol)
				if fi == 1 {
					draw = draw.Monospace()
				}
				draw.Send()
				if textMetricsShowBoxes {
					col := boxCol
					if !line.Exact {
						col = weakCol
					}
					base := y0 + fm.Ascent
					c.PaintRectStroke(x0, y0, x0+line.Width, y0+fm.LineHeight, 0, col, styletokens.StrokeHair).Send()
					c.PaintLine(x0, base, x0+line.Width, base, col, styletokens.StrokeHair).Send()
					if line.Exact {
						c.PaintRectStroke(x0-line.Ink.Left, base-line.Ink.Ascent,
							x0+line.Ink.Right, base+line.Ink.Descent, 0, inkCol, styletokens.StrokeHair).Send()
						for _, cl := range line.Clusters {
							cx := x0 + cl.X
							c.PaintLine(cx, y0+fm.LineHeight, cx, y0+fm.LineHeight+3, col, styletokens.StrokeHair).Send()
						}
					}
				}
				y[fi] += fm.LineHeight + 10
			}
			y[fi] += 6
		}
	}

	status := fmt.Sprintf("Text metrics: %d of %d measured by the host", measured, textMetricsN)
	if measured > 0 {
		status = fmt.Sprintf("Text metrics: %d samples · %d exact · %d estimated · widest gap %.4f pt · row height gap %.4f pt",
			measured, exact, estimated, worst, worstH)
	}
	c.Label(status).Send()
	if exact > 0 {
		c.Label(fmt.Sprintf("The estimate on the exact samples: off by %.1f %% on average, %.1f %% at most · the gap is largest at %s",
			100*estErr/float64(exact), 100*estErrMax, worstText)).Send()
	}
	if !textmetrics.HasMeasurer() {
		c.Label("No measurer is installed on this host: every figure is the estimate").Send()
	}
	if len(estimatedTexts) > 0 {
		names := make([]string, 0, len(estimatedTexts))
		for _, t := range textMetricsSamples {
			if estimatedTexts[t] {
				names = append(names, fmt.Sprintf("%q", t))
			}
		}
		c.Label("Estimated: " + strings.Join(names, ", ")).Send()
	}
	for range c.Horizontal().KeepIter() {
		c.Label("Size").Send()
		for si, sz := range textMetricsSizes {
			if c.SelectableLabel(ids.PrepareSeq(uint64(si)), si == textMetricsShown, fmt.Sprintf("%g pt", sz)).
				SendResp().HasPrimaryClicked() {
				textMetricsShown = si
			}
		}
	}
	c.Checkbox(ids.PrepareStr("boxes"), textMetricsShowBoxes, "Go's boxes").SendRespVal(&textMetricsShowBoxes)
	c.PaintCanvas(ids.PrepareStr("canvas"), 2*colW+padX, max(y[0], y[1])+8).Send()
}
