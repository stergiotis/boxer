package play

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// What a chat's sub-run needs of play's catalog to work a query out in a
// window of its own (ADR-0412 §SD4): the commands that put a statement in
// place and run it are per-instance and not consequential, so a derived
// task may make them in a window it opened; the queries that read the
// result are read-shared, so it may read a window its conversation holds;
// and what leaves the window stays consequential, which a sub-run never
// makes.
func TestASubRunCanWorkAQueryOutInAPlayWindowOfItsOwn(t *testing.T) {
	c := playOps.Catalog()
	for _, name := range []string{opSetSql, opSetParam, opRun, opQuery, opCancelRun, opSetRunOptions, opObserveNode} {
		spec, ok := c.Lookup(name)
		require.True(t, ok, name)
		assert.True(t, spec.Agents, name)
		assert.Equal(t, app.OperationForkPerInstance, spec.Fork, name)
		assert.NotEqual(t, app.OperationEffectConsequential, spec.Effect, name)
	}
	for _, name := range []string{opGetState, opDescribeResult, opSampleRows} {
		spec, ok := c.Lookup(name)
		require.True(t, ok, name)
		assert.True(t, spec.Agents, name)
		assert.Equal(t, app.OperationForkReadShared, spec.Fork, name)
	}
	spec, ok := c.Lookup(opPublishResult)
	require.True(t, ok)
	assert.Equal(t, app.OperationEffectConsequential, spec.Effect)
	assert.NotEqual(t, app.OperationForkPerInstance, spec.Fork, "what leaves the window is not a sub-run's to make")
}
