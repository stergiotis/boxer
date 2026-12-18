package ecdfbands

import (
	"context"
	"math"
	"sync"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ProgressFunc receives solver progress: `done` crossing-probability
// evaluations completed out of an estimated `total` (two bracket checks
// plus the bisection iterations, fixed up front). Each eval is the same
// O(n²) cost, so the ratio is a near-linear progress signal callers can
// turn into a fraction and ETA. nil disables reporting. Invoked on the
// solving goroutine — keep it cheap and non-blocking.
type ProgressFunc func(done, total int)

// criticalValueAndBands returns the critical value c and the
// per-rank boundary sequences (lower, upper) for the given band
// method at confidence 1-α. The critical value is the unique
// solution of CrossingProbability(lower(c), upper(c)) = 1 - α
// found by bisection inside the family's bracket.
//
// Results are cached by (n, method, quantized α). The α quantization
// is at 1e-9 — finer than any practical user request, coarse enough
// to avoid trivial misses from numerical ε-noise.
//
// algo selects the engine used during inversion; under the Auto
// dispatcher this is Moscovich-Nadler for n > steckN and Steck-Noé
// otherwise. Passing CrossingAlgorithmSteck at large n is honoured
// but will be slow and lose digits — primarily useful for testing.
//
// Returned slices are freshly allocated copies — the caller may
// mutate them without polluting the cache.
//
// Concurrency: cache access is mutex-protected, but two goroutines
// missing the cache for the same key will both compute the result
// and both write — the second write overwrites with identical data.
// Wasteful but harmless. No double-checked locking is in place
// because the inversion itself is deterministic and the duplication
// cost amortises away across realistic workloads.
func criticalValueAndBands(n int, alpha float64, method BandMethodE, algo CrossingAlgorithmE) (c float64, lower, upper []float64, err error) {
	return criticalValueAndBandsCtx(context.Background(), n, alpha, method, algo, nil)
}

// criticalValueAndBandsCtx is the cancellable, progress-reporting
// implementation behind criticalValueAndBands. ctx cancellation lands
// within one O(n²) eval; onProgress fires once per eval (see
// ProgressFunc). The cache lookup/store and α validation are identical
// to the wrapper — only the inversion gains ctx + progress.
func criticalValueAndBandsCtx(
	ctx context.Context, n int, alpha float64, method BandMethodE, algo CrossingAlgorithmE, onProgress ProgressFunc,
) (c float64, lower, upper []float64, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if n <= 0 {
		err = eb.Build().Int("n", n).Errorf("n must be positive: %w", ErrInvalidInput)
		return
	}
	if n > ExactMaxN {
		err = eb.Build().Int("n", n).Int("exactMaxN", ExactMaxN).
			Errorf("n exceeds exact inversion ceiling; use DkwBandForGrid: %w", ErrSampleTooLarge)
		return
	}
	if alpha <= 0 || alpha >= 1 {
		err = eb.Build().Float64("alpha", alpha).Errorf("alpha must lie strictly inside (0, 1): %w", ErrInvalidInput)
		return
	}
	if math.IsNaN(alpha) {
		err = eh.Errorf("alpha must not be NaN: %w", ErrInvalidInput)
		return
	}
	if algo > CrossingAlgorithmSteck {
		err = eb.Build().Uint8("algo", uint8(algo)).Errorf("unknown CrossingAlgorithmE: %w", ErrUnknownMethod)
		return
	}

	key := bandCacheKey{n: n, method: method, algo: algo, alphaBits: quantizeAlpha(alpha)}
	bandCacheMu.RLock()
	if e, ok := bandCache[key]; ok {
		bandCacheMu.RUnlock()
		c = e.c
		lower = append([]float64(nil), e.lower...)
		upper = append([]float64(nil), e.upper...)
		return
	}
	bandCacheMu.RUnlock()

	family := bandFamilyDispatch(method)
	if family == nil {
		err = eb.Build().Uint8("method", uint8(method)).Errorf("unknown BandMethodE: %w", ErrUnknownMethod)
		return
	}

	c, lower, upper, err = invertCriticalValue(ctx, n, alpha, family, algo, onProgress)
	if err != nil {
		return
	}

	bandCacheMu.Lock()
	if _, exists := bandCache[key]; !exists {
		if len(bandCache) >= maxBandCacheEntries && len(bandCacheOrder) > 0 {
			evict := bandCacheOrder[0]
			bandCacheOrder = bandCacheOrder[1:]
			delete(bandCache, evict)
		}
		bandCacheOrder = append(bandCacheOrder, key)
	}
	bandCache[key] = bandCacheEntry{
		c:     c,
		lower: append([]float64(nil), lower...),
		upper: append([]float64(nil), upper...),
	}
	bandCacheMu.Unlock()
	return
}

// invertCriticalValue performs the actual bisection given a band
// family and crossing-probability algorithm. Lifted out of
// criticalValueAndBands so the test suite can exercise it
// cache-free.
func invertCriticalValue(
	ctx context.Context, n int, alpha float64, family bandFamilyI, algo CrossingAlgorithmE, onProgress ProgressFunc,
) (c float64, lower, upper []float64, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target := 1 - alpha
	cLo, cHi := family.criticalValueBracket(n, alpha)
	if !(cLo < cHi) {
		err = eb.Build().Str("family", family.name()).Float64("low", cLo).Float64("high", cHi).Errorf("empty bracket")
		return
	}

	lower = make([]float64, n)
	upper = make([]float64, n)

	// total is the baseline number of crossing-probability evals: two
	// bracket-validation evals plus the bisection iterations below. Each
	// eval is the same O(n²) cost, so reporting once per eval yields a
	// near-linear progress signal and a stable ETA. The eval closure
	// also checks ctx so a cancellation lands promptly even mid-DP.
	const bisectIters = 60
	const maxBracketSteps = 60
	total := 2 + bisectIters
	done := 0
	eval := func(cAt float64) (p float64, err error) {
		if err = ctx.Err(); err != nil {
			err = eb.Build().Int("done", done).Int("total", total).Errorf("ecdf band inversion cancelled: %w", err)
			return
		}
		rankBoundaries(family, n, cAt, lower, upper)
		if p, err = crossingProbabilityCtx(ctx, lower, upper, algo); err != nil {
			return
		}
		done++
		if done > total {
			total = done
		}
		if onProgress != nil {
			onProgress(done, total)
		}
		return
	}

	// Verify the bracket actually contains the target, adaptively
	// shrinking cLo down toward 0 or doubling cHi upward when the
	// initial hint misses (e.g. small n or extreme α).
	pLo, err := eval(cLo)
	if err != nil {
		return
	}
	for step := 0; pLo > target && cLo > 0 && step < maxBracketSteps; step++ {
		cHi = cLo
		if step == maxBracketSteps-1 {
			cLo = 0
		} else {
			cLo *= 0.5
		}
		pLo, err = eval(cLo)
		if err != nil {
			return
		}
	}
	if pLo > target {
		err = eb.Build().
			Str("family", family.name()).
			Int("n", n).
			Float64("cLo", cLo).
			Float64("pLo", pLo).
			Float64("target", target).
			Errorf("lower bracket already exceeds target P; family is degenerate at this n")
		return
	}

	pHi, err := eval(cHi)
	if err != nil {
		return
	}
	for step := 0; pHi < target && step < maxBracketSteps; step++ {
		cLo = cHi
		cHi *= 2
		if math.IsInf(cHi, 1) {
			break
		}
		pHi, err = eval(cHi)
		if err != nil {
			return
		}
	}
	if pHi < target {
		err = eb.Build().
			Str("family", family.name()).
			Int("n", n).
			Float64("cHi", cHi).
			Float64("pHi", pHi).
			Float64("target", target).
			Errorf("upper bracket falls short of target P")
		return
	}

	// Bisect on c. The crossing probability is monotone increasing
	// in c for every family — wider bands enclose more outcomes.
	// 60 iterations sees us through to machine precision in c.
	for range bisectIters {
		cMid := 0.5 * (cLo + cHi)
		if cMid <= cLo || cMid >= cHi {
			break
		}
		pMid, perr := eval(cMid)
		if perr != nil {
			err = perr
			return
		}
		if pMid < target {
			cLo = cMid
		} else {
			cHi = cMid
		}
	}
	c = 0.5 * (cLo + cHi)
	rankBoundaries(family, n, c, lower, upper)
	if onProgress != nil && done < total {
		onProgress(total, total)
	}
	return
}

// maxBandCacheEntries caps the in-process critical-value cache so long-running
// processes exploring many (n, alpha) pairs cannot grow memory without bound.
const maxBandCacheEntries = 256

// bandCacheKey identifies one cached inversion result. The alpha
// component is quantized via quantizeAlpha so inputs that differ only
// in noise share an entry without colliding tiny Bonferroni alphas.
type bandCacheKey struct {
	n         int
	method    BandMethodE
	algo      CrossingAlgorithmE
	alphaBits uint64
}

type bandCacheEntry struct {
	c     float64
	lower []float64
	upper []float64
}

var (
	bandCacheMu    sync.RWMutex
	bandCache      = map[bandCacheKey]bandCacheEntry{}
	bandCacheOrder []bandCacheKey
)

// quantizeAlpha quantizes α for cache lookup: for α ≥ 1e-6 it rounds
// to the nearest 1e-9 grid point; for smaller α (e.g. Bonferroni-scaled
// levels) it rounds the float64 mantissa to 30 bits (~1e-9 relative
// resolution) so distinct tiny α values never collapse to 0.
func quantizeAlpha(alpha float64) uint64 {
	if alpha >= 1e-6 {
		q := math.Round(alpha*1e9) / 1e9
		return math.Float64bits(q)
	}
	const mask = (uint64(1) << 22) - 1
	return (math.Float64bits(alpha) + (uint64(1) << 21)) &^ mask
}
