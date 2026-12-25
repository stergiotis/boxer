package play

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/analytics/stats/distsql"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// play_dist_readout.go is the words of the Distribution pane: the names its
// series go by, the line above the plot that says what is drawn, and the line
// below it that reads the plot at the pointer.

// distReadoutMax is how many series the line under the plot reads at once;
// the rest are counted.
const distReadoutMax = 4

// distReadoutFont and distStatusFont are the sizes to measure the line under
// the plot and the status line by. An estimated width is generous, so the
// status line's lies under the size it is drawn at.
const (
	distReadoutFont = 11
	distStatusFont  = 11
)

// distShortLabels takes a common head off the labels. The macro labels a
// grouped series `column · key`, so in one query over one column every label
// starts alike; what is shared is the value axis's title, and what is left
// tells the series apart. axis is "" when the labels share nothing, or when
// there is only one.
func distShortLabels(labels []string) (axis string, short []string) {
	const sep = " · "
	short = slices.Clone(labels)
	if len(labels) < 2 {
		return
	}
	head, _, ok := strings.Cut(labels[0], sep)
	if !ok || head == "" {
		return
	}
	for i, l := range labels {
		rest, has := strings.CutPrefix(l, head+sep)
		if !has || rest == "" {
			return "", slices.Clone(labels)
		}
		short[i] = rest
	}
	return head, short
}

