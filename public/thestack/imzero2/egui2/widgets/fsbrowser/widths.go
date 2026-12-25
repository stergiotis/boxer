package fsbrowser

import (
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
)

// Column-width persistence (ADR-0151). The widget keys its columns by what
// they show — name, size, modified, then the host's — with the view appended
// to the type, so a width fitted to the list does not reach the outline,
// whose name column carries the indent and the disclosure control.
const (
	// MaxColumnWidth bounds a drag and a stored width.
	MaxColumnWidth float32 = 1200
	// widthContentMin is the narrowest a column's content may be; the floor
	// adds the cell inset on both sides (the how-to's "two insets" rule).
	widthContentMin float32 = 24

	widthViewList    = ";view=list"
	widthViewOutline = ";view=outline"

	// fillSlack is kept off the width FillWidth fills, so a rounding of the
	// columns' sum cannot tip the table into a horizontal scroll bar.
	fillSlack float32 = 2
	// fillStep is how far a reported width is from the one sent before it
	// is read as a drag; below it, it is the crate's rounding.
	fillStep float32 = 0.5
	// fillNameWidth is what FillWidth leaves the name column while the other
	// columns have room above their floors to give: a file is picked by its
	// name, and a size or a time cut short is the smaller loss.
	fillNameWidth float32 = 120
	// readableNameWidth is what the name column is to have before a column
	// beside it is drawn at all: the outline's indent, disclosure and icon,
	// and a file name of some twenty letters.
	readableNameWidth float32 = 200
)

// MinColumnWidth is the drag floor for the density: content plus both cell
// insets. A host building a [colwidth.Resolver] for this widget passes the
// same number as Opts.MinPoints, so a column cannot be dragged below what
// will come back on the next load.
func MinColumnWidth(density styletokens.DensityE) float32 {
	return widthContentMin + 2*cellInset(density)
}

// cellInset is the gap between a cell's content and its column gridline, both
// sides. It is the tree widget's number and moves with it — the outline mode
// draws its cells through that widget, so a browser whose list mode insets its
// columns differently would shift every column as the reader switches modes.
func cellInset(density styletokens.DensityE) float32 {
	return styletokens.PaddingTight(density)
}

// declaredWidth is a host column's width as declared, or the default.
func declaredWidth(col Column) float32 {
	if col.Width <= 0 {
		return defaultColumnWidth
	}
	return col.Width
}

// leaveOutColumns is the input without the columns that have no room beside
// a readable name in a table paneW wide: the time goes first, then the size,
// then the host's from the last to the first. It goes by the declared widths,
// so a pane made wider brings a column back and a drag of one column never
// takes another away. Without FillWidth the table scrolls sideways and every
// column is drawn; so it is before the pane has been measured.
func (in Input) leaveOutColumns(paneW float32) Input {
	if !in.FillWidth || paneW <= 0 {
		return in
	}
	room := paneW - fillSlack - readableNameWidth - defaultSizeWidth - defaultTimeWidth
	for _, col := range in.Columns {
		room -= declaredWidth(col)
	}
	if room < 0 {
		in.noTime = true
		room += defaultTimeWidth
	}
	if room < 0 {
		in.noSize = true
		room += defaultSizeWidth
	}
	for room < 0 && len(in.Columns) > 0 {
		last := len(in.Columns) - 1
		room += declaredWidth(in.Columns[last])
		in.Columns = in.Columns[:last]
	}
	return in
}

// widthColumns names the columns for the resolver, in emission order.
func (in Input) widthColumns(view string) []colwidth.Column {
	cols := make([]colwidth.Column, 0, in.builtinColumns()+len(in.Columns))
	cols = append(cols, colwidth.Column{Name: "name", Type: "fsname" + view})
	if !in.noSize {
		cols = append(cols, colwidth.Column{Name: "size", Type: "bytes" + view})
	}
	if !in.noTime {
		cols = append(cols, colwidth.Column{Name: "modified", Type: "time" + view})
	}
	for _, col := range in.Columns {
		t := col.WidthType
		if t == "" {
			t = "host"
		}
		name := col.WidthName
		if name == "" {
			name = col.Header
		}
		cols = append(cols, colwidth.Column{Name: name, Type: t + view})
	}
	return cols
}

