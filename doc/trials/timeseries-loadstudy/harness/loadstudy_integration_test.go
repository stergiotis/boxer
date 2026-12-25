//go:build integration

package loadstudy_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	loadstudy "github.com/stergiotis/boxer/doc/trials/timeseries-loadstudy/harness"
	"github.com/stergiotis/boxer/public/analytics/timeseries/adscore"
	"github.com/stergiotis/boxer/public/analytics/timeseries/damp"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
)

const (
	studyLookback = 6 * 24 * time.Hour
	minSpanEvents = 10
	labelTolBin   = 1 // the event's own bin plus one either side
	maxSpans      = 3
)

type grid struct {
	step    int32
	minBins int32
	windows []int32
}

var grids = []grid{
	{step: 10, minBins: 600, windows: []int32{8, 16, 32, 64}},
	{step: 60, minBins: 200, windows: []int32{4, 8, 16, 32}},
}

func newClient(t *testing.T) (client *loadstudy.Client) {
	t.Helper()
	if clickhouseenv.Endpoint.Get() == "" && clickhouseenv.URL.Get() == "" {
		t.Skip("CLICKHOUSE_ENDPOINT unset; skipping the live load study")
	}
	client = loadstudy.NewClientFromEnv()
	return
}

func extractSpan(t *testing.T, client *loadstudy.Client, span loadstudy.Span, step int32) (series *loadstudy.Series) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	series, err := loadstudy.Extract(ctx, client, loadstudy.Spec{
		From:        span.From,
		To:          span.To,
		StepSeconds: step,
	})
	require.NoError(t, err)
	return
}

func findSpans(t *testing.T, client *loadstudy.Client, g grid) (spans []loadstudy.Span) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	spans, err := loadstudy.FindSpans(ctx, client, studyLookback, g.step, g.minBins, minSpanEvents, nil)
	require.NoError(t, err)
	if len(spans) > maxSpans {
		spans = spans[:maxSpans]
	}
	return
}

func TestSeriesIsWorthStudying(t *testing.T) {
	client := newClient(t)
	for _, g := range grids {
		spans := findSpans(t, client, g)
		t.Logf("=== %ds grid: %d usable gap-free spans (>=%d bins, >=%d events) in the last %s",
			g.step, len(spans), g.minBins, minSpanEvents, studyLookback)
		for _, span := range spans {
			series := extractSpan(t, client, span, g.step)
			labels := loadstudy.EventLabels(series, labelTolBin)
			t.Logf("  %s .. %s  bins=%d (%s)  events=%d  filled=%d  rejected=%d  prevalence=%.2f%%",
				span.From.Format("01-02 15:04"), span.To.Format("01-02 15:04"),
				series.Len(), time.Duration(series.Len())*series.Step,
				span.Events, series.Gaps, series.Rejected,
				loadstudy.LabelledFraction(labels)*100.0)

			cpuGaps, ok := series.GapsFor("cpu_user")
			require.True(t, ok)
			require.Zero(t, cpuGaps,
				"span reported gap-free but cpu_user needed %d filled bins", cpuGaps)
			require.Equal(t, span.Bins, series.Len(), "extracted grid does not match the span")
			for _, name := range series.SortedNames() {
				values, ok := series.Channel(name)
				require.True(t, ok)
				d := loadstudy.Describe(values)
				t.Logf("      %-14s min=%-11.4g max=%-11.4g mean=%-11.4g sd=%-11.4g constant=%v",
					name, d.Min, d.Max, d.Mean, d.StdDev, d.Constant)
			}
		}
	}
}

func hasMixedLabels(labels []bool) bool {
	var pos, neg bool
	for _, l := range labels {
		if l {
			pos = true
		} else {
			neg = true
		}
		if pos && neg {
			return true
		}
	}
	return false
}

func TestWindowSweep(t *testing.T) {
	client := newClient(t)
	for _, g := range grids {
		for _, span := range findSpans(t, client, g) {
			series := extractSpan(t, client, span, g.step)
			labels := loadstudy.EventLabels(series, labelTolBin)
			prevalence := loadstudy.LabelledFraction(labels)
			t.Logf("=== %ds grid, %s .. %s, bins=%d, events=%d, prevalence=%.4f",
				g.step, span.From.Format("01-02 15:04"), span.To.Format("01-02 15:04"),
				series.Len(), span.Events, prevalence)

			channels := append(series.SortedNames(), "event_rate")
			for _, name := range channels {
				values := series.EventRate
				if name != "event_rate" {
					var ok bool
					values, ok = series.Channel(name)
					require.True(t, ok)
				}
				if loadstudy.Describe(values).Constant {
					t.Logf("  %-14s constant across the span; nothing to detect", name)
					continue
				}

				var line strings.Builder
				line.WriteString(fmt.Sprintf("  %-14s", name))
				for _, window := range g.windows {
					trainLen := int(window * 8)
					if len(values) < int(window*12) {
						continue
					}
					// Score both DAMP and the one-liner baselines strictly on the
					// post-training suffix [trainLen:] so DAMP is not penalized for
					// its zero-filled warm-up prefix.
					evalLabels := labels[trainLen:]
					if !hasMixedLabels(evalLabels) {
						continue
					}
					_, best := baselines(t, values[trainLen:], evalLabels)

					readings, err := damp.Score(values, damp.Config{
						Window:      window,
						TrainLength: int32(trainLen),
						Exact:       true,
					})
					require.NoError(t, err)

					scores := damp.PositionScores(readings, int32(len(values)), nil)
					m, err := adscore.Evaluate(scores[trainLen:], evalLabels, 0)
					require.NoError(t, err)
					require.False(t, math.IsNaN(m.VUSPR), "%s window %d produced NaN", name, window)

					mark := " "
					if m.VUSPR > best {
						mark = "*"
					}
					line.WriteString(fmt.Sprintf(" w%d=%.4f(b=%.4f)%s", window, m.VUSPR, best, mark))
				}
				t.Log(line.String())
			}
		}
	}
}

func baselines(t *testing.T, values []float64, labels []bool) (results []adscore.BaselineResult, worst float64) {
	t.Helper()
	for _, b := range adscore.AllBaselines {
		m, err := adscore.Evaluate(adscore.BaselineScores(values, b, 30), labels, 0)
		require.NoError(t, err)
		results = append(results, adscore.BaselineResult{Baseline: b, Measures: m})
		if m.VUSPR > worst {
			worst = m.VUSPR
		}
	}
	return
}

func TestExtractionIsReproducible(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := newClient(t)

	to := time.Now().UTC()
	spec := loadstudy.Spec{From: to.Add(-6 * time.Hour), To: to, StepSeconds: 60}

	first, err := loadstudy.Extract(ctx, client, spec)
	require.NoError(t, err)
	second, err := loadstudy.Extract(ctx, client, spec)
	require.NoError(t, err)

	require.Equal(t, first.Len(), second.Len())
	require.Equal(t, first.Names, second.Names)
	for i := range first.Values {
		require.InDeltaSlice(t, first.Values[i], second.Values[i], 1.0e-9,
			"channel %s changed between identical extractions", first.Names[i])
	}
	require.NotEmpty(t, first.Names, "no channels came back; the metric names may have moved")
}
