package windowhost

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
)

// The started row names who opened the window: the host before the first
// frame, the person after it, and an agent or an app where one asked.
func TestAWindowRecordsWhoOpenedIt(t *testing.T) {
	reg, _ := mkRegistryWithSingleton(t, "test.a")
	h := NewInst(t.Context(), reg, zerolog.Nop())
	facts := factsstore.NewInMemoryFactsStore()
	h.SetAudit("run", facts)
	open := func(f func() error) (by factsstore.OpenerE, from app.AppIdT) {
		require.NoError(t, f())
		rows := facts.Lifecycles()
		row := rows[len(rows)-1]
		require.Equal(t, factsstore.AppLifecyclePhaseStarted, row.Phase)
		return row.Opener, row.OpenerApp
	}
	plain := func() error { _, err := h.Open("test.a"); return err }

	by, from := open(plain)
	assert.Equal(t, factsstore.OpenerHost, by, "no frame was drawn yet")
	assert.Empty(t, from)
	h.renderGoroutine.Store(1)
	by, _ = open(plain)
	assert.Equal(t, factsstore.OpenerPerson, by)
	by, _ = open(func() error { return h.OpenNewApp("test.a") })
	assert.Equal(t, factsstore.OpenerPerson, by)
	by, from = open(func() error { _, err := h.OpsOpen("test.a", "", nil); return err })
	assert.Equal(t, factsstore.OpenerAgent, by)
	assert.Empty(t, from)
	by, from = open(func() error { _, err := h.OpsOpenFrom("test.reader", "test.a", "", nil); return err })
	assert.Equal(t, factsstore.OpenerApp, by)
	assert.EqualValues(t, "test.reader", from)
}
