package waveform

import (
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/math/numerical/timeticks"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// The names of regions and markers stand in rows of their own over the
// waveform, one for the markers and one for the regions, each only while a
// layer has a name to show. A name is not printed over the samples, and one
// that does not fit is in the tooltip of its span.

const (
	regionKeys = "waveform-regions"
	markerKeys = "waveform-markers"

	// A name shorter than minElidedPx says nothing cut; it is left out.
	minElidedPx float32 = 26
	// Regions narrower than this have no edges drawn, which would be all
	// there is of them.
	minEdgedPx float32 = 3
	// markerHitPx is half the width a marker answers over in its name row.
	markerHitPx float32 = 5
)

// span is what one or more annotations cover on the canvas: the layer index
// of the first, how many are drawn as one, and the x range.
type span struct {
	x0, x1 float32
	index  int
	count  int
	label  string
	col    color.Color
}

// tag is a name placed in its row.
type tag struct {
	x    float32
	text string
}

// placeTags sets the spans' names into one row, left to right. A name starts
// at its span and may run on until the next span with another name, so it
// never stands over something it does not name; neighbours of one name share
// it. One too long for its room is cut with an ellipsis, or left out.
func placeTags(spans []span, w float32, f textmetrics.Font, out []tag) (tags []tag) {
	tags = out[:0]
	end := -labelPadPx // of the last name set
	for i := 0; i < len(spans); {
		// The run of neighbours with this name, and where the next begins.
		j := i + 1
		for j < len(spans) && spans[j].label == spans[i].label {
			j++
		}
		limit := w
		if j < len(spans) {
			limit = min(limit, spans[j].x0)
		}
		for ; i < j; i++ {
			x := max(spans[i].x0, 0) + labelPadPx
			if spans[i].label == "" || x < end+labelPadPx {
				continue
			}
			avail := limit - x - labelPadPx
			text := spans[i].label
			tw := textmetrics.Width(text, f)
			if tw > avail {
				if avail < minElidedPx {
					continue
				}
				if text = textmetrics.Elide(text, avail, f); text == "" {
					continue
				}
				tw = textmetrics.Width(text, f)
			}
			tags = append(tags, tag{x: x, text: text})
			end = x + tw
		}
	}
	return tags
}

func (inst *Player) tagFont() textmetrics.Font {
	return textmetrics.Proportional(inst.vis.HoverFontSize)
}

func (inst *Player) tagRowHeight() float32 { return inst.vis.HoverFontSize + 5 }

// tagRowsHeight is the room the name rows take over the channel bands.
func (inst *Player) tagRowsHeight() (h float32) {
	if inst.namedMarkers {
		h += inst.tagRowHeight()
	}
	if inst.namedRegions {
		h += inst.tagRowHeight()
	}
	return h
}

// refreshLayerFacts recomputes what is asked of the whole of a layer — the
// longest region, whether anything has a name — when the host's slice
// changed identity or length, or an edit just ended.
func (inst *Player) refreshLayerFacts() {
	var rs []Region
	var ms []Marker
	if inst.layers != nil {
		rs, ms = inst.layers.Regions, inst.layers.Markers
	}
	var rp *Region
	if len(rs) > 0 {
		rp = &rs[0]
	}
	if inst.regionsPtr != rp || inst.regionsLen != len(rs) {
		inst.regionsPtr, inst.regionsLen = rp, len(rs)
		inst.maxRegionLen = maxRegionLen(rs)
		inst.namedRegions = false
		for i := range rs {
			if rs[i].Label != "" {
				inst.namedRegions = true
				break
			}
		}
	}
	var mp *Marker
	if len(ms) > 0 {
		mp = &ms[0]
	}
	if inst.markersPtr != mp || inst.markersLen != len(ms) {
		inst.markersPtr, inst.markersLen = mp, len(ms)
		inst.namedMarkers = false
		for i := range ms {
			if ms[i].Label != "" {
				inst.namedMarkers = true
				break
			}
		}
	}
}

// layoutSpans collects the visible regions and markers. Neighbouring regions
// of one name and colour that are less than a pixel wide and apart are drawn
// as one: a day of detections in a thousand pixels is a few hundred
// rectangles.
func (inst *Player) layoutSpans(w float32) {
	inst.regionSpans, inst.markerSpans = inst.regionSpans[:0], inst.markerSpans[:0]
	if inst.layers == nil {
		return
	}
	view := inst.view
	from := int64(math.Floor(view.FromFrame))
	to := int64(math.Ceil(view.ToFrame(w)))
	lo, hi := visibleRegions(inst.layers.Regions, inst.maxRegionLen, from, to)
	for i := lo; i < hi; i++ {
		r := inst.layers.Regions[i]
		rf, rt := inst.regionBounds(i, r)
		if rt <= from || rf >= to {
			continue
		}
		s := span{
			x0: max(view.FrameToX(float64(rf)), -1), x1: min(view.FrameToX(float64(rt)), w+1),
			index: i, count: 1, label: r.Label, col: r.Color,
		}
		if s.col.Literal() == 0 {
			s.col = inst.vis.Region
		}
		if n := len(inst.regionSpans); n > 0 && s.x1-s.x0 < 1 {
			p := &inst.regionSpans[n-1]
			if s.x0-p.x1 < 1 && s.label == p.label && s.col.Literal() == p.col.Literal() && (p.count > 1 || p.x1-p.x0 < 1) {
				p.x1 = max(p.x1, s.x1)
				p.count++
				continue
			}
		}
		inst.regionSpans = append(inst.regionSpans, s)
	}
	lo, hi = visibleMarkers(inst.layers.Markers, from, to)
	for i := lo; i < hi; i++ {
		m := inst.layers.Markers[i]
		x := view.FrameToX(float64(m.Frame))
		s := span{x0: x, x1: x, index: i, count: 1, label: m.Label, col: m.Color}
		if s.col.Literal() == 0 {
			s.col = inst.vis.Marker
		}
		inst.markerSpans = append(inst.markerSpans, s)
	}
}

// paintRegionFills tints the regions, under the waveform, so the samples keep
// their own colours. In the name row the tint is stronger: it is the handle
// the name stands on.
func (inst *Player) paintRegionFills(top, bottom float32) {
	rowTop := top
	if inst.namedRegions {
		rowTop -= inst.tagRowHeight()
	}
	for _, s := range inst.regionSpans {
		alpha := regionFillAlpha
		if inst.regionIsHot(s) {
			alpha = regionHoverAlpha
		}
		c.PaintRectFilled(s.x0, top, s.x1, bottom, 0, withAlpha(s.col, alpha)).Send()
		if inst.namedRegions {
			c.PaintRectFilled(s.x0, rowTop, s.x1, top, 0, withAlpha(s.col, regionHoverAlpha)).Send()
		}
	}
}

func (inst *Player) regionIsHot(s span) (yes bool) {
	in := func(i int) bool { return i >= s.index && i < s.index+s.count }
	return inst.hoverRegion >= 0 && in(inst.hoverRegion) || inst.edit.active && in(inst.edit.index)
}

// paintAnnotations draws what lies over the waveform: the regions' edges, the
// markers' lines, and the names in their rows.
func (inst *Player) paintAnnotations(w, top, bottom float32) {
	rowH := inst.tagRowHeight()
	regionTop := top
	if inst.namedRegions {
		regionTop -= rowH
	}
	for _, s := range inst.regionSpans {
		if s.count > 1 || s.x1-s.x0 < minEdgedPx {
			continue
		}
		stroke := styletokens.StrokeHair
		if inst.layers.Regions[s.index].Editable {
			stroke = styletokens.StrokeRegular
		}
		c.PaintLine(s.x0, regionTop, s.x0, bottom, s.col, stroke).Send()
		c.PaintLine(s.x1, regionTop, s.x1, bottom, s.col, stroke).Send()
	}
	for _, s := range inst.markerSpans {
		c.PaintDashedLine(s.x0, 0, s.x0, bottom, 4, 3, s.col, styletokens.StrokeRegular).Send()
	}
	if inst.namedRegions {
		inst.paintTags(inst.regionSpans, w, regionTop)
	}
	if inst.namedMarkers {
		inst.paintTags(inst.markerSpans, w, 0)
	}
}

func (inst *Player) paintTags(spans []span, w, rowTop float32) {
	inst.tags = placeTags(spans, w, inst.tagFont(), inst.tags)
	y := rowTop + inst.tagRowHeight()/2
	for _, t := range inst.tags {
		c.PaintText(t.x, y, 0, 1, t.text, inst.vis.HoverFontSize, inst.vis.LabelText).Send()
	}
}

// emitHits names the regions and markers for a pointer and a screen reader.
// They answer in their name rows only: over the waveform a tooltip would
// cover the samples the pointer is there for, and the hover readout says the
// same.
func (inst *Player) emitHits(top float32) {
	rowH := inst.tagRowHeight()
	if inst.namedRegions {
		for range c.IdScope(inst.ids.PrepareStr(regionKeys)) {
			for _, s := range inst.regionSpans {
				if s.label == "" {
					continue
				}
				tip := strconv.Itoa(s.count) + " regions, too narrow to tell apart; zoom in to see each"
				if s.count == 1 {
					tip = inst.formatSpan(inst.regionBounds(s.index, inst.layers.Regions[s.index]))
				}
				c.PaintHitRect(inst.ids.PrepareSeq(uint64(s.index)), s.x0, top-rowH, max(s.x1, s.x0+2), top).
					Label(s.label).Tooltip(tip).Send()
			}
		}
	}
	if inst.namedMarkers {
		for range c.IdScope(inst.ids.PrepareStr(markerKeys)) {
			for _, s := range inst.markerSpans {
				if s.label == "" {
					continue
				}
				c.PaintHitRect(inst.ids.PrepareSeq(uint64(s.index)), s.x0-markerHitPx, 0, s.x0+markerHitPx, rowH).
					Label(s.label).Tooltip(inst.formatFrame(inst.layers.Markers[s.index].Frame, inst.readoutStep())).Send()
			}
		}
	}
}

func (inst *Player) formatSpan(from, to int64) (s string) {
	step := inst.readoutStep()
	return inst.formatFrame(from, step) + " – " + inst.formatFrame(to, step)
}

// hoverText is the readout beside the pointer: the time, and the names of
// what is under it; during an edit the bounds the region will have.
func (inst *Player) hoverText() (s string) {
	if inst.edit.active {
		return inst.formatSpan(inst.edit.from, inst.edit.to)
	}
	s = inst.formatFrame(inst.hoverFrame, inst.hoverStep())
	if inst.layers == nil {
		return s
	}
	if i := inst.hoverMarker; i >= 0 && i < len(inst.layers.Markers) && inst.layers.Markers[i].Label != "" {
		s += " · " + inst.layers.Markers[i].Label
	}
	if i := inst.hoverRegion; i >= 0 && i < len(inst.layers.Regions) && inst.layers.Regions[i].Label != "" {
		s += " · " + inst.layers.Regions[i].Label
	}
	return s
}

// hoverStep is readoutStep, but no finer than a second where a pixel is one:
// a pointer cannot mean a millisecond there.
func (inst *Player) hoverStep() (step time.Duration) {
	tb := inst.tr.TimeBase()
	if tb.Format.SampleRate != 0 && inst.view.FramesPerPx >= float64(tb.Format.SampleRate) {
		return time.Second
	}
	return inst.readoutStep()
}

// curveValueAt is the curve's value at frame: that of the last point at or
// before it.
func curveValueAt(cv Curve, frame int64) (v float32, ok bool) {
	i := sort.Search(len(cv.Frames), func(i int) bool { return cv.Frames[i] > frame }) - 1
	if i < 0 || i >= len(cv.Values) {
		return 0, false
	}
	return cv.Values[i], true
}

// paintChip draws a line of text on the waveform's own ground, so it reads
// over whatever it is drawn on. ax is 0 for text starting at x, 2 for text
// ending there; y is the top.
func (inst *Player) paintChip(x, y float32, ax uint8, text string, col color.Color) {
	tw := textmetrics.Width(text, inst.tagFont())
	x0 := x
	if ax == 2 {
		x0 = x - tw
	}
	h := inst.tagRowHeight()
	c.PaintRectFilled(x0-labelPadPx, y, x0+tw+labelPadPx, y+h, 3, withAlpha(inst.vis.Background, chipAlpha)).Send()
	c.PaintText(x0, y+h/2, 0, 1, text, inst.vis.HoverFontSize, col).Send()
}

const chipAlpha uint8 = 0xe0

// clockText is the position over the length, in whole seconds: the hover
// readout and the ruler are there for finer ones.
func (inst *Player) clockText() (s string) {
	tb, length := inst.tr.TimeBase(), inst.tr.Duration()
	s = inst.formatFrame(inst.Position(), time.Second) + " / "
	if inst.isAbsolute() {
		return s + timeticks.FormatClock(tb.Epoch.Add(length), time.Second)
	}
	return s + timeticks.FormatOffset(length, time.Second)
}
