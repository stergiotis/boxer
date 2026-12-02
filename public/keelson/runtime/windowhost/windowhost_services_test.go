package windowhost

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// claimLog is a service host that records what the window host asked.
type claimLog struct {
	calls  []string
	refuse map[app.AppIdT]error
}

func (inst *claimLog) Claim(id app.AppIdT, claim string) (err error) {
	if err = inst.refuse[id]; err != nil {
		inst.calls = append(inst.calls, "refused "+string(id)+" "+claim)
		return
	}
	inst.calls = append(inst.calls, "claim "+string(id)+" "+claim)
	return
}

func (inst *claimLog) Release(id app.AppIdT, claim string) {
	inst.calls = append(inst.calls, "release "+string(id)+" "+claim)
}

func needy(id app.AppIdT, needs ...app.AppIdT) (m app.Manifest) {
	m = mkManifest(id)
	m.NeedsServices = needs
	return
}

// A window claims the services its manifest names when it opens, under the
// service host's "window:<key>", and releases them at its closing edge
// (ADR-0414 §SD3).
func TestAWindowClaimsTheServicesItNeedsWhileItIsOpen(t *testing.T) {
	reg := app.NewRegistry()
	m := needy("test.needy", "svc.a", "svc.b")
	require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) { return &valueApp{manifest: m}, nil }))
	plain := mkManifest("test.plain")
	require.NoError(t, reg.RegisterFactory(plain, func() (app.AppI, error) { return &valueApp{manifest: plain}, nil }))
	h := NewInst(t.Context(), reg, zerolog.Nop())
	log := &claimLog{}
	h.SetServiceClaims(log)

	_, err := h.Open("test.plain")
	require.NoError(t, err)
	assert.Empty(t, log.calls, "an app that names no service claims none")

	k1, err := h.Open("test.needy")
	require.NoError(t, err)
	k2, err := h.Open("test.needy")
	require.NoError(t, err)
	c1, c2 := serviceClaim(k1), serviceClaim(k2)
	assert.NotEqual(t, c1, c2, "each window claims under its own key")
	assert.Equal(t, []string{"claim svc.a " + c1, "claim svc.b " + c1, "claim svc.a " + c2, "claim svc.b " + c2}, log.calls)

	log.calls = nil
	h.Close(k1, "test")
	h.reapClosed()
	assert.Equal(t, []string{"release svc.a " + c1, "release svc.b " + c1}, log.calls, "the first window's claims only")

	log.calls = nil
	h.ReapAll(t.Context(), "shutdown")
	assert.Equal(t, []string{"release svc.a " + c2, "release svc.b " + c2}, log.calls)
}

// A need the service host refuses never refuses the window, and is not
// released: it was not claimed.
func TestAnUnmetNeedDoesNotRefuseTheWindow(t *testing.T) {
	reg := app.NewRegistry()
	m := needy("test.needy", "svc.denied", "svc.ok")
	require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) { return &valueApp{manifest: m}, nil }))
	h := NewInst(t.Context(), reg, zerolog.Nop())
	log := &claimLog{refuse: map[app.AppIdT]error{"svc.denied": errors.New("the deny predicate names this service")}}
	h.SetServiceClaims(log)

	key, err := h.Open("test.needy")
	require.NoError(t, err)
	c := serviceClaim(key)
	assert.Equal(t, "window:"+uitoa(uint64(key)), c, "the service host's claim name")
	assert.Equal(t, []string{"refused svc.denied " + c, "claim svc.ok " + c}, log.calls)

	log.calls = nil
	h.Close(key, "test")
	h.reapClosed()
	assert.Equal(t, []string{"release svc.ok " + c}, log.calls)
}

// A host without a service host opens the window all the same.
func TestWithoutAServiceHostTheWindowStillOpens(t *testing.T) {
	reg := app.NewRegistry()
	m := needy("test.needy", "svc.a")
	require.NoError(t, reg.RegisterFactory(m, func() (app.AppI, error) { return &valueApp{manifest: m}, nil }))
	h := NewInst(t.Context(), reg, zerolog.Nop())
	key, err := h.Open("test.needy")
	require.NoError(t, err)
	h.Close(key, "test")
	h.reapClosed()
	assert.Empty(t, h.OpenWindows())
}

func uitoa(v uint64) (s string) {
	if v == 0 {
		return "0"
	}
	for v > 0 {
		s = string(rune('0'+v%10)) + s
		v /= 10
	}
	return
}
