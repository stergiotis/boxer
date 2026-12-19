package apptest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

type minimalApp struct {
	m         app.Manifest
	mounted   bool
	frames    int
	unmounted bool
}

func (a *minimalApp) Manifest() app.Manifest            { return a.m }
func (a *minimalApp) Mount(ctx app.MountContextI) error { a.mounted = true; return nil }
func (a *minimalApp) Frame(ctx app.FrameContextI) error {
	a.frames++
	c.Label("Hello").Send()
	return nil
}
func (a *minimalApp) Unmount(ctx app.MountContextI) error { a.unmounted = true; return nil }

func TestMountAndFrameContextAndHeadless(t *testing.T) {
	id := app.AppIdT("github.com/stergiotis/boxer/public/keelson/runtime/apptest/fixture")
	mc := apptest.MountContext(t, id)
	assert.Equal(t, id, mc.AppId())
	assert.NoError(t, app.ContextOf(mc).Err())

	fc := apptest.FrameContext(t, id)
	assert.Equal(t, id, fc.AppId())

	m := app.Manifest{
		Id:      id,
		Display: "Fixture",
		Summary: "Exercise apptest headless helpers",
		Topics:  []app.TopicT{app.TopicRuntime},
		Kind:    app.KindDemo,
		Surface: app.SurfaceWindowed,
	}
	apptest.ManifestOK(t, m)

	reg := app.NewRegistry()
	inst := &minimalApp{m: m}
	if err := reg.RegisterFactory(m, func() (app.AppI, error) { return inst, nil }); err != nil {
		t.Fatalf("register factory: %v", err)
	}
	apptest.FrameHeadless(t, reg, id, apptest.FrameOpts{})
	assert.True(t, inst.mounted)
	assert.GreaterOrEqual(t, inst.frames, 2)
	assert.True(t, inst.unmounted)
}
