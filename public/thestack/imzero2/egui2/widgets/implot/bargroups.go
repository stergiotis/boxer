package implot

import "math"

// BarGroupsFlags selects the layout of a BarGroups call (upstream's
// ImPlotBarGroupsFlags).
type BarGroupsFlags uint8

const (
	// BarGroupsHorizontal lays the groups out along y with bars running
	// along x, as BarsH does.
	BarGroupsHorizontal BarGroupsFlags = 1 << iota
	// BarGroupsStacked stacks the series of a group on one bar instead of
	// placing them side by side.
	BarGroupsStacked
)

// BarGroups declares one bars series per label, drawn as groups at the
// given positions: values[i][g] is series i's value in group g. Port of
// upstream's PlotBarGroups.
//
// Side by side (the default), each group spans groupSize plot units and
// its series split that span into equal bars in label order. A series the
// legend hides keeps its slot, so the other bars do not move.
//
// With BarGroupsStacked, each group is one bar of width groupSize and the
// series stack on it in label order: positive values upward (rightward
// with BarGroupsHorizontal) from 0, negative values downward from 0, each
// sign on its own stack, as upstream does. A hidden series leaves the
// stack, so the layers above it close the gap and the total shown is the
// total of the visible series. A NaN value draws no segment and does not
// advance the stack.
//
// Deviation from upstream: positions are explicit (upstream places group
// g at g + shift), so groups can sit on a time axis or at uneven spacing;
// a category axis passes 0, 1, … and names them with SetupAxisTicks.
// values[i] shorter than positions leaves the tail groups without that
// series. Each series is an ordinary bars item with its own palette slot
// and legend row, so the call is shorthand for len(labels) Bars/BarsH
// calls with the offsets or bases worked out; a SetNextStyle before it
// styles the first series only.
func (p *Plot) BarGroups(labels []string, values [][]float64, positions []float64, groupSize float64, flags BarGroupsFlags) *Plot {
	kind := seriesKindBars
	if flags&BarGroupsHorizontal != 0 {
		kind = seriesKindBarsH
	}
	items := min(len(labels), len(values))
	if items == 0 {
		return p
	}
	if flags&BarGroupsStacked == 0 {
		w := groupSize / float64(items)
		for i := range items {
			off := -groupSize/2 + w/2 + float64(i)*w
			pos := make([]float64, len(positions))
			for g, x := range positions {
				pos[g] = x + off
			}
			p.addBars(barGroupSeries(kind, labels[i], pos, values[i], w, nil))
		}
		return p
	}
	posTop := make([]float64, len(positions))
	negTop := make([]float64, len(positions))
	for i := range items {
		vs := values[i]
		n := min(len(vs), len(positions))
		base := make([]float64, n)
		top := make([]float64, n)
		visible := !p.st.hidden[labels[i]]
		for g := range n {
			v := vs[g]
			if math.IsNaN(v) {
				base[g], top[g] = math.NaN(), math.NaN()
				continue
			}
			acc := &posTop[g]
			if v < 0 {
				acc = &negTop[g]
			}
			base[g], top[g] = *acc, *acc+v
			if visible {
				*acc += v
			}
		}
		p.addBars(barGroupSeries(kind, labels[i], positions[:n], top, groupSize, base))
	}
	return p
}

// barGroupSeries builds one BarGroups series in the (xs, ys) order of the
// orientation: values on y for vertical bars, on x for horizontal ones.
func barGroupSeries(kind seriesKindE, label string, pos, vals []float64, size float64, refs []float64) seriesFrame {
	s := seriesFrame{kind: kind, label: label, xs: pos, ys: vals, width: size, refs: refs}
	if kind == seriesKindBarsH {
		s.xs, s.ys = vals, pos
	}
	return s
}
