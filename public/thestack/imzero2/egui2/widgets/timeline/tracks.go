package timeline

import (
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
)

// barTrack is where in its lane's height a bar stands: track index of count.
// The zero value is a bar that overlaps none of its lane and has all of it.
type barTrack struct {
	index, count uint8
}

// minTrackPx is the least height an overlapped bar keeps; intervals past the
// tracks that leaves share the last one.
const minTrackPx float32 = 5

// overlapTracks spreads the overlapping intervals of one lane over tracks, so
// each is seen: a lane pinned by LaneHint may hold intervals that run at the
// same time, and drawn over each other they read as one long bar. Each run of
// intervals that overlap one another shares the height evenly, and an interval
// that overlaps none keeps the whole of it. items are sorted by their start,
// as PackLanes leaves them. tracks is empty when nothing overlaps.
func overlapTracks(items []*layout.IntervalEvent, laneHeight float32, tracks []barTrack) (out []barTrack) {
	out = tracks[:0]
	limit := min(max(int(laneHeight/minTrackPx), 1), 255)
	var ends []int64
	for first := 0; first < len(items); {
		runEnd := items[first].ToMS
		last := first + 1
		for last < len(items) && items[last].FromMS < runEnd {
			runEnd = max(runEnd, items[last].ToMS)
			last++
		}
		if last-first == 1 {
			if len(out) > 0 {
				out = append(out, barTrack{})
			}
			first = last
			continue
		}
		for len(out) < first {
			out = append(out, barTrack{})
		}
		ends = ends[:0]
		for _, ev := range items[first:last] {
			at := 0
			for at < len(ends) && ends[at] > ev.FromMS {
				at++
			}
			if at == len(ends) {
				if at < limit {
					ends = append(ends, ev.ToMS)
				} else {
					at = limit - 1
				}
			}
			ends[at] = max(ends[at], ev.ToMS)
			out = append(out, barTrack{index: uint8(at)})
		}
		for i := first; i < last; i++ {
			out[i].count = uint8(len(ends))
		}
		first = last
	}
	return
}

// packTracks computes the tracks of every lane, reusing last frame's slices.
func (inst *Timeline) packTracks() {
	n := len(inst.laneAssn.Lanes)
	for len(inst.tracks) < n {
		inst.tracks = append(inst.tracks, nil)
	}
	inst.tracks = inst.tracks[:n]
	for i := range inst.laneAssn.Lanes {
		inst.tracks[i] = overlapTracks(inst.laneAssn.Lanes[i].Items, inst.visuals.LaneHeight, inst.tracks[i])
	}
}

// barY is the vertical extent of a lane's item-th bar.
func (inst *Timeline) barY(vl verticalLayout, laneIdx, item int) (y0, y1 float32) {
	y0 = vl.laneBaseY + float32(laneIdx)*(inst.visuals.LaneHeight+inst.visuals.LaneGap)
	y1 = y0 + inst.visuals.LaneHeight
	if laneIdx >= len(inst.tracks) || item >= len(inst.tracks[laneIdx]) {
		return
	}
	t := inst.tracks[laneIdx][item]
	if t.count < 2 {
		return
	}
	h := inst.visuals.LaneHeight / float32(t.count)
	y0 += float32(t.index) * h
	y1 = y0 + h
	if t.index+1 < t.count {
		y1-- // a hairline of background between two tracks
	}
	return
}