// widthDefaults is what the columns are without an override.
func (in Input) widthDefaults() []float64 {
	out := make([]float64, 0, in.builtinColumns()+len(in.Columns))
	out = append(out, float64(defaultNameWidth))
	if !in.noSize {
		out = append(out, float64(defaultSizeWidth))
	}
	if !in.noTime {
		out = append(out, float64(defaultTimeWidth))
	}
	for _, col := range in.Columns {
		out = append(out, float64(declaredWidth(col)))
	}
	return out
}

// widthPlan is one frame's resolved widths for one view of the widget.
type widthPlan struct {
	on     bool
	tag    string
	cols   []colwidth.Column
	widths []float64
	epoch  uint32
	// fill is the view's FillWidth layout, nil when that is off; floor the
	// drag floor it keeps. resolvedName is the name column's width before
	// the layout replaced it: what the resolver believes it sent, and so
	// what it is told came back.
	fill         *fillT
	floor        float32
	resolvedName float64
}

// planWidths resolves the view's widths through the host's resolver, opening
// the resolver's settle window when the column set changed (a report that
// follows a change describes the previous columns). Without a resolver the
// plan is the defaults under [seedWidthEpoch] and nothing is observed.
func (in Input) planWidths(st *State, view string, density styletokens.DensityE) (plan widthPlan) {
	defer func() { in.fillName(st, &plan, view, density) }()
	plan.widths = in.widthDefaults()
	plan.cols = in.widthColumns(view)
	if in.Widths == nil {
		seeded := &st.widthSeededList
		if view == widthViewOutline {
			seeded = &st.widthSeededOutline
		}
		plan.epoch = seedWidthEpoch
		if *seeded {
			plan.epoch++
		}
		*seeded = true
		return
	}
	tag := in.WidthTag
	if tag == "" {
		tag = in.ScopeKey
	}
	if view == widthViewOutline {
		tag += "/outline"
	}
	plan.on, plan.tag = true, tag
	sig := widthSignature(plan.cols)
	seen := &st.widthSigList
	if view == widthViewOutline {
		seen = &st.widthSigOutline
	}
	if *seen != sig {
		if *seen != "" {
			in.Widths.MarkReseed(tag)
		}
		*seen = sig
	}
	plan.widths = in.Widths.Resolve(tag, plan.cols, 0, plan.widths)
	plan.epoch = in.Widths.Epoch(tag)
	return
}

// fillName hands the plan to the view's FillWidth layout (fill.go): the
// widths become the layout's, and its generation is added to the plan's so
// the binding re-applies when either moves.
func (in Input) fillName(st *State, plan *widthPlan, view string, density styletokens.DensityE) {
	if len(plan.widths) == 0 {
		return
	}
	plan.resolvedName = plan.widths[0]
	if !in.FillWidth {
		return
	}
	f := &st.fillList
	if view == widthViewOutline {
		f = &st.fillOutline
	}
	plan.fill, plan.floor = f, MinColumnWidth(density)
	f.plan(plan.widths, plan.epoch, st.tableW, plan.floor)
	for i, w := range f.w {
		plan.widths[i] = float64(w)
	}
	plan.epoch += f.epoch
}

// observeWidths takes the table's reported widths: to the FillWidth layout
// first, which reads a drag out of them, then to the resolver. Under
// FillWidth the resolver is told the layout rather than the report — a column
// that gave to its neighbour's drag moved as surely as the dragged one — and
// for the name column what the resolver itself sent: that width follows the
// pane, and captured it would be written on every resize as though dragged.
func (in Input) observeWidths(st *State, plan widthPlan, fetched []float32, view string) {
	if len(fetched) == 0 {
		return
	}
	if plan.fill != nil {
		plan.fill.dragged(fetched, plan.floor)
		if len(plan.fill.w) == len(fetched) {
			fetched = plan.fill.w
		}
	}
	if !plan.on {
		return
	}
	seen := &st.widthsSeenList
	if view == widthViewOutline {
		seen = &st.widthsSeenOutline
	}
	firstShow := !*seen
	*seen = true
	widths := make([]float64, len(fetched))
	for i, w := range fetched {
		widths[i] = float64(w)
	}
	if plan.fill != nil {
		widths[0] = plan.resolvedName
	}
	in.Widths.Observe(plan.tag, plan.cols, widths, 0, firstShow, time.Now())
}

func widthSignature(cols []colwidth.Column) string {
	var sb strings.Builder
	for _, c := range cols {
		sb.WriteString(c.Name)
		sb.WriteByte(0)
		sb.WriteString(c.Type)
		sb.WriteByte(1)
	}
	return sb.String()
}
