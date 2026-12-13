package hostcheck

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// What a host answers is not reachable from a unit test: the check's
// conversation with a client is exercised by the hosts that run it, and by
// the tab's integration test. These cover what it decides.

// tenWide gives every rune ten points.
type tenWide struct{}

func (tenWide) Line(text string, f textmetrics.Font, into *textmetrics.Line) bool {
	n := 0
	for range text {
		n++
	}
	into.Width = float32(10 * n)
	return true
}

func (tenWide) Font(textmetrics.Font) (m textmetrics.FontMetrics, exact bool) { return }

func TestWithoutAMeasurerThereIsNothingToCheck(t *testing.T) {
	textmetrics.SetMeasurer(nil)
	ch := New()
	require.Equal(t, VerdictPending, ch.Verdict())
	require.Equal(t, VerdictNone, ch.Frame())
	require.Equal(t, VerdictNone, ch.Frame(), "and it stays decided")
}

func TestTheProbesAreTheTextsTheMeasurerCallsExact(t *testing.T) {
	textmetrics.SetMeasurer(tenWide{})
	t.Cleanup(func() { textmetrics.SetMeasurer(nil) })
	ch := New()
	ch.start()
	require.Equal(t, probeCount, ch.used)
	seen := map[uint64]bool{}
	for i := range ch.used {
		p := &ch.probes[i]
		require.NotZero(t, p.id)
		require.False(t, seen[p.id], "each probe has a slot of its own")
		seen[p.id] = true
		require.Greater(t, p.want, float32(0))
	}
}

func TestAgreementLeavesTheMeasurerAndADifferenceRemovesIt(t *testing.T) {
	textmetrics.SetMeasurer(tenWide{})
	t.Cleanup(func() { textmetrics.SetMeasurer(nil) })

	ch := New()
	ch.start()
	for i := range ch.used {
		ch.probes[i].host = float64(ch.probes[i].want) + 0.02 // inside the client's rounding
	}
	require.Equal(t, VerdictAgree, ch.Frame())
	require.True(t, textmetrics.HasMeasurer())

	ch = New()
	ch.start()
	for i := range ch.used {
		ch.probes[i].host = float64(ch.probes[i].want)
	}
	ch.probes[3].host += 0.5
	worst, at := judge(ch.probes[:ch.used])
	require.InDelta(t, 0.5, worst, 1e-6)
	require.Equal(t, 3, at)
	require.Equal(t, VerdictDisagree, ch.Frame())
	require.False(t, textmetrics.HasMeasurer(), "widths are estimates from here on")
	require.Equal(t, VerdictDisagree, ch.Frame())
}
