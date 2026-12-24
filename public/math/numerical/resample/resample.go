// Package resample provides visual-accuracy-preserving 1D line resampling
// algorithms for high-volume interactive plotting.
//
// M4 (Jugel et al., PVLDB 2014) groups samples by pixel column along the
// abscissa and retains up to four samples per column per continuous finite
// run: first, minimum, maximum, and last, emitted in strict original index
// order. Rasterizing the reduced polyline lights the exact same vertical pixel
// spans as the full series while capping vertex counts to O(widthPx).
//
// Resampling is strictly for display; callers keep raw slices intact for
// auto-fitting, hover readouts, smoothing, and statistical summaries.
package resample

import (
	"math"
	"sort"
)

// M4Options configures [M4] pixel-column extrema resampling.
type M4Options struct {
	// ViewMin and ViewMax delimit the visible x range in data space.
	ViewMin float64
	ViewMax float64
	// WidthPx is the plot-area width in pixels (number of buckets).
	WidthPx int
	// FwdX optionally maps data x into transformed axis space (for example
	// log10 or symlog) so bucketing aligns with pixel columns rather than raw
	// data units. Returning a non-finite value marks the sample domain-invalid
	// and splits the polyline like NaN. Nil means identity (linear/time).
	FwdX func(float64) float64
	// MinPoints is the minimum series length above which resampling runs.
	// When <= 0 it defaults to 4*WidthPx.
	MinPoints int
	// AssumeSorted promises that all xs are finite and monotonically
	// non-decreasing (ys may still contain NaN or ±Inf). When true, M4 locates
	// the visible window in O(log n) via binary search instead of scanning
	// off-screen samples. When false, M4 verifies monotonicity as it scans and
	// passes non-monotonic (parametric) curves through unmodified.
	AssumeSorted bool
}

