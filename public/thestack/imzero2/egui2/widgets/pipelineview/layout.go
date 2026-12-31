package pipelineview

import (
	"math"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Layout geometry is in the imzero2 painter's space: points, top-left
// origin, y increasing downward. Compute is deterministic by construction
// (ADR-0119 SD2): model order is the universal tiebreak — tree order for
// stages, declaration order for ports and endpoints, model order for edges —
// and no map iteration or randomness reaches the output.

// LayoutOpts tunes Compute. The zero value is valid.
type LayoutOpts struct {
	// FontSize is the stage-label font size in points; 0 means 14. Endpoint
	// labels use 0.85× of it.
	FontSize float64
	// MeasureText returns the rendered extent of text at fontSize. Nil uses a
	// monospace-flavoured estimate (0.60×size per rune, 1.45×size line
	// height) — adequate for box sizing; a renderer with real measurements
	// (MeasureTextBind) can inject them for tighter boxes.
	MeasureText func(text string, fontSize float64) (w, h float64)
	// MaxWidth wraps the spine into rows, read like lines of text, when one
	// row would be wider; 0 keeps a single row. Only the outermost series
	// breaks: a parallel group stays in one row, so a layout holding a wide
	// one can still come out wider than MaxWidth. Pass the width of the pane
	// the layout is drawn in, and a long pipeline keeps its text at FontSize
	// where a single row would have to be scaled down to fit.
	MaxWidth float64
}

// Spacing constants (points). Deliberately not knobs until a consumer needs
// them — the closed set keeps layouts uniform across the gallery.
const (
	defaultFontSize   = 14.0
	endpointFontScale = 0.85
	stagePadX         = 14.0
	stagePadY         = 9.0
	endPadX           = 10.0
	endPadY           = 6.0
	minStageW         = 64.0
	minEndW           = 52.0
	colGap            = 56.0 // horizontal gap between adjacent columns
	parGap            = 26.0 // vertical gap between parallel branches
	sideGap           = 22.0 // stage edge → north/south endpoint gap
	axialGap          = 40.0 // stage edge → east/west endpoint gap
	laneSep           = 24.0 // separation between stacked skip/feedback lanes
	wrapSep           = 18.0 // separation between lanes, and lanes and boxes, in the channel between two rows
	turnGap           = 20.0 // row end → the first vertical segment of an edge leaving or entering the row there
	trackSep          = 10.0 // separation between vertical segments in one gap
	epStackGap        = 10.0 // separation between endpoints homed to one pin
	storeCapPad       = 20.0 // extra height for Store cylinders: the ellipse caps eat ~2×ry of visual height, so the body still fits the label block
	sublabelScale     = 0.85 // sublabel font relative to the endpoint font
	margin            = 14.0
)

// The geometry of the shapes a painter has to agree with the layout on, in
// layout units (points before the fit scale).
const (
	// ChevronInset is how deep a chevron stage's west notch and its east
	// point reach into its bounding box.
	ChevronInset = 10.0
	// QueueCells is the number of boxes a queue endpoint draws.
	QueueCells = 6
	// QueueCellSize is the side of one box of a queue endpoint.
	QueueCellSize = 10.0
	// QueueCellGap separates two boxes of a queue endpoint.
	QueueCellGap = 5.0
	// QueueTextGap separates a queue endpoint's row of boxes from the label
	// over it and the sublabel under it.
	QueueTextGap = 3.0
)

// QueueRowWidth is the width of a queue endpoint's row of boxes.
func QueueRowWidth() float64 {
	return QueueCells*QueueCellSize + (QueueCells-1)*QueueCellGap
}

// Point is a 2-D coordinate in the output space.
type Point struct{ X, Y float64 }

// NodeKind distinguishes the two drawable node families.
type NodeKind uint8

const (
	// NodeStage is a spine stage box.
	NodeStage NodeKind = iota
	// NodeEndpoint is a terminal artifact glyph.
	NodeEndpoint
)

// NodeLayout is a placed node. Center is the node centre; W and H the full
// bounding-box size.
type NodeLayout struct {
	ID       string
	Label    string
	Sublabel string // endpoint detail line; drawn smaller under Label
	Kind     NodeKind
	EKind    EndpointKind // meaningful when Kind == NodeEndpoint
	Shape    StageShape   // meaningful when Kind == NodeStage
	Center   Point
	W, H     float64
}

// PortPin is a placed named port: a point on its stage's border.
type PortPin struct {
	Stage string
	Port  string
	Class PortClass
	Pos   Point
}

// EdgeKind tags how an edge was routed, for styling.
type EdgeKind uint8

const (
	// EdgeSpine is primary flow along the spine (implied adjacency, explicit
	// adjacent edges, and axial endpoint sources/sinks).
	EdgeSpine EdgeKind = iota
	// EdgeSide connects a named side port with its endpoint.
	EdgeSide
	// EdgeSkip is an explicit forward primary edge bypassing at least one
	// column; routed through a lane above its row, or between the rows it
	// joins.
	EdgeSkip
	// EdgeFeedback is an explicit primary edge whose target is not later
	// than its source; routed through a lane below its row, or between the
	// rows it joins, dashed.
	EdgeFeedback
)

// EdgeLayout is a routed edge: an orthogonal polyline (Points, ≥2) the
// renderer may round at interior corners. The final segment's direction is
// the arrow-head direction.
type EdgeLayout struct {
	From, To Ref
	Label    string
	Kind     EdgeKind
	Class    PortClass // Primary for spine/skip/feedback; the port's class for side edges
	Dashed   bool
	Points   []Point
	LabelPos *Point // anchor for Label (longest-segment midpoint); nil when unlabeled
	Volume   float64
}

// Layout is the positioned result. Every coordinate falls within
// [0,Width] × [0,Height].
type Layout struct {
	Nodes  []NodeLayout
	Pins   []PortPin
	Edges  []EdgeLayout
	Width  float64
	Height float64
	// FontSize is the stage-label size the boxes were measured for; a
	// renderer should paint labels at this size (pre-fit-scale) so text and
	// boxes agree. Endpoint labels use endpointFontScale× of it.
	FontSize float64
}

func estimateText(text string, fontSize float64) (w, h float64) {
	n := 0
	for range text {
		n++
	}
	return 0.60 * fontSize * float64(n), 1.45 * fontSize
}

type homeSideE uint8

const (
	homeSideSouth homeSideE = iota
	homeSideNorth
	homeSideEast
	homeSideWest
)

type stageInfo struct {
	st               Stage
	col, row         int
	w                float64
	centerX, centerY float64
	southPorts       []Port // diagnostics (decl order) then artifacts (decl order)
	northPorts       []Port // configs (decl order)
	maxNorthEndH     float64
	maxSouthEndH     float64
	above, below     float64 // vertical extent around the spine line
}

type epInfo struct {
	ep               Endpoint
	w, h             float64
	homed            bool
	side             homeSideE
	stage            string // home stage
	port             string // home pin name ("" for east/west axial homes)
	centerX, centerY float64
}

// Compute validates p and lays it out. See the package doc for the space and
// the determinism contract.
func Compute(p Pipeline, opts LayoutOpts) (*Layout, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	fontSize := opts.FontSize
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	measure := opts.MeasureText
	if measure == nil {
		measure = estimateText
	}

	// ---- stages: tree order, sizes, columns -------------------------------
	var order []string
	byID := make(map[string]*stageInfo, 16)
	stageH := 0.0
	walkStages(p.Root, func(st Stage) {
		si := &stageInfo{st: st}
		lw, lh := measure(labelOr(st.Label, st.ID), fontSize)
		si.w = math.Max(minStageW, lw+2*stagePadX)
		if st.Shape == StageChevron {
			// The notch and the point take their depth from the label's
			// room, so the box grows by both.
			si.w += 2 * ChevronInset
		}
		if lh+2*stagePadY > stageH {
			stageH = lh + 2*stagePadY
		}
		for _, po := range st.Ports {
			switch po.Class {
			case PortDiagnostic:
				si.southPorts = append(si.southPorts, po)
			case PortConfig:
				si.northPorts = append(si.northPorts, po)
			}
		}
		for _, po := range st.Ports { // artifacts east of diagnostics
			if po.Class == PortArtifact {
				si.southPorts = append(si.southPorts, po)
			}
		}
		byID[st.ID] = si
		order = append(order, st.ID)
	})

	var colSpan func(el Element) int
	colSpan = func(el Element) int {
		switch v := el.(type) {
		case Stage:
			return 1
		case Group:
			if v.Par {
				m := 0
				for _, ch := range v.Children {
					if s := colSpan(ch); s > m {
						m = s
					}
				}
				return m
			}
			s := 0
			for _, ch := range v.Children {
				s += colSpan(ch)
			}
			return s
		}
		return 0
	}
	var assignCols func(el Element, c0 int)
	assignCols = func(el Element, c0 int) {
		switch v := el.(type) {
		case Stage:
			byID[v.ID].col = c0
		case Group:
			if v.Par {
				for _, ch := range v.Children {
					assignCols(ch, c0)
				}
				return
			}
			cc := c0
			for _, ch := range v.Children {
				assignCols(ch, cc)
				cc += colSpan(ch)
			}
		}
	}
	nCols := colSpan(p.Root)
	assignCols(p.Root, 0)

	// ---- endpoints: sizes and homes ---------------------------------------
	var epOrder []string
	eps := make(map[string]*epInfo, len(p.Endpoints))
	for _, ep := range p.Endpoints {
		lw, lh := measure(labelOr(ep.Label, ep.ID), fontSize*endpointFontScale)
		slh := 0.0
		if ep.Sublabel != "" {
			var slw float64
			slw, slh = measure(ep.Sublabel, fontSize*endpointFontScale*sublabelScale)
			lw = math.Max(lw, slw)
		}
		h := lh + slh + 2*endPadY
		switch ep.Kind {
		case EndpointStore:
			h += storeCapPad
		case EndpointQueue:
			// The row of boxes sits on the centre line, where an axial
			// edge meets the node, so the text lines over and under it
			// take the same room whichever is taller.
			lw = math.Max(lw, QueueRowWidth())
			h = QueueCellSize + 2*(math.Max(lh, slh)+QueueTextGap)
		}
		eps[ep.ID] = &epInfo{ep: ep, w: math.Max(minEndW, lw+2*endPadX), h: h}
		epOrder = append(epOrder, ep.ID)
	}
	portClassOf := func(st Stage, name string) PortClass {
		for _, po := range st.Ports {
			if po.Name == name {
				return po.Class
			}
		}
		return PortPrimary
	}
	// The first edge referencing an endpoint homes it (model order — SD2's
	// universal tiebreak); later edges route to wherever it landed.
	for _, e := range p.Edges {
		switch {
		case e.To.IsEndpoint() && !e.From.IsEndpoint():
			ei := eps[e.To.Endpoint]
			if ei.homed {
				continue
			}
			ei.homed = true
			ei.stage = e.From.Stage
			if e.From.Port == "" {
				ei.side = homeSideEast
			} else {
				ei.side = homeSideSouth
				ei.port = e.From.Port
			}
		case e.From.IsEndpoint() && !e.To.IsEndpoint():
			ei := eps[e.From.Endpoint]
			if ei.homed {
				continue
			}
			ei.homed = true
			ei.stage = e.To.Stage
			if e.To.Port == "" {
				ei.side = homeSideWest
			} else {
				ei.side = homeSideNorth
				ei.port = e.To.Port
			}
		}
	}
	for _, id := range epOrder {
		ei := eps[id]
		if !ei.homed {
			return nil, eb.Build().Str("id", id).Errorf("endpoint is not referenced by any edge")
		}
		si := byID[ei.stage]
		switch ei.side {
		case homeSideSouth:
			if ei.h > si.maxSouthEndH {
				si.maxSouthEndH = ei.h
			}
		case homeSideNorth:
			if ei.h > si.maxNorthEndH {
				si.maxNorthEndH = ei.h
			}
		}
	}

	// ---- vertical extents and spine placement -----------------------------
	for _, id := range order {
		si := byID[id]
		si.above = stageH / 2
		if si.maxNorthEndH > 0 {
			si.above += sideGap + si.maxNorthEndH
		}
		si.below = stageH / 2
		if si.maxSouthEndH > 0 {
			si.below += sideGap + si.maxSouthEndH
		}
	}
	var extents func(el Element) (above, below float64)
	extents = func(el Element) (above, below float64) {
		switch v := el.(type) {
		case Stage:
			si := byID[v.ID]
			return si.above, si.below
		case Group:
			if !v.Par {
				for _, ch := range v.Children {
					ca, cb := extents(ch)
					above = math.Max(above, ca)
					below = math.Max(below, cb)
				}
				return
			}
			total := 0.0
			for i, ch := range v.Children {
				ca, cb := extents(ch)
				total += ca + cb
				if i > 0 {
					total += parGap
				}
			}
			return total / 2, total / 2
		}
		return
	}
	var placeY func(el Element, line float64)
	placeY = func(el Element, line float64) {
		switch v := el.(type) {
		case Stage:
			byID[v.ID].centerY = line
		case Group:
			if !v.Par {
				for _, ch := range v.Children {
					placeY(ch, line)
				}
				return
			}
			above, _ := extents(v)
			cursor := line - above
			for i, ch := range v.Children {
				if i > 0 {
					cursor += parGap
				}
				ca, cb := extents(ch)
				placeY(ch, cursor+ca)
				cursor += ca + cb
			}
		}
	}
	placeY(p.Root, 0)

	// ---- shelves ----------------------------------------------------------
	// North/south endpoints of one stage form a non-overlapping row centred
	// on the stage (a shelf). A shelf is part of its column's width, so gap
	// tracks (which run at spine heights) never cross a shelf box.
	southRow := make(map[string][]string, 4)
	northRow := make(map[string][]string, 4)
	for _, id := range epOrder {
		ei := eps[id]
		switch ei.side {
		case homeSideSouth:
			southRow[ei.stage] = append(southRow[ei.stage], id)
		case homeSideNorth:
			northRow[ei.stage] = append(northRow[ei.stage], id)
		}
	}
	rowWidth := func(ids []string) (total float64) {
		for i, id := range ids {
			total += eps[id].w
			if i > 0 {
				total += epStackGap
			}
		}
		return
	}
	shelfW := make(map[string]float64, 4)
	for _, sid := range order {
		shelfW[sid] = math.Max(rowWidth(southRow[sid]), rowWidth(northRow[sid]))
	}

	// ---- columns and rows → x ---------------------------------------------
	colW := make([]float64, nCols)
	for _, id := range order {
		si := byID[id]
		if w := math.Max(si.w, shelfW[id]); w > colW[si.col] {
			colW[si.col] = w
		}
	}
	// What a column's axial endpoints reach past it, west and east.
	westOf, eastOf := make([]float64, nCols), make([]float64, nCols)
	for _, id := range epOrder {
		ei := eps[id]
		col := byID[ei.stage].col
		switch ei.side {
		case homeSideWest:
			westOf[col] = math.Max(westOf[col], axialGap+ei.w)
		case homeSideEast:
			eastOf[col] = math.Max(eastOf[col], axialGap+ei.w)
		}
	}
	// colRow is the row of each column; a break falls between two elements
	// of the outermost series only.
	colRow := make([]int, nCols)
	colX := make([]float64, nCols)
	nRows := 1
	{
		units := outermostSeries(p.Root)
		maxW := opts.MaxWidth - 2*margin
		col, xcur := 0, 0.0
		for i, u := range units {
			span := colSpan(u)
			uw := colGap * float64(span-1)
			for ci := col; ci < col+span; ci++ {
				uw += colW[ci]
			}
			// An edge to the next row leaves past the row's last column.
			tail := eastOf[col+span-1]
			if i+1 < len(units) {
				tail = math.Max(tail, turnGap)
			}
			switch {
			case i == 0:
				xcur = westOf[col]
			case opts.MaxWidth > 0 && xcur+uw+tail > maxW:
				nRows++
				xcur = math.Max(westOf[col], turnGap)
			}
			for ci := col; ci < col+span; ci++ {
				colRow[ci] = nRows - 1
				colX[ci] = xcur
				xcur += colW[ci] + colGap
			}
			col += span
		}
	}
	for _, id := range order {
		si := byID[id]
		si.row = colRow[si.col]
		si.centerX = colX[si.col] + colW[si.col]/2
	}
	// The gap an edge uses after or before a column, and the vertical tracks
	// in it. Between two columns of a row the tracks spread both ways from
	// the gap's centre; at a row's end they step outward from the boxes.
	trackCount := make(map[int]int, 8)
	trackAfter := func(col int) float64 {
		idx := trackCount[col]
		trackCount[col]++
		if col+1 >= nCols || colRow[col+1] != colRow[col] {
			return colX[col] + colW[col] + turnGap + float64(idx)*trackSep
		}
		// 0, +1, -1, +2, -2, … around the gap centre.
		var k float64
		if idx > 0 {
			if idx%2 == 1 {
				k = float64((idx + 1) / 2)
			} else {
				k = -float64(idx / 2)
			}
		}
		return colX[col] + colW[col] + colGap/2 + k*trackSep
	}
	trackBefore := func(col int) float64 {
		if col > 0 && colRow[col-1] == colRow[col] {
			return trackAfter(col - 1)
		}
		idx := trackCount[-1-col]
		trackCount[-1-col]++
		return colX[col] - turnGap - float64(idx)*trackSep
	}

	// ---- endpoint placement, every row on line 0 --------------------------
	// Shelves centre on their stage; edges elbow from their pin when pin and
	// endpoint drift apart (sideRoute).
	placeRow := func(si *stageInfo, ids []string, north bool) {
		x := si.centerX - rowWidth(ids)/2
		for _, id := range ids {
			ei := eps[id]
			ei.centerX = x + ei.w/2
			if north {
				ei.centerY = si.centerY - stageH/2 - sideGap - ei.h/2
			} else {
				ei.centerY = si.centerY + stageH/2 + sideGap + ei.h/2
			}
			x += ei.w + epStackGap
		}
	}
	stacked := make(map[string]int, 4) // east/west axial stacking per stage
	for _, sid := range order {
		si := byID[sid]
		placeRow(si, southRow[sid], false)
		placeRow(si, northRow[sid], true)
	}
	for _, id := range epOrder {
		ei := eps[id]
		si := byID[ei.stage]
		switch ei.side {
		case homeSideEast:
			k := ei.stage + "\x01east"
			ei.centerX = colX[si.col] + colW[si.col] + axialGap + ei.w/2
			ei.centerY = si.centerY + float64(stacked[k])*(ei.h+epStackGap)
			stacked[k]++
		case homeSideWest:
			k := ei.stage + "\x01west"
			ei.centerX = colX[si.col] - axialGap - ei.w/2
			ei.centerY = si.centerY + float64(stacked[k])*(ei.h+epStackGap)
			stacked[k]++
		}
	}

	// ---- lanes: how many each channel holds -------------------------------
	// Channel k runs between row k-1 and row k: channel 0 is above the
	// first row and channel nRows below the last. An edge that cannot run
	// along its row leaves through one channel and arrives through another;
	// where the two differ it changes over along the west margin.
	explicitAdjacent := make(map[[2]string]bool, 4)
	for _, e := range p.Edges {
		if !e.From.IsEndpoint() && !e.To.IsEndpoint() && e.From.Port == "" && e.To.Port == "" {
			a, b := byID[e.From.Stage], byID[e.To.Stage]
			if b.col == a.col+1 {
				explicitAdjacent[[2]string{e.From.Stage, e.To.Stage}] = true
			}
		}
	}
	implied := impliedSpineEdges(p.Root)
	laneCount := make([]int, nRows+1)
	countLanes := func(a, b *stageInfo, spine bool) {
		if spine && a.row == b.row {
			return
		}
		out, in := channelsOf(a, b)
		laneCount[out]++
		if in != out {
			laneCount[in]++
		}
	}
	for _, pr := range implied {
		if !explicitAdjacent[pr] {
			countLanes(byID[pr[0]], byID[pr[1]], true)
		}
	}
	for _, e := range p.Edges {
		if !e.From.IsEndpoint() && !e.To.IsEndpoint() {
			a, b := byID[e.From.Stage], byID[e.To.Stage]
			countLanes(a, b, b.col == a.col+1)
		}
	}

	// ---- rows → y ---------------------------------------------------------
	rowTop, rowBottom := make([]float64, nRows), make([]float64, nRows)
	for r := range rowTop {
		rowTop[r], rowBottom[r] = math.Inf(1), math.Inf(-1)
	}
	for _, id := range order {
		si := byID[id]
		rowTop[si.row] = math.Min(rowTop[si.row], si.centerY-stageH/2)
		rowBottom[si.row] = math.Max(rowBottom[si.row], si.centerY+stageH/2)
	}
	for _, id := range epOrder {
		ei := eps[id]
		r := byID[ei.stage].row
		rowTop[r] = math.Min(rowTop[r], ei.centerY-ei.h/2)
		rowBottom[r] = math.Max(rowBottom[r], ei.centerY+ei.h/2)
	}
	rowShift := make([]float64, nRows)
	for r := 1; r < nRows; r++ {
		rowShift[r] = rowBottom[r-1] + wrapSep*float64(laneCount[r]+1) - rowTop[r]
		rowTop[r] += rowShift[r]
		rowBottom[r] += rowShift[r]
	}
	for _, id := range order {
		byID[id].centerY += rowShift[byID[id].row]
	}
	for _, id := range epOrder {
		eps[id].centerY += rowShift[byID[eps[id].stage].row]
	}
	laneUsed := make([]int, nRows+1)
	nextLane := func(ch int) float64 {
		laneUsed[ch]++
		n := float64(laneUsed[ch])
		switch ch {
		case 0:
			return rowTop[0] - laneSep*n
		case nRows:
			return rowBottom[nRows-1] + laneSep*n
		}
		return rowBottom[ch-1] + wrapSep*n
	}

	// ---- pins -------------------------------------------------------------
	var pins []PortPin
	pinPos := make(map[string]Point, 8)
	pinKey := func(stage, port string) string { return stage + "\x00" + port }
	for _, id := range order {
		si := byID[id]
		left := si.centerX - si.w/2
		top := si.centerY - stageH/2
		bottom := si.centerY + stageH/2
		// A chevron's north and south edges are shorter than its box by
		// the notch and the point; its pins spread over what both edges
		// share.
		span := si.w
		if si.st.Shape == StageChevron {
			left += ChevronInset
			span -= 2 * ChevronInset
		}
		for i, po := range si.southPorts {
			px := left + span*float64(i+1)/float64(len(si.southPorts)+1)
			pt := Point{px, bottom}
			pins = append(pins, PortPin{Stage: id, Port: po.Name, Class: po.Class, Pos: pt})
			pinPos[pinKey(id, po.Name)] = pt
		}
		for i, po := range si.northPorts {
			px := left + span*float64(i+1)/float64(len(si.northPorts)+1)
			pt := Point{px, top}
			pins = append(pins, PortPin{Stage: id, Port: po.Name, Class: po.Class, Pos: pt})
			pinPos[pinKey(id, po.Name)] = pt
		}
	}

	// ---- edges ------------------------------------------------------------
	labelAt := func(pts []Point) *Point {
		best := 0.0
		var bp Point
		for i := 0; i+1 < len(pts); i++ {
			d := math.Hypot(pts[i+1].X-pts[i].X, pts[i+1].Y-pts[i].Y)
			if d > best {
				best = d
				bp = Point{(pts[i].X + pts[i+1].X) / 2, (pts[i].Y + pts[i+1].Y) / 2}
			}
		}
		if best <= 0 {
			return nil
		}
		return &bp
	}
	finish := func(e EdgeLayout) EdgeLayout {
		if e.Label != "" {
			e.LabelPos = labelAt(e.Points)
		}
		return e
	}
	// side is the point on a stage's east or west edge, off its centre line
	// by dy. A chevron's point is on its box only at the centre line, its
	// notch only at the corners.
	side := func(si *stageInfo, east bool, dy float64) Point {
		in := 0.0
		if si.st.Shape == StageChevron {
			in = ChevronInset * math.Abs(dy) / (stageH / 2)
			if !east {
				in = ChevronInset - in
			}
		}
		if east {
			return Point{si.centerX + si.w/2 - in, si.centerY + dy}
		}
		return Point{si.centerX - si.w/2 + in, si.centerY + dy}
	}
	// The west-margin tracks lie outside everything else, so their x is
	// known only once every other edge is routed.
	type marginRun struct{ edge, from int }
	var margins []marginRun
	var edges []EdgeLayout
	// addPrimary routes one stage-to-stage edge. spine edges stay on the
	// centre lines; skip and feedback edges leave and arrive a quarter of
	// the stage's height off it, on the side their lane is, so their arrow
	// heads and first runs do not lie on the spine's.
	addPrimary := func(e EdgeLayout, a, b *stageInfo, spine bool) {
		if spine && a.row == b.row {
			p0, p1 := side(a, true, 0), side(b, false, 0)
			if math.Abs(p0.Y-p1.Y) < 0.5 {
				e.Points = []Point{p0, p1}
			} else {
				gx := trackAfter(b.col - 1)
				e.Points = []Point{p0, {gx, p0.Y}, {gx, p1.Y}, p1}
			}
			edges = append(edges, finish(e))
			return
		}
		out, in := channelsOf(a, b)
		outY := nextLane(out)
		inY := outY
		if in != out {
			inY = nextLane(in)
		}
		dy0, dy1 := 0.0, 0.0
		outCol := a.col
		if spine {
			// The last stage of a short parallel branch runs on to the end
			// of its row before it turns.
			outCol = b.col - 1
		} else {
			dy0 = math.Copysign(stageH/4, outY-a.centerY)
			dy1 = math.Copysign(stageH/4, inY-b.centerY)
		}
		p0, p1 := side(a, true, dy0), side(b, false, dy1)
		g0, g1 := trackAfter(outCol), trackBefore(b.col)
		if in == out {
			e.Points = []Point{p0, {g0, p0.Y}, {g0, outY}, {g1, outY}, {g1, p1.Y}, p1}
		} else {
			e.Points = []Point{p0, {g0, p0.Y}, {g0, outY}, {0, outY}, {0, inY}, {g1, inY}, {g1, p1.Y}, p1}
			margins = append(margins, marginRun{edge: len(edges), from: 3})
		}
		edges = append(edges, e)
	}

	// Explicit forward-adjacent primary edges replace their implied spine
	// twin, so a consumer can label a pipe without drawing it twice.
	for _, pr := range implied {
		if explicitAdjacent[pr] {
			continue
		}
		addPrimary(EdgeLayout{
			From: Ref{Stage: pr[0]}, To: Ref{Stage: pr[1]}, Kind: EdgeSpine, Class: PortPrimary,
		}, byID[pr[0]], byID[pr[1]], true)
	}
	for _, e := range p.Edges {
		el := EdgeLayout{From: e.From, To: e.To, Label: e.Label, Kind: EdgeSpine, Class: PortPrimary, Volume: e.Volume}
		switch {
		case !e.From.IsEndpoint() && !e.To.IsEndpoint():
			// primary stage → stage (named ports were rejected by Validate)
			a, b := byID[e.From.Stage], byID[e.To.Stage]
			switch {
			case b.col == a.col+1:
			case b.col > a.col:
				el.Kind = EdgeSkip
			default:
				el.Kind, el.Dashed = EdgeFeedback, true
			}
			addPrimary(el, a, b, el.Kind == EdgeSpine)

		case e.To.IsEndpoint():
			ei := eps[e.To.Endpoint]
			if e.From.Port == "" { // axial sink: stage east → endpoint west
				el.Points = []Point{side(byID[e.From.Stage], true, 0), {ei.centerX - ei.w/2, ei.centerY}}
			} else {
				el.Kind, el.Class = EdgeSide, portClassOf(byID[e.From.Stage].st, e.From.Port)
				el.Points = sideRoute(pinPos[pinKey(e.From.Stage, e.From.Port)], ei, false)
			}
			edges = append(edges, finish(el))

		default: // e.From.IsEndpoint()
			ei := eps[e.From.Endpoint]
			if e.To.Port == "" { // axial source: endpoint east → stage west
				el.Points = []Point{{ei.centerX + ei.w/2, ei.centerY}, side(byID[e.To.Stage], false, 0)}
			} else {
				el.Kind, el.Class = EdgeSide, PortConfig
				el.Points = reversed(sideRoute(pinPos[pinKey(e.To.Stage, e.To.Port)], ei, true))
			}
			edges = append(edges, finish(el))
		}
	}
	if len(margins) > 0 {
		west := math.Inf(1)
		for _, id := range order {
			west = math.Min(west, byID[id].centerX-byID[id].w/2)
		}
		for _, id := range epOrder {
			west = math.Min(west, eps[id].centerX-eps[id].w/2)
		}
		for i := range colX {
			// The outermost track any edge took at the row's west end.
			west = math.Min(west, colX[i]-turnGap-trackSep*float64(max(trackCount[-1-i]-1, 0)))
		}
		for i, m := range margins {
			x := west - trackSep*float64(i+1)
			edges[m.edge].Points[m.from].X = x
			edges[m.edge].Points[m.from+1].X = x
		}
	}
	for i := range edges {
		edges[i] = finish(edges[i])
	}

	// ---- assemble + normalise to a non-negative origin --------------------
	lay := &Layout{Pins: pins, Edges: edges, FontSize: fontSize}
	for _, id := range order {
		si := byID[id]
		lay.Nodes = append(lay.Nodes, NodeLayout{
			ID: id, Label: labelOr(si.st.Label, id), Kind: NodeStage, Shape: si.st.Shape,
			Center: Point{si.centerX, si.centerY}, W: si.w, H: stageH,
		})
	}
	for _, id := range epOrder {
		ei := eps[id]
		lay.Nodes = append(lay.Nodes, NodeLayout{
			ID: id, Label: labelOr(ei.ep.Label, id), Sublabel: ei.ep.Sublabel,
			Kind: NodeEndpoint, EKind: ei.ep.Kind,
			Center: Point{ei.centerX, ei.centerY}, W: ei.w, H: ei.h,
		})
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	visit := func(x, y float64) {
		minX = math.Min(minX, x)
		minY = math.Min(minY, y)
		maxX = math.Max(maxX, x)
		maxY = math.Max(maxY, y)
	}
	for _, n := range lay.Nodes {
		visit(n.Center.X-n.W/2, n.Center.Y-n.H/2)
		visit(n.Center.X+n.W/2, n.Center.Y+n.H/2)
	}
	for _, e := range lay.Edges {
		for _, pt := range e.Points {
			visit(pt.X, pt.Y)
		}
	}
	dx, dy := margin-minX, margin-minY
	for i := range lay.Nodes {
		lay.Nodes[i].Center.X += dx
		lay.Nodes[i].Center.Y += dy
	}
	for i := range lay.Pins {
		lay.Pins[i].Pos.X += dx
		lay.Pins[i].Pos.Y += dy
	}
	for i := range lay.Edges {
		for j := range lay.Edges[i].Points {
			lay.Edges[i].Points[j].X += dx
			lay.Edges[i].Points[j].Y += dy
		}
		if lp := lay.Edges[i].LabelPos; lp != nil {
			lp.X += dx
			lp.Y += dy
		}
	}
	lay.Width = maxX - minX + 2*margin
	lay.Height = maxY - minY + 2*margin
	return lay, nil
}

// outermostSeries is the spine's top level: the elements of the root series,
// with a series directly inside a series opened. Rows break between them.
func outermostSeries(el Element) (units []Element) {
	g, ok := el.(Group)
	if !ok || g.Par {
		return []Element{el}
	}
	for _, ch := range g.Children {
		units = append(units, outermostSeries(ch)...)
	}
	return
}

// channelsOf is the channel an edge leaves a's row through and the one it
// reaches b's row through. Forward along a row it runs above, backward
// below; between rows it takes the side of each row that faces the other.
func channelsOf(a, b *stageInfo) (out, in int) {
	switch {
	case a.row < b.row:
		return a.row + 1, b.row
	case a.row > b.row:
		return a.row, b.row + 1
	case b.col > a.col:
		return a.row, a.row
	}
	return a.row + 1, a.row + 1
}

// sideRoute routes from a stage-border pin to an endpoint on the stage's
// south shelf (north == false, the pin sits above the endpoint) or north
// shelf (north == true, the pin sits below it). When the pin's x falls
// within the endpoint's horizontal span the edge drops straight into the
// near edge; otherwise it elbows at the endpoint's centre line and enters
// the side facing the pin.
func sideRoute(pin Point, ei *epInfo, north bool) []Point {
	left, right := ei.centerX-ei.w/2, ei.centerX+ei.w/2
	nearY := ei.centerY + ei.h/2
	if !north {
		nearY = ei.centerY - ei.h/2
	}
	if pin.X > left+2 && pin.X < right-2 {
		return []Point{pin, {pin.X, nearY}}
	}
	if pin.X >= right-2 {
		return []Point{pin, {pin.X, ei.centerY}, {right, ei.centerY}}
	}
	return []Point{pin, {pin.X, ei.centerY}, {left, ei.centerY}}
}

func reversed(pts []Point) []Point {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
	return pts
}
