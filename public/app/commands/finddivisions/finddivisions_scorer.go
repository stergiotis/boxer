package finddivisions

import (
	"fmt"
	"math"
	"strings"

	fd "github.com/stergiotis/boxer/public/math/numerical/finddivisions"
)

/* see https://github.com/jtalbot/Labeling/blob/master/Layout/Formatters/QuantitativeFormatter.cs for the original implementation
The Labeling code is released under the BSD 2-clause license.

Copyright (c) 2012, Stanford University
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO THE IMPLIED
WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE FOR
ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES
(INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES;
LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND
ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
*/

// LabelStrategy defines how to format a number and score that format's inherent "niceness".
type LabelStrategy interface {
	Format(val float64) string
	Score(val float64) float64
}

// DecimalStrategy is strategy 1 from the paper (Table 3).
type DecimalStrategy struct{}

func (d DecimalStrategy) Format(val float64) string {
	s := fmt.Sprintf("%.4f", val)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	if s == "-0" {
		return "0"
	}
	return s
}

func (d DecimalStrategy) Score(val float64) float64 {
	if val == 0 {
		return 1.0
	}
	abs := math.Abs(val)
	if abs > 1e-4 && abs < 1e6 {
		return 1.0
	}
	return 0.0
}

// ScientificStrategy is strategy 2 from the paper.
type ScientificStrategy struct{}

func (s ScientificStrategy) Format(val float64) string {
	if val == 0 {
		return "0"
	}
	return fmt.Sprintf("%.2e", val)
}

func (s ScientificStrategy) Score(val float64) float64 {
	if val == 0 {
		return 1.0
	}
	return 0.25
}

// KSuffixStrategy is strategy 3 from the paper, the thousands K-suffix form.
type KSuffixStrategy struct{}

func (k KSuffixStrategy) Format(val float64) string {
	if val == 0 {
		return "0"
	}
	return fmt.Sprintf("%gK", val/1000.0)
}

func (k KSuffixStrategy) Score(val float64) float64 {
	if val == 0 {
		return 1.0
	}
	abs := math.Abs(val)
	if abs >= 1e3 && abs < 1e6 {
		return 0.75
	}
	return 0.0
}

// MSuffixStrategy is strategy 4 from the paper, the millions M-suffix form.
type MSuffixStrategy struct{}

func (m MSuffixStrategy) Format(val float64) string {
	if val == 0 {
		return "0"
	}
	return fmt.Sprintf("%gM", val/1e6)
}

func (m MSuffixStrategy) Score(val float64) float64 {
	if val == 0 {
		return 1.0
	}
	abs := math.Abs(val)
	if abs >= 1e6 && abs < 1e9 {
		return 0.75
	}
	return 0.0
}

// ExhaustiveTypesettingScorer evaluates the Talbot paper's formatting strategies
// against measured label widths for the CLI comparison harness.
type ExhaustiveTypesettingScorer struct {
	textMeasurer    fd.TextMeasurerI
	uniformDecimals bool
	fontSizePt      float64
	dpi             float64
	axisLenPx       float64
	strategies      []LabelStrategy
}

var _ fd.LegibilityScorerI = (*ExhaustiveTypesettingScorer)(nil)

func NewExhaustiveScorer(fontSizePt, dpi, axisLengthPx float64, uniformDecimals bool, textMeasurer fd.TextMeasurerI) *ExhaustiveTypesettingScorer {
	return &ExhaustiveTypesettingScorer{
		textMeasurer:    textMeasurer,
		uniformDecimals: uniformDecimals,
		fontSizePt:      fontSizePt,
		dpi:             dpi,
		axisLenPx:       axisLengthPx,
		strategies: []LabelStrategy{
			DecimalStrategy{},
			ScientificStrategy{},
			KSuffixStrategy{},
			MSuffixStrategy{},
		},
	}
}

