package timeline

import (
	"slices"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
)

const keysKey = "keys"

// keyMask is the keys the canvas takes while it has the focus (ADR-0177): the
// ones that walk the selection, and Escape while there is one to drop.
// Nothing to walk over takes none, and the canvas is then no Tab stop.
func (inst *Timeline) keyMask() (mask keycodes.Mask) {
	if !inst.interactionEnabled || len(inst.intervals) == 0 && len(inst.annotations) == 0 {
		return
	}
	mask = keycodes.MaskOf(keycodes.ArrowLeft, keycodes.ArrowRight, keycodes.Home, keycodes.End)
	if len(inst.intervals) > 0 {
		mask |= keycodes.MaskOf(keycodes.ArrowUp, keycodes.ArrowDown)
	}
	if inst.selection.Kind != SelectionNone {
		mask |= keycodes.MaskOf(keycodes.Escape)
	}
	return
}

// keyed runs body in the frame that captures the canvas's keys.
func (inst *Timeline) keyed(body func()) {
	inst.keyFrameID = 0
	mask := inst.keyMask()
	if mask == 0 {
		body()
		return
	}
	kf := c.Frame(inst.ids.PrepareStr(keysKey)).CaptureKeys(uint64(mask))
	inst.keyFrameID = kf.Id()
	for range kf.KeepIter() {
		body()
	}
}

func (inst *Timeline) focusKeys() {
	if inst.keyFrameID != 0 {
		c.RequestFocus(inst.keyFrameID)
	}
}

func (inst *Timeline) handleKeys(stateMgr *c.StateManager) {
	if inst.keyFrameID == 0 {
		return
	}
	for _, k := range stateMgr.GetCapturedKeys(widgethandle.Make(inst.keyFrameID)) {
		inst.stepSelection(k.Code)
	}
}

// stepSelection moves the selection one mark: Left and Right along the lane,
// Up and Down to the interval nearest in time on the next lane, Home and End
// to the lane's ends. A timeline without intervals steps over its annotations.
// With nothing selected any of them takes the first mark in view. The view
// follows a mark outside it.
func (inst *Timeline) stepSelection(key keycodes.Code) {
	if key == keycodes.Escape {
		if inst.selection.Kind != SelectionNone {
			inst.selection = SelectionInfo{}
			inst.fireSelectionListener()
		}
		return
	}
	if len(inst.laneAssn.Lanes) == 0 {
		if a := inst.annotationAfter(key); a != nil && (inst.selection.Kind != SelectionAnnotation || inst.selection.Annotation != a) {
			inst.selection = SelectionInfo{Kind: SelectionAnnotation, Annotation: a}
			inst.reveal(a.TMS, a.TMS)
			inst.fireSelectionListener()
		}
		return
	}
	if ev := inst.intervalAfter(key); ev != nil {
		inst.keyAt = ev
		if inst.selection.Kind != SelectionInterval || inst.selection.Interval != ev {
			inst.selection = SelectionInfo{Kind: SelectionInterval, Interval: ev}
			inst.reveal(ev.FromMS, ev.ToMS)
			inst.fireSelectionListener()
		}
	}
}

// walkFrom is the interval the arrows count from: the selected one, or the one
// they went to last where the host has dropped the selection since.
func (inst *Timeline) walkFrom() (lane, item int, ok bool) {
	at := inst.keyAt
	switch inst.selection.Kind {
	case SelectionInterval:
		at = inst.selection.Interval
	case SelectionNone:
	default:
		at = nil
	}
	if at == nil {
		return
	}
	l, found := inst.laneAssn.LaneOf(at)
	if !found {
		return
	}
	item = slices.Index(inst.laneAssn.Lanes[l].Items, at)
	return int(l), item, item >= 0
}

func (inst *Timeline) intervalAfter(key keycodes.Code) (ev *layout.IntervalEvent) {
	lanes := inst.laneAssn.Lanes
	lane, item, ok := inst.walkFrom()
	if !ok {
		from, to := 0, len(lanes)
		if inst.selection.Kind == SelectionLane {
			if l, found := inst.resolveLane(inst.selLane); found {
				from, to = int(l), int(l)+1
			}
		}
		for _, l := range lanes[from:to] {
			for _, x := range l.Items {
				if x.ToMS >= inst.lastViewMinMS && x.FromMS <= inst.lastViewMaxMS && (ev == nil || x.FromMS < ev.FromMS) {
					ev = x
				}
			}
		}
		return
	}
	items := lanes[lane].Items
	switch key {
	case keycodes.ArrowLeft:
		return items[max(item-1, 0)]
	case keycodes.ArrowRight:
		return items[min(item+1, len(items)-1)]
	case keycodes.Home:
		return items[0]
	case keycodes.End:
		return items[len(items)-1]
	}
	dir := 1
	if key == keycodes.ArrowUp {
		dir = -1
	}
	if lane += dir; lane < 0 || lane >= len(lanes) {
		return items[item]
	}
	at := middle(items[item])
	for _, x := range lanes[lane].Items {
		if ev == nil || absInt64(middle(x)-at) < absInt64(middle(ev)-at) {
			ev = x
		}
	}
	return
}

func middle(ev *layout.IntervalEvent) (ms int64) { return ev.FromMS + (ev.ToMS-ev.FromMS)/2 }

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// annotationAfter is the annotation a key leads to, in order of time.
func (inst *Timeline) annotationAfter(key keycodes.Code) (a *layout.Annotation) {
	order := make([]*layout.Annotation, 0, len(inst.annotations))
	for _, x := range inst.annotations {
		if x != nil {
			order = append(order, x)
		}
	}
	if len(order) == 0 {
		return
	}
	slices.SortStableFunc(order, func(p, q *layout.Annotation) int {
		switch {
		case p.TMS < q.TMS:
			return -1
		case p.TMS > q.TMS:
			return 1
		}
		return 0
	})
	at := -1
	if inst.selection.Kind == SelectionAnnotation {
		at = slices.Index(order, inst.selection.Annotation)
	}
	last := len(order) - 1
	switch {
	case key == keycodes.Home:
		at = 0
	case key == keycodes.End:
		at = last
	case at < 0:
		at = max(slices.IndexFunc(order, func(x *layout.Annotation) bool { return x.TMS >= inst.lastViewMinMS }), 0)
	case key == keycodes.ArrowLeft:
		at = max(at-1, 0)
	case key == keycodes.ArrowRight:
		at = min(at+1, last)
	}
	return order[at]
}

// reveal moves a view the person can move so that a span outside it stands in
// the middle; the zoom is kept.
func (inst *Timeline) reveal(from, to int64) {
	if inst.lockedView {
		return
	}
	v0, v1 := inst.computeViewRange()
	if to >= v0 && from <= v1 || !inst.pinToCurrentView() {
		return
	}
	span := v1 - v0
	inst.viewMinMS = from + (to-from)/2 - span/2
	inst.viewMaxMS = inst.viewMinMS + span
	inst.moved = true
}
