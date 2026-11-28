package opsdemo

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

func TestTheCatalogRegisters(t *testing.T) {
	require.NoError(t, manifest.Operations.Validate())
	m, ok := app.LookupManifest(AppId)
	require.True(t, ok)
	require.NotNil(t, m.Operations)
	for _, name := range []string{opGetState, opSetNote, opSetLevel, opClearNote, opCopyNote} {
		spec, found := m.Operations.Lookup(name)
		require.True(t, found, name)
		assert.True(t, spec.Agents, name)
	}
}

// TestACopyWithoutABusIsAnEvent: a copy that cannot go through lands on the
// board as an event, a repeat raises its count, and a dismiss removes it.
func TestACopyWithoutABusIsAnEvent(t *testing.T) {
	inst := newApp()
	inst.problems = problems.NewBoard("test", 0, zerolog.Nop())
	inst.copyNote()
	inst.copyNote()
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "no_bus", e.Code)
	assert.Equal(t, problems.LifeEvent, e.Life)
	assert.Equal(t, uint32(2), e.Count)
	assert.True(t, inst.problems.Dismiss(e.Id))
	assert.True(t, inst.problems.Snapshot().Empty())
}
