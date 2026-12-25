package timeline

import (
	"math"
	"slices"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// flagLabelGapPx stands between a flag and its label, and between a label and
// whatever ends its room.
const flagLabelGapPx float32 = 4

// flagLabel is an annotation's label as drawn beside its flag. text is empty
// where there is no room for it.
type flagLabel struct {
	x    float32
	text string
}

// placeFlagLabels finds the room beside each flag for its annotation's label:
// to the right, up to the next flag of the row or the dash of a flag in a row
// above, and for the last flag of a row otherwise to the left. A label that
// does not fit whole is left out; the flag's tooltip has it.
func (inst *Timeline) placeFlagLabels(fl *flagLayout, axisStartPx, axisEndPx float32) {
	if inst.Opts.NoFlagLabels || len(fl.anns) == 0 || fl.rowCount <= 0 {
		return
	}
	order := make([]int, len(fl.anns))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case fl.flagXs[a] < fl.flagXs[b]:
			return -1
		case fl.flagXs[a] > fl.flagXs[b]:
			return 1
		}
		return 0
	})
	halfW := inst.visuals.AnnotationFlagW / 2
	font := textmetrics.Proportional(tickLabelFontSize)
	fl.labels = make([]flagLabel, len(fl.anns))
	place := func(i int, room float32) (text string, w float32) {
		label := fl.anns[i].Label
		if label == "" || room <= 0 {
			return
		}
		if w = textmetrics.Width(label, font); w > room {
			return
		}
		return label, w
	}
	// ends[r] is what ends the room of a label in row r, coming from the
	// right: the nearest flag of the row, or the nearest dash that crosses it.
	ends := make([]float32, fl.rowCount)
	lastOfRow := make([]bool, len(fl.anns))
	for r := range ends {
		ends[r] = axisEndPx
	}
	seen := make([]bool, fl.rowCount)
	for _, i := range slices.Backward(order) {
		r := fl.rows[i]
		x := fl.flagXs[i] + halfW + flagLabelGapPx
		if text, _ := place(i, ends[r]-flagLabelGapPx-x); text != "" {
			fl.labels[i] = flagLabel{x: x, text: text}
		}
		lastOfRow[i] = !seen[r]
		seen[r] = true
		ends[r] = fl.flagXs[i] - halfW
		for below := r + 1; below < fl.rowCount; below++ {
			ends[below] = min(ends[below], fl.xs[i])
		}
	}
	// From the left: starts[r] is where the row is free again.
	starts := make([]float32, fl.rowCount)
	for r := range starts {
		starts[r] = axisStartPx
	}
	for _, i := range order {
		r := fl.rows[i]
		right := fl.flagXs[i] - halfW - flagLabelGapPx
		if fl.labels[i].text == "" && lastOfRow[i] {
			if text, w := place(i, right-starts[r]-flagLabelGapPx); text != "" {
				fl.labels[i] = flagLabel{x: right - w, text: text}
			}
		}
		starts[r] = fl.flagXs[i] + halfW
		if l := fl.labels[i]; l.text != "" && l.x > fl.flagXs[i] {
			starts[r] = l.x + textmetrics.Width(l.text, font)
		}
		for below := r + 1; below < fl.rowCount; below++ {
			starts[below] = max(starts[below], fl.xs[i])
		}
	}
}

// inkOn picks, of the theme's two extremes, the one that reads better on a
// fill (WCAG contrast): the hues of the qualitative cycle run from yellow to
// dark blue, and no single ink reads on all of them.
func inkOn(fill styletokens.RGBA8) (ink color.Color) {
	a, b := styletokens.NeutralTextExtreme, styletokens.NeutralBgExtreme
	if contrast(b, fill) > contrast(a, fill) {
		a = b
	}
	return color.Hex(a.AsHex())
}

func contrast(a, b styletokens.RGBA8) (ratio float64) {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func luminance(c styletokens.RGBA8) (y float64) {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}
