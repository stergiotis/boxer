package timeline

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
)

type hitKindE uint8

const (
	hitKindNone hitKindE = iota
	hitKindAnnotation
	hitKindInterval
	hitKindBucket
	hitKindLane
)

// hit is what lies under a point of the canvas. Click, tooltip and hover
// outline all ask hitAt, so they agree.
type hit struct {
	kind       hitKindE
	annotation *layout.Annotation
	interval   *layout.IntervalEvent
	bucket     layout.Bucket
	scaleMS    int64
	lane       int32
}

// annotationDashHitPx is how near its dash an annotation wins over what the
// dash crosses. The wider annotationHitCorridorPx holds where nothing else is
// under the pointer; were it to win over the bars, every dash would make a
// stretch of 26 points in which no bar could be pointed at.
const annotationDashHitPx float32 = 3

// hitAt finds what is under (x, y): a flag, then a dash, a bar or a rug bucket
// the pointer is on, then the neighbourhood of a dash, then the bare lane row.
// Left of the axis are the lane names, which stand for their rows.
func (inst *Timeline) hitAt(tm layout.TickMap, fl flagLayout, vl verticalLayout, x, y float32) (h hit) {
	if x >= vl.axisStartPx {
		a := inst.flagAt(fl, x, y)
		if a == nil {
			a = dashNear(fl, x, annotationDashHitPx)
		}
		if a != nil {
			return hit{kind: hitKindAnnotation, annotation: a}
		}
		if ev, _ := inst.hitTestInterval(tm, vl, x, y); ev != nil {
			return hit{kind: hitKindInterval, interval: ev}
		}
		if inst.rugReserved() && y >= vl.rugTopY && y <= vl.rugTopY+inst.visuals.RugStripH {
			if b, scale, ok := inst.hitTestRugBucket(tm, x); ok {
				return hit{kind: hitKindBucket, bucket: b, scaleMS: scale}
			}
		}
		if a = dashNear(fl, x, annotationHitCorridorPx); a != nil {
			return hit{kind: hitKindAnnotation, annotation: a}
		}
	}
	if idx, ok := inst.hitTestLane(vl, y); ok {
		return hit{kind: hitKindLane, lane: idx}
	}
	return
}

// maxNamedMarks caps the bars and flags that get an accessibility node and a
// tooltip of their own each frame. Past it the one under the pointer still has
// both.
const maxNamedMarks = 200

// declareRegions gives the marks their names and tooltips (hit regions,
// ADR-0149). hovering says h is what the pointer was over last frame.
//
// Of the regions under the pointer the host takes the last, so they run from
// the ground up: band, rug, lane names, bars, flags, and last the mark hitAt
// chose where no region of its own stands for it.
func (inst *Timeline) declareRegions(tm layout.TickMap, fl flagLayout, vl verticalLayout, h hit, hovering bool, hoverX float32) {
	ids := inst.ids
	left := maxNamedMarks
	if hovering && (h.kind == hitKindNone || h.kind == hitKindLane) && hoverX >= vl.axisStartPx {
		if band, ok := inst.hitTestBackgroundBand(tm, hoverX); ok && band.Label != "" {
			if x0, x1, ok := vl.clipToAxis(float32(tm.MapMSToX(band.FromMS)), float32(tm.MapMSToX(band.ToMS))); ok {
				t := inst.bandText(band)
				c.PaintHitRect(ids.PrepareStr("band"), x0, vl.topReserved, x1, vl.axisBaselineY).Label(t.name).Tooltip(t.tip).Send()
			}
		}
	}
	if hovering && h.kind == hitKindBucket {
		x0 := float32(tm.MapMSToX(h.bucket.StartMS))
		x1 := max(float32(tm.MapMSToX(h.bucket.StartMS+h.scaleMS)), x0+1)
		t := inst.bucketText(h.bucket, h.scaleMS)
		c.PaintHitRect(ids.PrepareStr("bucket"), x0-1, vl.rugTopY, x1+1, vl.rugTopY+inst.visuals.RugStripH).Label(t.name).Tooltip(t.tip).Send()
	}
	pitch := inst.visuals.LaneHeight + inst.visuals.LaneGap
	named := false
	if vl.axisStartPx > 0 {
		for range c.IdScope(ids.PrepareStr("lane-names")) {
			for i := range inst.laneAssn.Lanes {
				if i >= maxNamedMarks {
					break
				}
				lane := &inst.laneAssn.Lanes[i]
				if lane.Hint == "" {
					continue
				}
				t := laneText(lane)
				y := vl.laneBaseY + float32(i)*pitch
				c.PaintHitRect(ids.PrepareSeq(uint64(i)), 0, y, vl.axisStartPx, y+inst.visuals.LaneHeight).Label(t.name).Tooltip(t.tip).Send()
			}
		}
	}
	for range c.IdScope(ids.PrepareStr("bars")) {
	lanes:
		for laneIdx := range inst.laneAssn.Lanes {
			for i, ev := range inst.laneAssn.Lanes[laneIdx].Items {
				x0, x1, ok := inst.barExtent(tm, vl, ev)
				if !ok {
					continue
				}
				if left == 0 {
					break lanes
				}
				left--
				if h.kind == hitKindInterval && h.interval == ev {
					// A thin bar is hit from beside it, too.
					named = true
					x0, x1 = min(x0, hoverX-1), max(x1, hoverX+1)
				}
				y0, y1 := inst.barY(vl, laneIdx, i)
				t := inst.intervalWords.get(ev, inst.intervalText)
				c.PaintHitRect(ids.PrepareSeq(uint64(laneIdx)<<32|uint64(i)), x0, y0, x1, y1).Label(t.name).Tooltip(t.tip).Send()
			}
		}
	}
	halfW := inst.visuals.AnnotationFlagW / 2
	for range c.IdScope(ids.PrepareStr("flags")) {
		for i, a := range fl.anns {
			if left == 0 {
				break
			}
			left--
			y0, y1 := inst.flagRowY(fl.rows[i])
			x0, x1 := fl.extent(i, halfW)
			t := inst.annotationWords.get(a, inst.annotationText)
			c.PaintHitRect(ids.PrepareSeq(uint64(i)), x0, y0, x1, y1).Label(t.name).Tooltip(t.tip).Send()
		}
	}
	if !hovering {
		return
	}
	switch {
	case h.kind == hitKindAnnotation:
		t := inst.annotationWords.get(h.annotation, inst.annotationText)
		c.PaintHitRect(ids.PrepareStr("dash"), hoverX-annotationDashHitPx, vl.topReserved, hoverX+annotationDashHitPx, vl.axisBaselineY).
			Label(t.name).Tooltip(t.tip).Send()
	case h.kind == hitKindInterval && !named:
		if x0, x1, ok := inst.barExtent(tm, vl, h.interval); ok {
			t := inst.intervalWords.get(h.interval, inst.intervalText)
			c.PaintHitRect(ids.PrepareStr("bar"), x0, vl.laneBaseY, x1, vl.laneBaseY+vl.laneAreaH).Label(t.name).Tooltip(t.tip).Send()
		}
	}
}
