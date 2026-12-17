package finddivisions

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"math/rand"
	"os"

	"github.com/go-text/typesetting/font"
	"github.com/stergiotis/boxer/public/containers/ragged"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/urfave/cli/v3"
	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

type TestCase struct {
	Name         string
	Min          float64
	Max          float64
	DesiredTicks int
}

// debugCanvas is a minimal pure-Go RGBA canvas replacing fogleman/gg +
// golang/freetype for the find-divisions visual diagnostic PNG output.
type debugCanvas struct {
	img  *image.RGBA
	face xfont.Face
}

func newDebugCanvas(w, h int, face xfont.Face) *debugCanvas {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	return &debugCanvas{img: img, face: face}
}

func (inst *debugCanvas) blendPixel(x, y int, c color.NRGBA) {
	if !image.Pt(x, y).In(inst.img.Bounds()) || c.A == 0 {
		return
	}
	if c.A == 255 {
		inst.img.SetRGBA(x, y, color.RGBA{R: c.R, G: c.G, B: c.B, A: 255})
		return
	}
	dst := inst.img.RGBAAt(x, y)
	sa := uint32(c.A)
	inv := 255 - sa
	r := (uint32(c.R)*sa + uint32(dst.R)*inv + 127) / 255
	g := (uint32(c.G)*sa + uint32(dst.G)*inv + 127) / 255
	b := (uint32(c.B)*sa + uint32(dst.B)*inv + 127) / 255
	inst.img.SetRGBA(x, y, color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255})
}

func (inst *debugCanvas) fillRect(x, y, w, h float64, c color.NRGBA) {
	x0 := int(math.Round(x))
	y0 := int(math.Round(y))
	x1 := int(math.Round(x + w))
	y1 := int(math.Round(y + h))
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			inst.blendPixel(px, py, c)
		}
	}
}

