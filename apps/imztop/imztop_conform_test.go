package imztop

import (
	"errors"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConforms runs the conformance kit (apptest, ADR-0396 §8): the manifest
// registers as it is, the help book is sound and names every operation and
// resource, an instance serves the declared catalog, and the window mounts,
// draws two frames headless with no id used twice, and unmounts.
func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}

// TestEveryPanelAndMenuDraws: the window over the tour's samples, live, frozen,
// under parents and filtered to nothing, and over a sample no collector wrote
// to, uses no id twice. A dock draws the body of a hidden tab as well.
func TestEveryPanelAndMenuDraws(t *testing.T) {
	t.Cleanup(egui2test.Install())
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	t.Cleanup(func() { c.OnIdViolation(prev) })
	feed, err := NewSampler(SamplerOptions{}, nil)
	require.NoError(t, err)
	for n := range int64(5) {
		b := synthBundle(n)
		feed.onBundle(&b)
	}
	require.NotEmpty(t, feed.Latest().Procs)

	inst := newApp()
	inst.ids = c.NewWidgetIdStack()
	for _, tc := range []struct {
		filter       string
		frozen, tree bool
		snap         *PublishedSnapshot
	}{
		{snap: feed.Latest()}, {snap: feed.Latest(), tree: true}, {snap: feed.Latest(), frozen: true, filter: "matches-no-process"},
		{snap: &PublishedSnapshot{Errors: map[sysmsnap.Domain]error{sysmsnap.DomainGPU: errors.New("no driver")}}}, {},
	} {
		c.CurrentApplicationState.StateManager.ScriptReset()
		inst.setProcFilter(tc.filter)
		inst.procView.Tree = tc.tree
		inst.renderApp(tc.snap, &fakeSampler{snap: tc.snap, paused: tc.frozen})
		inst.RenderMenus(nil)
	}
	assert.Empty(t, violations)
}

// TestDiskTotalsCountATransferOnce: a loop device's file is on another device,
// so the total leaves it out, unless loop devices are all there is.
func TestDiskTotalsCountATransferOnce(t *testing.T) {
	disk := func(name string, read uint64) sysmsnap.BlockDevice {
		return sysmsnap.BlockDevice{Name: name, ReadBytesPerSec: read}
	}
	read, _ := sumDiskIO(&sysmsnap.DiskSnapshot{BlockDevices: []sysmsnap.BlockDevice{
		disk("dm-1", 70), disk("loop3", 5), disk("nvme0n1p2", 7)}})
	assert.Equal(t, 77.0, read)
	read, _ = sumDiskIO(&sysmsnap.DiskSnapshot{BlockDevices: []sysmsnap.BlockDevice{disk("loop0", 70), disk("loop1", 3)}})
	assert.Equal(t, 73.0, read)
}