// distNumber writes a value for reading: four significant digits, and whole
// with separated thousands from 1000 up.
func distNumber(v float64) string {
	if a := math.Abs(v); a >= 1000 && a < 1e12 {
		return humanize.Comma(int64(math.Round(v)))
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// distPercent writes a share with three significant digits, and with as many
// more as keep a share short of all from reading 100%.
func distPercent(p float64) string {
	digits := 3
	if p < 1 {
		digits = max(digits, 2+int(math.Ceil(-math.Log10(1-p))))
	}
	return strconv.FormatFloat(p*100, 'g', digits, 64) + "%"
}

// distPercentTick writes the ticks of an axis of shares.
func distPercentTick(v float64, decimals int) string {
	return strconv.FormatFloat(100*v, 'f', max(decimals-2, 0), 64) + "%"
}

// shareText is the share of the series' values at or below x. Past the ends of
// the grid the share is known as a bound only, or exactly where the result
// carries the extremes.
func (inst *distSeries) shareText(x float64) string {
	last := len(inst.qs) - 1
	switch {
	case inst.haveExtremes && x < inst.xMin:
		return "0%"
	case inst.haveExtremes && x >= inst.xMax:
		return "100%"
	case x < inst.qs[0]:
		return "under " + distPercent(inst.ps[0])
	case x > inst.qs[last]:
		return "over " + distPercent(inst.ps[last])
	}
	return distPercent(inst.shareAt(x))
}

// shareAt is the share where the curve is drawn at x.
func (inst *distSeries) shareAt(x float64) float64 {
	o, err := distsql.NewGridOracle(inst.ps, inst.qs, inst.n)
	if err != nil {
		return math.NaN()
	}
	return o.CDF(x)
}

// summaryText is one series in a sentence, for the line under the plot while
// nothing is hovered, with as many of its quantiles as there is room for.
func (inst *distSeries) summaryText(room float32) string {
	n := "n = " + humanize.Comma(inst.n)
	if inst.degenerate() {
		if len(inst.qs) == 0 {
			return inst.short + ": no values."
		}
		return fmt.Sprintf("%s: every quantile is %s (%s).", inst.short, distNumber(inst.qs[0]), n)
	}
	o, err := distsql.NewGridOracle(inst.ps, inst.qs, inst.n)
	if err != nil {
		return ""
	}
	q := func(p float64) string { return distNumber(o.Quantile(p)) }
	within := func(lo, hi float64) bool { return inst.ps[0] <= lo && inst.ps[len(inst.ps)-1] >= hi }
	parts := []string{"median " + q(0.5)}
	if within(0.25, 0.75) {
		parts = append(parts, "the middle half between "+q(0.25)+" and "+q(0.75))
	}
	if within(0.05, 0.95) {
		parts = append(parts, "the middle 90% between "+q(0.05)+" and "+q(0.95))
	}
	for k := len(parts); ; k-- {
		text := inst.short + ": " + strings.Join(parts[:k], ", ") + " (" + n + ")."
		if k == 1 || fitsReadout(text, room) {
			return text
		}
	}
}

// fitsReadout says whether the line under the plot has room for text; a room
// of 0 is not known yet.
func fitsReadout(text string, room float32) bool {
	return room <= 0 || implot.Elide(text, room, distReadoutFont) == text
}

// readingOrder is the order the line reads the series in: the selected one,
// then by distance from the pointer.
func (inst *DistDriver) readingOrder(idx []int, distance func(i int) float64) []int {
	out := slices.Clone(idx)
	slices.SortStableFunc(out, func(a, b int) int {
		if (a == inst.selected) != (b == inst.selected) {
			if a == inst.selected {
				return -1
			}
			return 1
		}
		return cmp.Compare(distance(a), distance(b))
	})
	return out
}

// joinReadings writes head, the first few readings and a full stop, and counts
// the readings it leaves out. It takes as many as there is room for in the
// line, up to distReadoutMax.
func (inst *DistDriver) joinReadings(head string, parts []string) (text string) {
	for k := min(len(parts), distReadoutMax); k > 0; k-- {
		text = head + strings.Join(parts[:k], ", ")
		if k < len(parts) {
			text += fmt.Sprintf(" (and %d more)", len(parts)-k)
		}
		text += "."
		if fitsReadout(text, inst.readoutW) {
			return
		}
	}
	return
}

// ecdfReadout reads the ECDF view at (x, y).
func (inst *DistDriver) ecdfReadout(x, y float64) string {
	idx := make([]int, 0, len(inst.series))
	for i := range inst.series {
		if len(inst.series[i].qs) > 0 {
			idx = append(idx, i)
		}
	}
	idx = inst.readingOrder(idx, func(i int) float64 { return math.Abs(inst.series[i].shareAt(x) - y) })
	parts := make([]string, 0, len(idx))
	for _, i := range idx {
		s := &inst.series[i]
		parts = append(parts, s.shareText(x)+" of "+s.short)
	}
	return inst.joinReadings("At or below "+distNumber(x)+": ", parts)
}

// shiftReadout reads the Shift view's curves at the level p.
func (inst *DistDriver) shiftReadout(curves []distShiftCurve, p, y float64) string {
	idx := make([]int, len(curves))
	for k := range curves {
		idx[k] = k
	}
	slices.SortStableFunc(idx, func(a, b int) int {
		return cmp.Compare(math.Abs(curves[a].at(p)-y), math.Abs(curves[b].at(p)-y))
	})
	parts := make([]string, 0, len(curves))
	for _, k := range idx {
		cv := &curves[k]
		d := cv.at(p)
		what := distNumber(math.Abs(d)) + " above"
		if d < 0 {
			what = distNumber(-d) + " below"
		}
		lo, hi := cv.bandAt(p)
		band := "no bound here"
		switch {
		case !math.IsNaN(lo) && !math.IsNaN(hi):
			band = "band " + distNumber(lo) + " to " + distNumber(hi)
		case !math.IsNaN(lo):
			band = "at least " + distNumber(lo)
		case !math.IsNaN(hi):
			band = "at most " + distNumber(hi)
		}
		parts = append(parts, inst.series[cv.series].short+" is "+what+" ("+band+")")
	}
	return inst.joinReadings("At the "+distPercent(p)+" quantile, against "+inst.series[inst.selected].short+": ", parts)
}

// shiftSummary is the line under an unhovered Shift view: how far apart the
// distributions are on the whole.
func (inst *DistDriver) shiftSummary() string {
	base := &inst.series[inst.selected]
	parts := make([]string, 0, len(inst.series))
	for i := range inst.series {
		if i != inst.selected {
			s := &inst.series[i]
			parts = append(parts, s.short+" "+distNumber(distsql.Wasserstein1(s.ps, s.qs, base.qs)))
		}
	}
	return inst.joinReadings("Mean distance from "+base.short+"'s quantiles (Wasserstein-1): ", parts)
}

// histReadout reads the bins under x.
func (inst *DistDriver) histReadout(x float64) string {
	parts := make([]string, 0, len(inst.series))
	for i := range inst.series {
		s := &inst.series[i]
		total := distSum(s.hist[2])
		for b := range s.hist[0] {
			if x >= s.hist[0][b] && x < s.hist[1][b] && total > 0 {
				parts = append(parts, fmt.Sprintf("%s has %s of its values between %s and %s", s.short,
					distPercent(s.hist[2][b]/total), distNumber(s.hist[0][b]), distNumber(s.hist[1][b])))
				break
			}
		}
	}
	if len(parts) == 0 {
		return "No bin at " + distNumber(x) + "."
	}
	return inst.joinReadings("", parts)
}

func distSum(vs []float64) (sum float64) {
	for _, v := range vs {
		sum += v
	}
	return
}

// idleReadout is the line under the plot while the pointer is elsewhere.
func (inst *DistDriver) idleReadout() string {
	if inst.drawnView() == 1 {
		return inst.shiftSummary()
	}
	return inst.series[inst.selected].summaryText(inst.readoutW)
}

// distViewCaptions says how each view is read, in distViewNames order.
var distViewCaptions = []string{
	"The height is the share of the values at or below x. A curve further to the right has larger values.",
	"How much larger or smaller each series is than the selected one, from the smallest values on the left to the largest.",
	"The widest box is the middle half, the line in it the median. Each narrower box adds half of what is left.",
	"The area over a bin is the share of the values in it.",
}

// statusLine says what the pane is drawing and what it leaves out.
func (inst *DistDriver) statusLine() string {
	var b strings.Builder
	var totalN, totalNull int64
	for i := range inst.series {
		totalN += inst.series[i].n
		totalNull += inst.series[i].nNull
	}
	fmt.Fprintf(&b, "%d series · %s values", len(inst.series), humanize.Comma(totalN))
	if totalNull > 0 {
		fmt.Fprintf(&b, " and %s nulls", humanize.Comma(totalNull))
	}
	estimators, exact := inst.estimators()
	fmt.Fprintf(&b, " · estimator: %s", strings.Join(estimators, ", "))
	if band := inst.bandNote(); band != "" {
		b.WriteString(" · shaded: " + band)
		if !exact {
			b.WriteString(", sketch error not included")
		}
	}
	if !inst.sharedGrid && len(inst.series) > 1 {
		b.WriteString(" · Shift needs the same ps in every series")
	}
	if inst.truncated > 0 {
		fmt.Fprintf(&b, " · %s more series not shown (cap %d, GROUP BY coarser)",
			humanize.Comma(inst.truncated), distMaxSeries)
	}
	return b.String()
}

// statusLineShort is the status line for a pane too narrow for it: the same
// facts without the words, which the line's hover has.
func (inst *DistDriver) statusLineShort() string {
	var totalN int64
	for i := range inst.series {
		totalN += inst.series[i].n
	}
	estimators, exact := inst.estimators()
	text := fmt.Sprintf("%d series · %s values · %s", len(inst.series), humanize.Comma(totalN), strings.Join(estimators, ", "))
	if inst.bandNote() != "" {
		text += fmt.Sprintf(" · %.0f%% DKW bands", (1-distBandAlpha)*100)
		if !exact {
			text += " without sketch error"
		}
	}
	if inst.truncated > 0 {
		text += " · " + humanize.Comma(inst.truncated) + " more series not shown"
	}
	return text
}

// estimators is how the quantiles were made, and whether all of them exactly.
func (inst *DistDriver) estimators() (names []string, exact bool) {
	exact = true
	for i := range inst.series {
		e := inst.series[i].estimator
		if e == "" {
			e = "unlabelled"
		}
		exact = exact && e == "exact-hf7"
		if !slices.Contains(names, e) {
			names = append(names, e)
		}
	}
	return
}

// bandNote names the shading on the drawn view; "" on a view that has none.
func (inst *DistDriver) bandNote() string {
	level := (1 - distBandAlpha) * 100
	switch inst.drawnView() {
	case 0:
		if len(inst.series) > distMaxBandsAll {
			return fmt.Sprintf("%.0f%% confidence band (DKW) of the selected series", level)
		}
		return fmt.Sprintf("%.0f%% confidence band (DKW) of each series", level)
	case 1:
		if len(inst.series)-1 > distMaxBandsAll {
			return fmt.Sprintf("%.0f%% confidence band (DKW) of the series whose chip is hovered", level)
		}
		return fmt.Sprintf("%.0f%% confidence band (DKW) of each comparison", level)
	}
	return ""
}

// statusHover is what the status line's abbreviations stand for, and what the
// shading does and does not claim.
func (inst *DistDriver) statusHover() string {
	var b strings.Builder
	b.WriteString(inst.statusLine() + ".\n")
	level := (1 - distBandAlpha) * 100
	switch inst.drawnView() {
	case 0:
		fmt.Fprintf(&b, "The band is simultaneous: with %.0f%% confidence the whole true curve of a series lies inside its band "+
			"(Dvoretzky-Kiefer-Wolfowitz, for values drawn independently). It speaks for one series at a time, not for all of them together.", level)
	case 1:
		fmt.Fprintf(&b, "The band is simultaneous: with %.0f%% confidence the true difference lies inside it at every quantile "+
			"(Dvoretzky-Kiefer-Wolfowitz, for values drawn independently). It speaks for one comparison at a time. "+
			"Where it runs to the edge of the plot, the sample sets no bound.", level)
	default:
		b.WriteString("This view draws no confidence band.")
	}
	if _, exact := inst.estimators(); !exact {
		b.WriteString("\nThe quantiles come from an estimator other than exact-hf7. Its own error is not shown.")
	}
	return b.String()
}