func (inst *debugCanvas) drawLine(x0f, y0f, x1f, y1f float64, c color.NRGBA) {
	x0 := int(math.Round(x0f))
	y0 := int(math.Round(y0f))
	x1 := int(math.Round(x1f))
	y1 := int(math.Round(y1f))
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		inst.blendPixel(x0, y0, c)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

func (inst *debugCanvas) fillCircle(cx, cy, r float64, c color.NRGBA) {
	minX := int(math.Floor(cx - r))
	maxX := int(math.Ceil(cx + r))
	minY := int(math.Floor(cy - r))
	maxY := int(math.Ceil(cy + r))
	r2 := r * r
	for py := minY; py <= maxY; py++ {
		dy := float64(py) - cy
		for px := minX; px <= maxX; px++ {
			dx := float64(px) - cx
			if dx*dx+dy*dy <= r2 {
				inst.blendPixel(px, py, c)
			}
		}
	}
}

func (inst *debugCanvas) measureString(s string) float64 {
	return float64(xfont.MeasureString(inst.face, s)) / 64.0
}

func (inst *debugCanvas) drawString(s string, x, y float64, c color.NRGBA) {
	d := xfont.Drawer{
		Dst:  inst.img,
		Src:  image.NewUniform(c),
		Face: inst.face,
		Dot:  fixed.P(int(math.Round(x)), int(math.Round(y))),
	}
	d.DrawString(s)
}

func (inst *debugCanvas) drawStringAnchored(s string, x, y, ax, ay float64, c color.NRGBA) {
	w := inst.measureString(s)
	m := inst.face.Metrics()
	ascent := float64(m.Ascent) / 64.0
	inst.drawString(s, x-ax*w, y+(1-ay)*ascent, c)
}

var (
	colBlack = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	colBlue  = color.NRGBA{R: 0, G: 0, B: 255, A: 51}
	colRed   = color.NRGBA{R: 255, G: 0, B: 0, A: 255}
	colGreen = color.NRGBA{R: 0, G: 128, B: 0, A: 128}
)

func NewCliCommand() *cli.Command {
	return &cli.Command{
		Name:  "numerical",
		Usage: "numerical tools",
		Commands: []*cli.Command{
			{
				Name:  "find-divisions",
				Usage: "axis tick placement",
				Commands: []*cli.Command{
					{
						Name:  "generate",
						Usage: "compute tick positions and labels for an axis range and write them to stdout as an Arrow IPC file",
						Flags: []cli.Flag{
							&cli.Float64Flag{
								Name:     "fontSize",
								Value:    12.0,
								Category: "drawing",
							},
							&cli.Float64Flag{
								Name:     "dpi",
								Value:    96.0,
								Category: "drawing",
							},
							&cli.BoolFlag{
								Name:     "onlyLoose",
								Category: "algorithm",
							},
							&cli.BoolFlag{
								Name:     "fastMode",
								Category: "algorithm",
							},
							&cli.BoolFlag{
								Name:     "nonuniformDecimals",
								Category: "scorer",
							},
							&cli.Float64Flag{
								Name:     "axisWidth",
								Value:    400.0,
								Category: "harness",
							},
							&cli.IntFlag{
								Name:     "rowHeight",
								Value:    150.0,
								Category: "harness",
							},
							&cli.IntFlag{
								Name:     "canvasWidth",
								Value:    600,
								Category: "harness",
							},
							&cli.Float64Flag{
								Name:     "min",
								Category: "data",
							},
							&cli.Float64Flag{
								Name:     "max",
								Category: "data",
							},
							&cli.IntFlag{
								Name:     "desiredTicks",
								Category: "data",
							},
							&cli.IntFlag{
								Name:     "measurerCacheSize",
								Category: "measurer",
								Value:    4096,
							},
							&cli.BoolFlag{
								Name: "log",
							},
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							fontSize := cmd.Float64("fontSize")
							dpi := cmd.Float64("dpi")
							axisWidth := cmd.Float64("axisWidth")
							rowHeight := cmd.Int("rowHeight")
							W := cmd.Int("canvasWidth")
							axisStartX := 50.0

							face, err := font.ParseTTF(bytes.NewReader(goregular.TTF))
							if err != nil {
								return eh.Errorf("unable to parse ttf: %w", err)
							}
							textMeasurer := NewTextMeasurerGoHarfbuzz(face)
							cachingMeasurer := NewCachingTextMeasurer(textMeasurer, cmd.Int("measurerCacheSize"))
							scorer := NewExhaustiveScorer(fontSize, dpi, axisWidth, !cmd.Bool("nonuniformDecimals"), cachingMeasurer)

							log := cmd.Bool("log")

							opts := TalbotOptions{
								Weights:   DefaultWeights,
								OnlyLoose: cmd.Bool("onlyLoose"),
								FastMode:  cmd.Bool("fastMode"),
								Qs:        nil,
							}

							otFont, err := opentype.Parse(goregular.TTF)
							if err != nil {
								return eh.Errorf("unable to parse goregular ttf: %w", err)
							}
							fontFace, err := opentype.NewFace(otFont, &opentype.FaceOptions{
								Size:    fontSize,
								DPI:     dpi,
								Hinting: xfont.HintingNone,
							})
							if err != nil {
								return eh.Errorf("unable to create goregular font face: %w", err)
							}
							defer func() { _ = fontFace.Close() }()

							var dc *debugCanvas
							prepareDc := func(nCases int) {
								// Height = (Title + 2 * AxisHeight) * Count
								H := nCases * rowHeight
								dc = newDebugCanvas(W, H, fontFace)
							}

							if log {
								// Define Test Cases
								cases := []TestCase{
									{"Standard Decades", 1, 1000, 5}, // 1, 10, 100, 1000
									{"Small Range", 10, 50, 4},       // Should trigger sub-decade logic
									{"Tiny Numbers", 0.0001, 0.1, 5}, // 10^-4 ... 10^-1
									{"Offset Data", 15, 4500, 5},     // 10, 100, 1000, 10000
									{"Large Range", 1e-5, 1e5, 10},   // Many decades
									{"Close to Power", 90, 1100, 4},  // 90 is close to 100
								}
								if cmd.IsSet("min") {
									cases = append(cases[:0],
										TestCase{
											Name:         "cli",
											Min:          cmd.Float64("min"),
											Max:          cmd.Float64("max"),
											DesiredTicks: cmd.Int("desiredTicks"),
										})
								}
								prepareDc(len(cases))

								for i, tc := range cases {
									offsetY := float64(i * rowHeight)

									var res LogResult
									res, err = TalbotLogarithmic(tc.Min, tc.Max, tc.DesiredTicks, opts, scorer)
									if err != nil {
										fmt.Printf("Error in %s: %v\n", tc.Name, err)
										continue
									}

									// 1. Title
									dc.drawStringAnchored(fmt.Sprintf("%s (Range: %g - %g)", tc.Name, tc.Min, tc.Max), 10, offsetY+20, 0, 0, colBlack)

									// 2. Draw Axis
									drawLogAxis(dc, axisStartX, offsetY+80, axisWidth, tc, res)
								}
							} else {
								// 2. Define Test Cases
								cases := []TestCase{
									{"Heckbert Standard", 8.1, 14.1, 4},
									{"Zero Crossing", -10, 10, 5},
									{"Tiny Range", 0.0, 0.1, 5},
									{"Scientific", 0, 10000000, 5},
									{"Offset Start", 0.12, 0.18, 4},
									{"Loose Constraint", 98, 452, 6},
									{"Negative Offset", -0.9, -0.1, 4},
									// A case designed to trigger overlap if not handled:
									{"Overlap Risk", 100000, 100005, 10},
								}
								if cmd.IsSet("min") {
									cases = append(cases[:0],
										TestCase{
											Name:         "cli",
											Min:          cmd.Float64("min"),
											Max:          cmd.Float64("max"),
											DesiredTicks: cmd.Int("desiredTicks"),
										})
								}
								prepareDc(3 * len(cases))

								for i, tc := range cases {
									offsetY := float64(i * rowHeight)

									cachingMeasurer.Reset()
									// Run Algorithm
									res := Talbot(tc.Min, tc.Max, tc.DesiredTicks, opts, scorer)

									// Draw Title
									dc.drawStringAnchored(fmt.Sprintf("%s %s (Request: %d, Score: %.2f, (Cache Hits: %d, Misses: %d))", res.Algorithm, tc.Name, tc.DesiredTicks, res.Score, cachingMeasurer.Hits, cachingMeasurer.Misses), 10, offsetY+20, 0, 0, colBlack)

									// Draw The Axis
									drawAxisVisual(dc, axisStartX, offsetY+80, axisWidth, tc, res)
								}
								for i, tc := range cases {
									offsetY := float64((i + len(cases)) * rowHeight)

									// Run Algorithm
									res := Nelder(tc.Min, tc.Max, tc.DesiredTicks, NelderDefaultQs)

									// Draw Title
									dc.drawStringAnchored(fmt.Sprintf("%s %s (Request: %d, Score: %.2f)", res.Algorithm, tc.Name, tc.DesiredTicks, res.Score), 10, offsetY+20, 0, 0, colBlack)

									// Draw The Axis
									drawAxisVisual(dc, axisStartX, offsetY+80, axisWidth, tc, res)
								}
								for i, tc := range cases {
									offsetY := float64((i + 2*len(cases)) * rowHeight)

									// Run Algorithm
									var res AxisLayout
									res, err = Heckbert(tc.Min, tc.Max, tc.DesiredTicks)
									if err != nil {
										return eh.Errorf("unable to apply heckbert algorithm: %w", err)
									}

									// Draw Title
									dc.drawStringAnchored(fmt.Sprintf("%s %s (Request: %d, Score: %.2f)", res.Algorithm, tc.Name, tc.DesiredTicks, res.Score), 10, offsetY+20, 0, 0, colBlack)

									// Draw The Axis
									drawAxisVisual(dc, axisStartX, offsetY+80, axisWidth, tc, res)
								}
							}

							return png.Encode(os.Stdout, dc.img)
						},
					},
				},
			},
		},
	}
}

func drawAxisVisual(dc *debugCanvas, x, y, width float64, tc TestCase, res AxisLayout) {
	// Determine the "World View"
	// We want to show slightly more than the ticks to see margins
	viewMin := math.Min(tc.Min, res.ViewMin)
	viewMax := math.Max(tc.Max, res.ViewMax)
	rangeVal := viewMax - viewMin

	// Add 5% padding visually
	viewMin -= rangeVal * 0.05
	viewMax += rangeVal * 0.05
	rangeVal = viewMax - viewMin
	scale := width / rangeVal

	mapX := func(val float64) float64 {
		return x + (val-viewMin)*scale
	}

	// 1. Draw Data Range (Blue Bar)
	// This shows where the actual data lives
	dataLeft := mapX(tc.Min)
	dataRight := mapX(tc.Max)
	dc.fillRect(dataLeft, y-10, dataRight-dataLeft, 20, colBlue)

	// 2. Draw Axis Line (Black)
	dc.drawLine(x, y, x+width, y, colBlack)

	// 3. Draw Ticks and Labels
	for tickVal, labelStr := range res.IterateTicks(func(tick float64) string {
		return fmt.Sprintf("%g", tick)
	}) {
		screenX := mapX(tickVal)

		// Tick Mark
		dc.drawLine(screenX, y, screenX, y+5, colBlack)

		// Measure text to center it
		w := dc.measureString(labelStr)

		dc.drawString(labelStr, screenX-(w/2), y+20, colBlack)
	}

	// 4. Draw Data Bounds markers (Red dots)
	dc.fillCircle(dataLeft, y, 2, colRed)
	dc.fillCircle(dataRight, y, 2, colRed)

	// Add some random data points to visualize density
	rng := rand.New(rand.NewSource(99))
	for range 20 {
		val := tc.Min + rng.Float64()*(tc.Max-tc.Min)
		px := mapX(val)
		// Jitter Y slightly
		py := y - 5 - rng.Float64()*10
		dc.fillCircle(px, py, 1.5, colGreen)
	}
}

func drawLogAxis(dc *debugCanvas, x, y, width float64, tc TestCase, res LogResult) {
	// 1. Determine Viewport (Log Space)
	// The ViewMin/ViewMax from LogResult are already in linear space (e.g., 10, 1000)
	// We need to log them for coordinate mapping.

	viewMinLog := math.Log10(res.AxisResult.ViewMin)
	viewMaxLog := math.Log10(res.AxisResult.ViewMax)
	viewRangeLog := viewMaxLog - viewMinLog

	// Mapping Function: Maps a linear value to screen X using Log scaling
	mapX := func(val float64) float64 {
		if val <= 0 {
			return x // Safety
		}
		valLog := math.Log10(val)
		t := (valLog - viewMinLog) / viewRangeLog
		return x + t*width
	}

	// 2. Draw Data Range (Blue Bar)
	dataLeft := mapX(tc.Min)
	dataRight := mapX(tc.Max)

	// Handle case where data is clipped by view (though algorithm shouldn't allow this for loose)
	if dataLeft < x {
		dataLeft = x
	}
	if dataRight > x+width {
		dataRight = x + width
	}

	dc.fillRect(dataLeft, y-10, dataRight-dataLeft, 20, colBlue)

	// 3. Draw Axis Line
	dc.drawLine(x, y, x+width, y, colBlack)

	// 4. Draw Ticks
	for tick, label := range ragged.Zip2(res.AxisResult.TickValues, res.AxisResult.TickLabels) {
		px := mapX(tick)

		// Major Tick Mark
		dc.drawLine(px, y, px, y+8, colBlack)

		// Label
		// Use the formatted label from the result
		dc.drawStringAnchored(label, px, y+25, 0.5, 1.0, colBlack)
	}

	// 5. Visualize Logarithmic Distribution (Green Dots)
	// This helps confirm the axis "feels" logarithmic
	rng := rand.New(rand.NewSource(99))

	minLog := math.Log10(tc.Min)
	maxLog := math.Log10(tc.Max)

	for range 30 {
		// Generate random point in LOG space, then convert to linear
		// This creates a uniform visual distribution on a log scale
		rLog := minLog + rng.Float64()*(maxLog-minLog)
		val := math.Pow(10, rLog)

		px := mapX(val)
		py := y - 5 - rng.Float64()*10

		dc.fillCircle(px, py, 2, colGreen)
	}
}