func (inst *ExhaustiveTypesettingScorer) calculateBestConfiguration(lmin, lmax, lstep, dmin, dmax float64) (bestLabels []string, bestScore float64) {
	ticks := fd.GenerateTicks(lmin, lmax, lstep)
	if len(ticks) < 2 {
		return []string{fmt.Sprintf("%g", lmin)}, -1.0
	}

	bestScore = math.Inf(-1)
	fsScore := 1.0
	if inst.fontSizePt < 7.0 {
		fsScore = math.Inf(-1)
	}
	const orientScore = 1.0
	emPx := inst.fontSizePt * inst.dpi / 72.0

	for _, strat := range inst.strategies {
		currentLabels := make([]string, len(ticks))
		sumFormatScore := 0.0

		for i, t := range ticks {
			currentLabels[i] = strat.Format(t)
			sumFormatScore += strat.Score(t)
		}
		if inst.uniformDecimals {
			if _, isDec := strat.(DecimalStrategy); isDec {
				currentLabels = padUniformDecimals(ticks, currentLabels)
			}
		}

		avgFormatScore := sumFormatScore / float64(len(ticks))
		overlapScore := inst.calculateOverlap(ticks, currentLabels, dmin, dmax, emPx)
		totalScore := (avgFormatScore + fsScore + orientScore + overlapScore) / 4.0

		if totalScore > bestScore {
			bestScore = totalScore
			bestLabels = currentLabels
		}
	}

	return bestLabels, bestScore
}

func padUniformDecimals(ticks []float64, rawLabels []string) []string {
	maxDecimals := 0
	for _, lbl := range rawLabels {
		if idx := strings.Index(lbl, "."); idx != -1 {
			if decimals := len(lbl) - idx - 1; decimals > maxDecimals {
				maxDecimals = decimals
			}
		}
	}
	if maxDecimals == 0 {
		return rawLabels
	}
	formatStr := fmt.Sprintf("%%.%df", maxDecimals)
	out := make([]string, len(ticks))
	for i, t := range ticks {
		s := fmt.Sprintf(formatStr, t)
		if strings.HasPrefix(s, "-") && strings.Trim(s[1:], "0.") == "" {
			s = s[1:]
		}
		out[i] = s
	}
	return out
}

func (inst *ExhaustiveTypesettingScorer) Score(lmin, lmax, lstep, dmin, dmax float64) float64 {
	_, score := inst.calculateBestConfiguration(lmin, lmax, lstep, dmin, dmax)
	return score
}

func (inst *ExhaustiveTypesettingScorer) Format(lmin, lmax, lstep, dmin, dmax float64) []string {
	labels, _ := inst.calculateBestConfiguration(lmin, lmax, lstep, dmin, dmax)
	return labels
}

func (inst *ExhaustiveTypesettingScorer) calculateOverlap(ticks []float64, labels []string, dmin, dmax, emPx float64) float64 {
	widths := make([]float64, len(labels))
	for i, txt := range labels {
		widths[i] = inst.textMeasurer.MeasureSingleLine(txt, inst.fontSizePt, inst.dpi)
	}

	dataRange := dmax - dmin
	if dataRange == 0 {
		dataRange = 1.0
	}
	scale := inst.axisLenPx / dataRange

	positions := make([]float64, len(ticks))
	for i, t := range ticks {
		positions[i] = (t - dmin) * scale
	}

	minOverlapScore := 1.0
	for i := 0; i < len(ticks)-1; i++ {
		rightEdgeI := positions[i] + widths[i]/2.0
		leftEdgeJ := positions[i+1] - widths[i+1]/2.0
		safeDist := math.Max(0, leftEdgeJ-rightEdgeI)
		var score float64
		if safeDist < 1e-5 {
			score = math.Inf(-1)
		} else {
			score = math.Min(1.0, 2.0-(1.5*emPx)/safeDist)
		}
		if score < minOverlapScore {
			minOverlapScore = score
		}
	}
	return minOverlapScore
}
