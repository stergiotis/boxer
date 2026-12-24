package layout

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Bucket is one cell of the LOD index: a half-open [StartMS, StartMS+ScaleMS)
// bin containing aggregated counts and intensity sum for any PointEvent
// whose TMS falls inside it.
type Bucket struct {
	StartMS      int64
	Count        int32
	SumIntensity float32
}

// LODIndex holds pre-aggregated point-event bins at multiple time scales.
//
// Built once per data change (BuildLODIndex), queried per frame
// (BucketsForRange). The caller chooses which scales to pre-aggregate;
// the typical ladder for a log-style timeline is roughly
// [1ms, 10ms, 100ms, 1s, 10s, 1m, 10m, 1h, 1d, 1w] but any ascending
// sequence works.
//
// Construction cost is O(N × S) where N is event count and S is scale
// count; query cost is O(visible-buckets-at-chosen-scale), and never more
// than the index holds at that scale, sorted. For 100k
// events across ~6 scales the build is ~600k map ops — fine for a
// one-time pass off the render path.
//
// Read-only after construction; concurrent reads are safe. Use the
// constructor BuildLODIndex; the zero value is not useful.
type LODIndex struct {
	scales  []int64
	bins    []map[int64]*Bucket
	nEvents int32
}

// BuildLODIndex aggregates events into bins at each provided scale.
//
// scales is interpreted as time-per-bucket and MUST be strictly ascending;
// a non-ascending pair panics with a clear message — silent auto-bump (the
// previous behaviour) papered over caller bugs that produced subtly-wrong
// LOD choices later. Sub-millisecond scales are clamped to 1 ms (the wire
// precision), and a scale that lands on the same bin width as the one
// before it at that precision is dropped, so the index may hold fewer
// scales than were passed.
//
// Negative TMS values (pre-1970 events) bin correctly via floor-division.
//
// An empty scales slice produces an index whose queries always return
// empty bucket lists; use this as a "no LOD" sentinel.
func BuildLODIndex(events []PointEvent, scales []time.Duration) (idx *LODIndex) {
	return BuildLODIndexUnit(events, scales, time.Millisecond)
}

// BuildLODIndexUnit is [BuildLODIndex] for an axis whose values count unit
// rather than milliseconds (an offset axis, ADR-0043 update 2026-08-28): the
// scales are converted to counts of unit, and rungs finer than unit
// collapse as they do below 1 ms in [BuildLODIndex].
func BuildLODIndexUnit(events []PointEvent, scales []time.Duration, unit time.Duration) (idx *LODIndex) {
	idx = &LODIndex{}
	if len(scales) == 0 {
		return
	}
	if unit <= 0 {
		unit = time.Millisecond
	}
	idx.scales = make([]int64, 0, len(scales))
	for i, s := range scales {
		if i > 0 && s <= scales[i-1] {
			panic(fmt.Sprintf("layout: BuildLODIndex requires strictly ascending scales; scales[%d]=%v <= scales[%d]=%v",
				i, s, i-1, scales[i-1]))
		}
		ms := int64(s / unit)
		if ms <= 0 {
			ms = 1
		}
		if n := len(idx.scales); n > 0 && ms <= idx.scales[n-1] {
			// finer than the axis unit resolves: the rung collapses onto the
			// previous one, so it is dropped rather than duplicated.
			continue
		}
		idx.scales = append(idx.scales, ms)
	}
	idx.bins = make([]map[int64]*Bucket, len(idx.scales))
	for i := range idx.bins {
		idx.bins[i] = make(map[int64]*Bucket)
	}
	idx.nEvents = int32(len(events))
	for _, ev := range events {
		for i, scaleMS := range idx.scales {
			start := floorBin(ev.TMS, scaleMS)
			b, ok := idx.bins[i][start]
			if !ok {
				b = &Bucket{StartMS: start}
				idx.bins[i][start] = b
			}
			b.Count++
			b.SumIntensity += ev.Intensity
		}
	}
	return
}

// PickScale returns the index of the smallest scale whose bin width in ms
// is >= (t1-t0) / pxWidth — i.e. the finest LOD that still guarantees at
// most one bucket per pixel column.
//
// Returns the coarsest scale when no finer one fits (very wide view), and
// scale index 0 for degenerate input — keeps the widget useful instead of
// returning empty.
func (inst *LODIndex) PickScale(t0, t1 int64, pxWidth int32) (scaleIdx int32) {
	if len(inst.scales) == 0 || pxWidth <= 0 || t1 <= t0 {
		return
	}
	minPerPx := max(spanOf(t0, t1)/uint64(pxWidth), 1)
	for i, s := range inst.scales {
		if uint64(s) >= minPerPx {
			scaleIdx = int32(i)
			return
		}
	}
	scaleIdx = int32(len(inst.scales) - 1)
	return
}