// M4Stats summarizes one [M4] call.
type M4Stats struct {
	InputPoints   int
	VisiblePoints int
	OutputPoints  int
	Resampled     bool
	NonMonotonic  bool
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func applyFwd(fwd func(float64) float64, x float64) float64 {
	if fwd == nil {
		return x
	}
	return fwd(x)
}

// M4 reduces (xs, ys) to at most four samples (first, min, max, last) per
// pixel column per finite run inside [opts.ViewMin, opts.ViewMax], plus at
// most one immediately adjacent entering sample (< ViewMin) and one exiting
// sample (> ViewMax) so boundary segments cross the viewport edge at their
// exact slope without pulling in off-screen spikes.
//
// Any non-finite sample in xs or ys (or any x where opts.FwdX returns a
// non-finite value) flushes the active pixel bucket and emits a single
// (NaN, NaN) break sentinel, preserving gaps faithfully.
//
// When opts.AssumeSorted is false and xs reverses direction anywhere among its
// finite values, M4 treats the curve as parametric and returns (xs[:n], ys[:n])
// unchanged with stats.NonMonotonic = true.
//
// dstX and dstY are optional scratch buffers reused for the output when
// resampling runs.
func M4(xs []float64, ys []float64, opts M4Options, dstX []float64, dstY []float64) (outX []float64, outY []float64, stats M4Stats) {
	n := min(len(xs), len(ys))
	stats.InputPoints = n
	if n == 0 || opts.WidthPx < 1 {
		stats.OutputPoints = n
		return xs[:n], ys[:n], stats
	}
	minPts := opts.MinPoints
	if minPts <= 0 {
		minPts = 4 * opts.WidthPx
	}
	if n <= minPts {
		stats.OutputPoints = n
		return xs[:n], ys[:n], stats
	}

	viewMin, viewMax := opts.ViewMin, opts.ViewMax
	if !isFinite(viewMin) || !isFinite(viewMax) {
		stats.OutputPoints = n
		return xs[:n], ys[:n], stats
	}
	if viewMin > viewMax {
		viewMin, viewMax = viewMax, viewMin
	}
	txMin := applyFwd(opts.FwdX, viewMin)
	txMax := applyFwd(opts.FwdX, viewMax)
	txSpan := txMax - txMin
	if !isFinite(txMin) || !isFinite(txMax) || !(txSpan > 0) || !isFinite(txSpan) {
		stats.OutputPoints = n
		return xs[:n], ys[:n], stats
	}

	// Narrow scan window in O(log n) when caller guarantees finite sorted xs.
	loIdx, hiIdx := 0, n
	if opts.AssumeSorted {
		loIdx = sort.Search(n, func(i int) bool { return xs[i] >= viewMin })
		if loIdx > 0 {
			loIdx-- // keep the single entering point < viewMin
		}
		hiIdx = sort.Search(n, func(i int) bool { return xs[i] > viewMax })
		if hiIdx < n {
			hiIdx++ // keep the single exiting point > viewMax
		}
		// If no point can intersect or bridge [viewMin, viewMax], emit empty.
		if loIdx >= hiIdx || xs[hiIdx-1] < viewMin || xs[loIdx] > viewMax {
			stats.Resampled = true
			return dstX[:0], dstY[:0], stats
		}
	}

	capHint := min(4*opts.WidthPx+4, hiIdx-loIdx)
	if cap(dstX) < capHint {
		outX = make([]float64, 0, capHint)
	} else {
		outX = dstX[:0]
	}
	if cap(dstY) < capHint {
		outY = make([]float64, 0, capHint)
	} else {
		outY = dstY[:0]
	}

	widthPx := opts.WidthPx

	emit := func(x, y float64) {
		outX = append(outX, x)
		outY = append(outY, y)
	}
	emitBreak := func() {
		if k := len(outX); k > 0 && isFinite(outX[k-1]) {
			outX = append(outX, math.NaN())
			outY = append(outY, math.NaN())
		}
	}

	var (
		hasLeft      bool
		leftX, leftY float64

		hasBucket                   bool
		curBucket                   int
		iFirst, iMin, iMax, iLast   int
		yMin, yMax                  float64
		rightEmitted                bool
		hasPrevFiniteX              bool
		prevFiniteX                 float64
		emittedAnyFiniteInActiveRun bool
	)

	flushBucket := func() {
		if !hasBucket {
			return
		}
		// Emit the 1..4 distinct candidate indices in strictly ascending index
		// order so chronological order never reverses inside a pixel column.
		last := -1
		emitIdx := func(idx int) {
			if idx != last {
				emit(xs[idx], ys[idx])
				last = idx
			}
		}
		emitIdx(iFirst)
		if iMin <= iMax {
			emitIdx(iMin)
			emitIdx(iMax)
		} else {
			emitIdx(iMax)
			emitIdx(iMin)
		}
		emitIdx(iLast)
		hasBucket = false
		emittedAnyFiniteInActiveRun = true
	}

	for i := loIdx; i < hiIdx; i++ {
		x, y := xs[i], ys[i]

		// Monotonicity guard on finite xs when not guaranteed sorted.
		if !opts.AssumeSorted && isFinite(x) {
			if hasPrevFiniteX && x < prevFiniteX {
				stats.NonMonotonic = true
				stats.OutputPoints = n
				return xs[:n], ys[:n], stats
			}
			prevFiniteX = x
			hasPrevFiniteX = true
		}

		// Check validity in data and transformed space.
		if !isFinite(x) || !isFinite(y) {
			flushBucket()
			hasLeft = false
			emittedAnyFiniteInActiveRun = false
			emitBreak()
			continue
		}
		tx := applyFwd(opts.FwdX, x)
		if !isFinite(tx) {
			flushBucket()
			hasLeft = false
			emittedAnyFiniteInActiveRun = false
			emitBreak()
			continue
		}

		switch {
		case tx < txMin:
			// Off-screen left: retain only the single point immediately
			// preceding the viewport so no off-screen spike leaks in.
			leftX, leftY = x, y
			hasLeft = true
			rightEmitted = false

		case tx > txMax:
			// Off-screen right: emit at most one exiting bridge point if an
			// uninterrupted finite run reaches the right edge.
			if hasBucket {
				flushBucket()
			}
			if !rightEmitted {
				if hasLeft {
					// A single uninterrupted segment spans the entire viewport.
					emit(leftX, leftY)
					hasLeft = false
					emit(x, y)
					rightEmitted = true
					emittedAnyFiniteInActiveRun = false
				} else if emittedAnyFiniteInActiveRun {
					emit(x, y)
					rightEmitted = true
					emittedAnyFiniteInActiveRun = false
				}
			}

		default:
			// In-view point.
			stats.VisiblePoints++
			rightEmitted = false
			if hasLeft {
				emit(leftX, leftY)
				hasLeft = false
				emittedAnyFiniteInActiveRun = true
			}
			b := int((tx - txMin) / txSpan * float64(widthPx))
			if b < 0 {
				b = 0
			} else if b >= widthPx {
				b = widthPx - 1
			}
			if hasBucket && b != curBucket {
				flushBucket()
			}
			if !hasBucket {
				curBucket = b
				iFirst, iMin, iMax, iLast = i, i, i, i
				yMin, yMax = y, y
				hasBucket = true
			} else {
				if y < yMin {
					yMin, iMin = y, i
				}
				if y > yMax {
					yMax, iMax = y, i
				}
				iLast = i
			}
		}
	}
	flushBucket()

	// Trim any trailing break sentinel.
	if k := len(outX); k > 0 && !isFinite(outX[k-1]) {
		outX = outX[:k-1]
		outY = outY[:k-1]
	}

	stats.Resampled = true
	stats.OutputPoints = len(outX)
	return outX, outY, stats
}
