package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// The status a window's Window menu carries names the mode a task works in
// there and what waits on the person, and is empty where no task works; a
// window a task left has an item and no status.
func TestWindowStatusSaysWhatWorksInAWindow(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	ch := r.svc.Chrome()
	status, items := ch.WindowStatus(8)
	assert.Empty(t, status)
	assert.False(t, items)
	status, items = ch.WindowStatus(7)
	assert.Contains(t, status, "agent · suggest")
	assert.NotContains(t, status, "proposals")
	assert.True(t, items)

	r.call(g, "q", "get_text", "{}")
	r.host.frame(7)
	require.Equal(t, "proposed", r.call(g, "w", "set_text", `{"text":"x"}`).Phase)
	status, _ = ch.WindowStatus(7)
	assert.Contains(t, status, "agent · suggest · proposals 1")

	take, reset := egui2test.InstallTracing()
	t.Cleanup(reset)
	ch.RenderWindowItems(7, c.NewWidgetIdStack())
	assert.NotEmpty(t, take())

	ctx := context.Background()
	r = newRig(t, true)
	ch = r.svc.Chrome()
	lg, err := r.cli.Request(ctx, GrantRequest{Launches: []GrantLaunch{{App: "doc", Mode: ModeAct, Count: 1}}})
	require.NoError(t, err)
	got, err := r.cli.Launch(ctx, lg.Handle, "l", "doc", "", nil)
	require.NoError(t, err)
	require.NoError(t, r.cli.Stop(ctx, lg.Handle))
	status, items = ch.WindowStatus(got.Instance)
	assert.Empty(t, status)
	assert.True(t, items, "the menu says which task left the window")
	ch.RenderWindowItems(got.Instance, c.NewWidgetIdStack())
	assert.Equal(t, 1, egui2test.CountSent(take(), c.FuncProcIdLabel))
}