// BucketsForRange returns buckets whose StartMS intersects [t0, t1) at the
// scale chosen by PickScale. Output is sorted ascending by StartMS and is
// safe to mutate by the caller (each Bucket is a copy).
//
// Empty range or empty index yields a nil slice.
func (inst *LODIndex) BucketsForRange(t0, t1 int64, pxWidth int32) (buckets []Bucket) {
	if len(inst.scales) == 0 || t1 <= t0 {
		return
	}
	scaleIdx := inst.PickScale(t0, t1, pxWidth)
	scaleMS := inst.scales[scaleIdx]
	bins := inst.bins[scaleIdx]
	startBin := floorBin(t0, scaleMS)
	lastBin := floorBin(t1-1, scaleMS)
	steps := spanOf(startBin, lastBin) / uint64(scaleMS) // from the first bin to the last
	if steps >= uint64(len(bins)) {
		// More places in the range than bins in the index: a wide view of
		// little data. Walking the bins is the shorter way.
		buckets = make([]Bucket, 0, len(bins))
		for start, b := range bins {
			if start >= startBin && start <= lastBin {
				buckets = append(buckets, *b)
			}
		}
		slices.SortFunc(buckets, func(a, b Bucket) int { return cmp.Compare(a.StartMS, b.StartMS) })
		return
	}
	buckets = make([]Bucket, 0, steps+1)
	for i := range steps + 1 {
		if b, ok := bins[startBin+int64(i)*scaleMS]; ok {
			buckets = append(buckets, *b)
		}
	}
	return
}

// spanOf is t1-t0 for t0 <= t1. The difference of two int64 need not fit an
// int64, but it does fit a uint64.
func spanOf(t0, t1 int64) uint64 { return uint64(t1) - uint64(t0) }

// ScaleMS returns the bin width in milliseconds at the given scale index,
// or 0 for an out-of-range index.
func (inst *LODIndex) ScaleMS(scaleIdx int32) (ms int64) {
	if scaleIdx < 0 || int(scaleIdx) >= len(inst.scales) {
		return
	}
	ms = inst.scales[scaleIdx]
	return
}

// ScaleMSForRange returns the bin width in milliseconds at the scale that
// PickScale would choose for the same inputs. Convenience for renderers
// that need both the buckets and their width without restating the picker
// inputs.
func (inst *LODIndex) ScaleMSForRange(t0, t1 int64, pxWidth int32) (ms int64) {
	ms = inst.ScaleMS(inst.PickScale(t0, t1, pxWidth))
	return
}

// BucketAt looks up the single bucket containing tMS at the scale that
// PickScale would choose for the view [t0, t1] at pxWidth. Returns the
// bucket, the picked scale width, and ok=false on miss (empty index,
// degenerate inputs, no event in that bucket). Use for per-frame cursor
// hit-tests — much cheaper than BucketsForRange when the caller wants
// exactly one bucket and not the whole visible slice.
func (inst *LODIndex) BucketAt(tMS int64, t0, t1 int64, pxWidth int32) (bucket Bucket, scaleMS int64, ok bool) {
	if len(inst.scales) == 0 {
		return
	}
	scaleIdx := inst.PickScale(t0, t1, pxWidth)
	scaleMS = inst.scales[scaleIdx]
	if scaleMS <= 0 {
		return
	}
	start := floorBin(tMS, scaleMS)
	b, found := inst.bins[scaleIdx][start]
	if !found {
		return
	}
	bucket = *b
	ok = true
	return
}

// ScaleCount returns the number of pre-aggregated scales.
func (inst *LODIndex) ScaleCount() (n int32) {
	n = int32(len(inst.scales))
	return
}

// Len reports the number of events indexed (sum of all events fed to Build).
func (inst *LODIndex) Len() (n int32) {
	n = inst.nEvents
	return
}

// floorBin rounds num down to a multiple of denom, toward -Inf.
// Avoids Go's truncated-division surprise for negative num.
func floorBin(num, denom int64) (start int64) {
	q := num / denom
	r := num % denom
	if r != 0 && (r < 0) != (denom < 0) {
		q--
	}
	start = q * denom
	return
}
