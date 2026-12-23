package play

import (
	"testing"

	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A closed settings fold still says how the picture was made, and a setting
// the run on screen was not computed with is named as such.
func TestProjectionSettingsLabel(t *testing.T) {
	p := &Projector{params: projectionParams{K: 15, MinClusterSize: 5, FeatureSet: projectionFeatureStructure}}
	require.Equal(t, "Settings: 15 neighbours, min cluster 5, structure features", p.settingsLabel(nil))
	res := &projectionResult{params: p.params}
	require.False(t, p.settingsDiffer(res))
	require.Equal(t, p.settingsLabel(nil), p.settingsLabel(res))
	p.params.K = 20
	require.True(t, p.settingsDiffer(res))
	require.Contains(t, p.settingsLabel(res), "20 neighbours")
	require.Contains(t, p.settingsLabel(res), "Recompute applies them")
	require.False(t, p.settingsDiffer(nil), "without a run there is nothing to differ from")
}

func TestProjectionIdleText(t *testing.T) {
	require.Contains(t, projectionIdleText(2), "at least 3 rows; this result has 2")
	require.Contains(t, projectionIdleText(1500), "1,500 rows. Compute groups")
	require.Contains(t, projectionIdleText(projectionMaxRows+1), "10,001 rows. Compute takes a sample of 10,000")
}

// The line names a sample, the noise and a neighbour count the result was
// too small for.
func TestProjectionReadout(t *testing.T) {
	ps := projectionSnapFixture(t)
	p := NewProjector(c.NewWidgetIdStack(), nil)
	res := *ps.snap.result
	line := p.readout(&res, int64(len(res.rows)))
	require.Regexp(t, `^\d+ rows · \d+ clusters?, \d+ noise`, line)
	require.NotContains(t, line, "sampled")
	require.Contains(t, p.readout(&res, int64(len(res.rows))+1), "rows, sampled")
	res.graph.K, res.params.K = 4, 15
	require.Contains(t, p.readout(&res, 0), "neighbours capped at 4")
}
