package finddivisions

import (
	"math"
	"strconv"
)

/* Ported by Gemini 3 Pro from https://cran.r-project.org/web/packages/labeling/index.html
Original licence:
> Copyright (c) 2020, Justin Talbot
>
> Permission is hereby granted, free of charge, to any person obtaining
> a copy of this software and associated documentation files (the
> "Software"), to deal in the Software without restriction, including
> without limitation the rights to use, copy, modify, merge, publish,
> distribute, sublicense, and/or sell copies of the Software, and to
> permit persons to whom the Software is furnished to do so, subject to
> the following conditions:
>
> The above copyright notice and this permission notice shall be
> included in all copies or substantial portions of the Software.
>
> THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
> EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
> MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
> NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
> LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
> OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
> WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/

const (
	// DoubleEps mimics R's .Machine$double.eps.
	DoubleEps = 2.220446049250313e-16
	// Eps is a relaxed epsilon (100×DoubleEps) used by the Talbot algorithm.
	Eps = DoubleEps * 100.0
)

// Weights sets the relative influence of each optimization component.
type Weights struct {
	Simplicity float64
	Coverage   float64
	Density    float64
	Legibility float64
}
type TalbotOptions struct {
	Weights   Weights
	OnlyLoose bool
	FastMode  bool
	Qs        []float64
}

// LegibilityScorerI defines how to evaluate the visual quality of a tick set.
type LegibilityScorerI interface {
	// Score returns a value between -Inf and 1.0.
	// lmin, lmax, lstep: The generated tick parameters.
	// dmin, dmax: The original data range.
	Score(lmin, lmax, lstep, dmin, dmax float64) float64
	// Format returns the string representation of the ticks for the final result.
	// This ensures the "winner" is displayed exactly how it was scored.
	Format(lmin, lmax, lstep, dmin, dmax float64) []string
}

var DefaultWeights = Weights{0.25, 0.2, 0.5, 0.05}
var DefaultQ = []float64{1, 5, 2, 2.5, 4, 3}
var WilkinsonQ = []float64{1, 5, 2, 2.5, 3, 4, 1.5, 7, 6, 8, 9}

// niceStep returns scale*10^z, applying the power of ten exactly wherever it
// can be. math.Pow(10, z) is inexact for z < 0, so the straightforward
// scale*math.Pow(10, z) makes the "nice" step un-nice at the bit level:
// 3*math.Pow(10, -1) is 0.30000000000000004, and every tick and label derived
// from it inherits the noise. Dividing by 10^-z instead is one correctly
// rounded operation on an exactly representable divisor (10^0..10^22), so the
// result is the nearest double to the intended decimal. Outside that exponent
// range — and for z >= 0, where the multiply is already exact — the plain form
// stands, not least because 10^-z would overflow to +Inf for z below -308 and
// silently collapse a tiny step to zero.
func niceStep(scale float64, z float64) float64 {
	if z < 0 && z >= -22 {
		return scale / math.Pow(10, -z)
	}
	return scale * math.Pow(10, z)
}

// simplicity calculates the simplicity score (how "nice" the numbers are)
func simplicity(q float64, Q []float64, j int, lmin, lmax, lstep float64) float64 {
	n := float64(len(Q))
	i := 1
	for idx, val := range Q {
		if val == q {
			i = idx + 1 // R uses 1-based indexing
			break
		}
	}

	// v is 1 if labels include 0, else 0
	v := 0.0
	mod := math.Mod(lmin, lstep)
	// Handle negative modulo logic to match R's behavior or standard math
	if mod < 0 {
		mod += lstep
	}

	// Check if a tick hits 0, scaled to the step and bound magnitude.
	tol := math.Max(lstep, math.Abs(lmin)) * Eps
	isZero := (mod < tol || (lstep-mod) < tol) && lmin <= 0 && lmax >= 0
	if isZero {
		v = 1.0
	}

	qTerm := 0.0
	if n > 1 {
		qTerm = (float64(i) - 1.0) / (n - 1.0)
	}
	return 1.0 - qTerm - float64(j) + v
}

func simplicityMax(q float64, Q []float64, j int) float64 {
	n := float64(len(Q))
	i := 1
	for idx, val := range Q {
		if val == q {
			i = idx + 1
			break
		}
	}
	qTerm := 0.0
	if n > 1 {
		qTerm = (float64(i) - 1.0) / (n - 1.0)
	}
	v := 1.0 // Assume best case (includes zero)
	return 1.0 - qTerm - float64(j) + v
}

func coverage(dmin, dmax, lmin, lmax float64) float64 {
	r := dmax - dmin
	return 1.0 - 0.5*(math.Pow(dmax-lmax, 2)+math.Pow(dmin-lmin, 2))/math.Pow(0.1*r, 2)
}

func coverageMax(dmin, dmax, span float64) float64 {
	r := dmax - dmin
	if span > r {
		half := (span - r) / 2.0
		return 1.0 - 0.5*(2*math.Pow(half, 2))/math.Pow(0.1*r, 2)
	}
	return 1.0
}

func density(k, m int, dmin, dmax, lmin, lmax float64) float64 {
	r := float64(k-1) / (lmax - lmin)
	rt := float64(m-1) / (math.Max(lmax, dmax) - math.Min(dmin, lmin))
	return 2.0 - math.Max(r/rt, rt/r)
}

func densityMax(k, m int) float64 {
	if k >= m {
		return 2.0 - float64(k-1)/float64(m-1)
	}
	return 1.0
}

// Talbot implements the Extended Wilkinson Algorithm.
func Talbot(dmin, dmax float64, m int, opts TalbotOptions, scorer LegibilityScorerI) AxisLayout {
	w := opts.Weights
	if w == (Weights{}) {
		w = DefaultWeights
	}
	onlyLoose := opts.OnlyLoose
	if m < 2 {
		m = 2
	}

	qs := opts.Qs
	if opts.FastMode {
		if len(qs) == 0 {
			qs = WilkinsonQ
		}
	} else {
		if len(qs) == 0 {
			qs = DefaultQ
		}
	}

	// 1. Handle NaN / Inf
	if math.IsNaN(dmin) || math.IsNaN(dmax) || math.IsInf(dmin, 0) || math.IsInf(dmax, 0) {
		return AxisLayout{
			DataMin:    dmin,
			DataMax:    dmax,
			ViewMin:    0,
			ViewMax:    1,
			Step:       1,
			Lead:       1,
			TickValues: []float64{0, 1},
			TickLabels: []string{"0", "1"},
			Algorithm:  "Talbot",
		}
	}

	// 2. Handle Inverted Range
	if dmin > dmax {
		dmin, dmax = dmax, dmin
	}

	span := dmax - dmin
	mag := math.Max(math.Abs(dmin), math.Abs(dmax))
	if !(span > 0) || math.IsInf(span, 0) || span <= mag*Eps {
		return AxisLayout{
			DataMin:    dmin,
			DataMax:    dmax,
			ViewMin:    dmin,
			ViewMax:    dmax,
			Step:       0,
			TickValues: []float64{dmin},
			TickLabels: []string{strconv.FormatFloat(dmin, 'g', -1, 64)},
			Algorithm:  "Talbot",
		}
	}

	// If scorer is nil, use default
	if scorer == nil {
		scorer = SimpleLegibilityScorer{}
	}

	best := AxisLayout{DataMin: dmin, DataMax: dmax, ViewMin: dmin, ViewMax: dmax, Score: -2.0}

	maxJ := 1000
	if opts.FastMode {
		maxJ = 2 // like original Wilkinson algorithm
	}
	maxK := 100
	maxZ := 50

	// Outer loop: j (Simplicity / Skipping)
	// Theoretically infinite, but usually terminates quickly. Safety cap at maxJ.
	for j := 1; j < maxJ; j++ {
		for _, q := range qs {
			sm := simplicityMax(q, qs, j)

			// Pruning 1
			if (w.Simplicity*sm + w.Coverage + w.Density + w.Legibility) < best.Score {
				// Optimization: If the best possible simplicity here is worse than our current best,
				// and since simplicity decreases as j increases, we can stop searching entirely.
				// This acts as "j -> Inf" break.
				goto Finish
			}

			// Middle loop: k (Density / Tick Count)
			// Starts at 2 ticks. Safety cap at maxK.
			for k := 2; k < maxK; k++ {
				dm := densityMax(k, m)

				// Pruning 2
				if (w.Simplicity*sm + w.Coverage + w.Density*dm + w.Legibility) < best.Score {
					break // This k is too bad, and higher k will differ more from m
				}

				delta := span / float64(k+1) / float64(j) / q
				z := math.Ceil(math.Log10(delta))

				// Inner loop: z (Coverage / Zoom level)
				// Safety cap.
				for range maxZ {
					step := niceStep(float64(j)*q, z)

					// Calculate span for k ticks
					tickSpan := step * float64(k-1)
					cm := coverageMax(dmin, dmax, tickSpan)

					// Pruning 3
					if (w.Simplicity*sm + w.Coverage*cm + w.Density*dm + w.Legibility) < best.Score {
						break // Larger z means larger step, worse coverage
					}

					minStart := math.Floor(dmax/step)*float64(j) - float64(k-1)*float64(j)
					maxStart := math.Ceil(dmin/step) * float64(j)

					if minStart > maxStart {
						z++
						continue
					}

					// Innermost loop: offset/phase. The phases are counted in
					// whole numbers: start is a multiple of the step, and past
					// 2^53 adding to a float64 leaves it as it was. There are
					// no more than k of them, but for the rounding of the two
					// bounds; a bound that is not finite gives none.
					phases := math.Floor((maxStart-minStart)/float64(j)) + 1
					if math.IsNaN(phases) || math.IsInf(minStart, 0) {
						phases = 0
					}
					for i := range int(math.Min(phases, float64(k+1))) {
						start := minStart + float64(i)*float64(j)
						lmin := start * (step / float64(j))
						lmax := lmin + step*float64(k-1)
						lstep := step

						s := simplicity(q, qs, j, lmin, lmax, lstep)
						c := coverage(dmin, dmax, lmin, lmax)
						g := density(k, m, dmin, dmax, lmin, lmax)
						l := scorer.Score(lmin, lmax, lstep, dmin, dmax)

						score := w.Simplicity*s + w.Coverage*c + w.Density*g + w.Legibility*l

						// Constraints
						isLoose := lmin <= dmin && lmax >= dmax
						if score > best.Score && (!onlyLoose || isLoose) {
							best = AxisLayout{
								DataMin:    dmin,
								DataMax:    dmax,
								ViewMin:    lmin,
								ViewMax:    lmax,
								Step:       lstep,
								Lead:       q,
								TickValues: nil,
								TickLabels: nil,
								Score:      score,
							}
						}
					}
					z++
				}
			}
		}
	}

Finish:
	best.Algorithm = "Talbot"
	if best.Step > 0 {
		best.TickValues = GenerateTicks(best.ViewMin, best.ViewMax, best.Step)
		best.TickLabels = scorer.Format(best.ViewMin, best.ViewMax, best.Step, best.DataMin, best.DataMax)
		if ns, ok := scorer.(NotationScorer); ok {
			best.Notation, _ = ns.notation(best.ViewMin, best.ViewMax, best.Step)
		}
	}
	return best
}
