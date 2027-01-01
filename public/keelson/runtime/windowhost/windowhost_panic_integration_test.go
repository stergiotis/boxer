//go:build integration

package windowhost_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	"github.com/stergiotis/boxer/public/thestack/imzero2/application"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
)

type livePanickyApp struct {
	manifest    app.Manifest
	panicOnStep int
	frames      int
}

func (inst *livePanickyApp) Manifest() app.Manifest          { return inst.manifest }
func (inst *livePanickyApp) Mount(app.MountContextI) error   { return nil }
func (inst *livePanickyApp) Unmount(app.MountContextI) error { return nil }
func (inst *livePanickyApp) Frame(fc app.FrameContextI) error {
	inst.frames++
	if inst.panicOnStep > 0 && inst.frames == inst.panicOnStep {
		// Emit unbalanced containers, a leaked deferred-block capture, a pushed
		// widget id, an unconsumed PrepareStr, and a databinding before panicking.
		c.Horizontal().Send()
		c.ScrollArea().Vscroll(true).Send()
		c.Label("Live doomed payload").Send()
		var dummy bool
		c.CurrentApplicationState.StateManager.AddR10Databinding(0x777777, &dummy)
		fc.Ids().PushIdToStack(0xfeedface)
		fc.Ids().PrepareStr("live-unconsumed")
		if f := typed.GetCurrentFffiVar(); f != nil {
			f.BeginCapture(new(bytes.Buffer), binary.LittleEndian)
		}
		panic("live mid-frame panic")
	}
	for range c.Horizontal().KeepIter() {
		c.Label("Live healthy frame").Send()
	}
	return nil
}

func findHeadlessClient(t *testing.T) (path string) {
	t.Helper()
	if env := os.Getenv("IMZERO2_CLIENT_BINARY"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	wd, err := os.Getwd()
	require.NoError(t, err)
	root, err := hostfonts.FindRepoRoot(wd)
	if err != nil {
		t.Skipf("cannot find repo root for headless client: %v", err)
	}
	for _, hostDir := range []string{"headless_mesh", "headless-soft", "headless"} {
		for _, profile := range []string{"dist", "release", "debug"} {
			cand := filepath.Join(root, "rust", "imzero2", "target", hostDir, profile, "imzero2")
			if st, sErr := os.Stat(cand); sErr == nil && !st.IsDir() {
				return cand
			}
		}
	}
	t.Skip("no headless Rust imzero2 client binary built (run rust/imzero2/build_rust_headless_mesh.sh)")
	return ""
}

// Exercises Mid-Frame panic isolation (ADR-0448) end-to-end against a real
// headless Rust imzero2 client: one window opens raw unclosed containers, a
// capture scope, and an unconsumed id prepare before panicking on frame 3,
// while a sibling window continues rendering and the client completes every
// subsequent StateManager.Sync round trip cleanly, followed by ReloadFaulted.
func TestLiveHeadlessClientSurvivesMidFramePanicAndReload(t *testing.T) {
	clientBin := findHeadlessClient(t)

	reg := app.NewRegistry()
	var createdBad []*livePanickyApp
	badM := app.Manifest{
		Id:      "test.live.panicky",
		Version: "0.1.0",
		Display: "Live Panicky",
		Summary: "Panics mid-frame for isolation integration test",
		Topics:  []app.TopicT{app.TopicRuntime},
		Surface: app.SurfaceWindowed,
	}
	require.NoError(t, reg.RegisterFactory(badM, func() (app.AppI, error) {
		panicAt := 0
		if len(createdBad) == 0 {
			panicAt = 3
		}
		inst := &livePanickyApp{manifest: badM, panicOnStep: panicAt}
		createdBad = append(createdBad, inst)
		return inst, nil
	}))
	goodM := app.Manifest{
		Id:      "test.live.healthy",
		Version: "0.1.0",
		Display: "Live Healthy",
		Summary: "Renders continuously beside a panicking sibling",
		Topics:  []app.TopicT{app.TopicRuntime},
		Surface: app.SurfaceWindowed,
	}
	good := &livePanickyApp{manifest: goodM}
	require.NoError(t, reg.Register(good))

	host := windowhost.NewInst(t.Context(), reg, zerolog.Nop())
	badKey, err := host.Open(badM.Id)
	require.NoError(t, err)
	goodKey, err := host.Open(goodM.Id)
	require.NoError(t, err)

	cfg := &application.Config{
		ClientBinary:  clientBin,
		DiscoverFonts: false,
		ImZeroSkiaClientConfig: &application.ImZeroClientConfig{
			AppTitle:                "panic-isolation-test",
			InitialMainWindowWidth:  "1000",
			InitialMainWindowHeight: "700",
			Vsync:                   "off",
		},
	}
	unm := runtime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	imApp := application.NewApplication(cfg, unm)
	prevFffi := typed.GetCurrentFffiVar()
	t.Cleanup(func() {
		if prevFffi != nil {
			typed.SetCurrentFffiVar(prevFffi)
		} else {
			typed.ResetCurrentFffiVar()
		}
	})
	imApp.FffiEstablishedHandler = func(fffi *runtime.Fffi2[*runtime.Unmarshaller]) error {
		typed.SetCurrentFffiVar(fffi)
		return nil
	}
	imApp.BeforeFirstFrameInitHandler = func() error { return nil }

	ids := c.NewWidgetIdStack()
	frameNum := 0
	var reloadedKey windowhost.WindowKeyT
	var sawBadGeomAfterFault bool
	var sawGoodGeomAfterFault bool
	var sawReloadedGeom bool

	imApp.RenderLoopHandler = func() error {
		frameNum++
		c.RequestRepaint()
		c.CurrentApplicationState.StartServersideFrame()
		defer c.CurrentApplicationState.FinishServersideFrame()

		ids.Reset()
		if err := host.Frame(ids); err != nil {
			return err
		}
		if frameNum == 6 {
			// After several full Sync round trips post-panic, check that the
			// Rust client reported live geometry for BOTH windows.
			for _, info := range host.WindowInfos() {
				if info.Key == badKey && info.Geom.Shown && !info.FaultedSince.IsZero() {
					sawBadGeomAfterFault = true
				}
				if info.Key == goodKey && info.Geom.Shown && info.FaultedSince.IsZero() {
					sawGoodGeomAfterFault = true
				}
			}
			rk, rErr := host.ReloadFaulted(badKey)
			if rErr != nil {
				return rErr
			}
			reloadedKey = rk
		}
		if frameNum == 10 {
			for _, info := range host.WindowInfos() {
				if info.Key == reloadedKey && info.Geom.Shown && info.FaultedSince.IsZero() {
					sawReloadedGeom = true
				}
			}
			imApp.Shutdown()
		}
		return nil
	}

	require.NoError(t, imApp.Launch())
	defer imApp.CloseAll()
	require.NoError(t, imApp.Run())

	assert.Equal(t, 10, frameNum, "client must complete all 10 Sync round trips without disconnecting or panicking")
	assert.True(t, sawBadGeomAfterFault, "faulted window must keep rendering its fault card on the live client")
	assert.True(t, sawGoodGeomAfterFault, "healthy sibling window must keep rendering on the live client")
	assert.True(t, sawReloadedGeom, "reloaded window must render cleanly on the live client")
	require.Len(t, createdBad, 2)
	assert.Equal(t, 3, createdBad[0].frames, "first instance must stop framing after panicking on frame 3")
	assert.GreaterOrEqual(t, createdBad[1].frames, 3, "reloaded fresh instance must render on subsequent frames")
	assert.Equal(t, 10, good.frames, "healthy sibling must render on every frame")
}
