package hostboot

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/launcher"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
)

// The host's client reaches the launcher's own keys through the persist
// service: a filter stored by an earlier host is on the list before the first
// frame.
func TestBootLauncherSettingsRestoresTheStoredFilters(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	backend := persist.NewMemoryBackend()
	svc, err := persist.NewService(bus, zerolog.Nop(), backend)
	require.NoError(t, err)
	defer svc.Close()
	m, ok := app.LookupManifest(launcher.ManifestId)
	require.True(t, ok)
	require.Len(t, m.PersistedKeys, 1)
	require.NoError(t, backend.Set(t.Context(), persist.StorageRef{Alias: m.SubjectAlias(), AppId: m.Id}, m.PersistedKeys[0],
		[]byte(`{"version":1,"hiddenKinds":["demo"]}`)))

	rt := &Runtime{ctx: t.Context(), Bus: bus, Persist: svc}
	rt.opts.Log = zerolog.Nop()
	lchr := launcher.New(app.DefaultRegistry, nil, nil, zerolog.Nop())
	rt.bootLauncherSettings(lchr, app.DefaultRegistry)
	assert.True(t, lchr.Filtered())
	require.Len(t, rt.cleanups, 1)
	rt.cleanups[0](t.Context())

	rt = &Runtime{ctx: t.Context(), Bus: bus}
	lchr = launcher.New(app.DefaultRegistry, nil, nil, zerolog.Nop())
	rt.bootLauncherSettings(lchr, app.DefaultRegistry)
	assert.False(t, lchr.Filtered(), "without the persist service nothing is restored")
}
