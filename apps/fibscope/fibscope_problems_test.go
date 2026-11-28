package fibscope

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/fibscope/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// A seed that does not parse is a warning event: the window keeps the
// worked example, and the person dismisses the record.
func TestProblemsBadSeedIsAnEvent(t *testing.T) {
	inst := newApp()
	require.NoError(t, inst.Mount(app.NewStaticMountContext(launchcfg.AppId, zerolog.Nop(), nil, nil, nil)))
	inst.applySeed("not-a-number")
	assert.Equal(t, defaultId, inst.id)
	got, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "seed_invalid", got.Code)
	assert.Equal(t, problems.SeverityWarning, got.Severity)
	assert.Equal(t, problems.LifeEvent, got.Life)
	assert.Equal(t, []problems.Value{{Key: "value", Value: "not-a-number"}}, got.Values)

	inst.applyProblemResult(problemview.Result{Dismiss: got.Id})
	assert.True(t, inst.problems.Snapshot().Empty())
}

// The SQL expansion is a condition of the cached tag value: a failure
// stays until an expansion succeeds.
func TestProblemsSqlExpansionClearsOnSuccess(t *testing.T) {
	inst := newApp()
	inst.problems.Check("sql", errors.New("parse"), problems.Problem{Code: "sql_expansion_failed", Anchor: anchorSql})
	require.Len(t, inst.problems.Snapshot().Anchored(anchorSql).Entries, 1)
	inst.expandSQL(12)
	assert.True(t, inst.sqlOk)
	assert.NotEmpty(t, inst.sqlExpr)
	assert.True(t, inst.problems.Snapshot().Empty())
}
