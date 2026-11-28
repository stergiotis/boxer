package play

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/play/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appletstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/httpegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexsummary"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
)

// setupPlayWithCaps wires bus + fsbroker + persist + a per-app bus
// client carrying the manifest-declared caps + the host-injected
// persist cap, then constructs PlayApp with the caps already attached.
// Mirrors capdemo's setupApp test fixture.
func setupPlayWithCaps(t *testing.T) (inst *PlayApp, fsSvc *fsbroker.Service, cleanup func()) {
	return setupPlayWithCapsTimeout(t, 2*time.Second)
}

// setupPlayWithCapsTimeout is setupPlayWithCaps with the transport's default
// request wait as a parameter, so a test can make that default deliberately
// too short and prove the picker path does not rely on it.
func setupPlayWithCapsTimeout(t *testing.T, busTimeout time.Duration) (inst *PlayApp, fsSvc *fsbroker.Service, cleanup func()) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	bus.SetRequestTimeout(busTimeout)
	fs, err := fsbroker.NewService(bus, zerolog.Nop())
	require.NoError(t, err)
	ps, err := persist.NewService(bus, zerolog.Nop(), persist.NewMemoryBackend())
	require.NoError(t, err)

	id := app.AppIdT("github.com/stergiotis/boxer/apps/play")
	// The MANIFEST's own caps, not a hand-copy of them. A copy drifts, and it
	// drifted in exactly the direction that matters: it kept granting
	// runtime.fs.handle.> after the manifest stopped declaring it, so the round-trip
	// test below would have gone on passing on an authority the real app no
	// longer has. Only the host-injected persist cap is added, because the
	// windowhost derives that one from PersistedKeys rather than the manifest.
	caps := append([]app.SubjectFilter(nil), (&PlayLauncher{}).Manifest().Caps...)
	caps = append(caps, app.SubjectFilter{
		Pattern:   persist.SubjectPrefix + id.DerivedAlias() + ".>",
		Direction: app.CapDirectionPub,
		Reason:    "test fixture: persist auto-inject",
	})
	busC := bus.NewClient(id, caps)
	storage, err := persist.NewClient(busC, id.DerivedAlias())
	require.NoError(t, err)

	graph := newLiveQueryGraph(nil, memory.NewGoAllocator(), 10)
	inst = NewPlayApp(nil, graph, "-- initial", nil)
	inst.SetCapabilities(t.Context(), busC, storage, zerolog.Nop())

	fsSvc = fs
	cleanup = func() {
		fs.Close()
		ps.Close()
	}
	return
}

func TestPlayApp_LoadFromPicker_RoundTrip(t *testing.T) {
	inst, fsSvc, cleanup := setupPlayWithCaps(t)
	defer cleanup()

	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sample.sql")
	require.NoError(t, os.WriteFile(tmpFile, []byte("SELECT 42 AS hello"), 0600))

	done := make(chan struct{})
	go func() {
		inst.loadFromPicker()
		close(done)
	}()

	// Resolve the pending dialog from the main goroutine — simulates
	// the carousel's picker bridge.
	var reqId string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending := fsSvc.Pending()
		if len(pending) == 1 {
			reqId = pending[0].Id
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.NotEmpty(t, reqId)
	_, err := fsSvc.Resolve(reqId, tmpFile)
	require.NoError(t, err)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loadFromPicker did not finish within 2s of Resolve")
	}

	inst.pickMu.Lock()
	assert.False(t, inst.pickInFlight, "busy must clear at end of loadFromPicker")
	inst.pickMu.Unlock()
	assert.True(t, inst.problems.Snapshot().Source(problemSourceLoad).Empty())

	// The goroutine only stashes; the buffer lands on the render thread at the
	// next frame top (consumePickedSql) — inst.sql is render-thread-only, so
	// the goroutine assigning it directly would race a concurrent frame.
	inst.consumePickedSql()
	assert.Equal(t, "SELECT 42 AS hello", inst.sql, "editor buffer must be replaced with file contents")
}

func TestPlayApp_LoadFromPicker_NilBus_NoOp(t *testing.T) {
	graph := newLiveQueryGraph(nil, memory.NewGoAllocator(), 10)
	inst := NewPlayApp(nil, graph, "-- initial", nil)
	// No SetCapabilities call → inst.bus stays nil.

	inst.loadFromPicker() // must not panic
	assert.Equal(t, "-- initial", inst.sql)
}

func TestPlayApp_RestorePersistedSql_ReadsALegacyValue(t *testing.T) {
	// The one-release read bridge (ADR-0148 §SD8): nothing writes the key
	// any more, so the test writes it the way a pre-workingset session
	// left it and asserts a fresh app still finds it.
	inst, _, cleanup := setupPlayWithCaps(t)
	defer cleanup()
	require.NoError(t, inst.storage.Set(t.Context(), persistKeyLastSql, []byte("SELECT 1 AS persisted")))

	inst2 := NewPlayApp(nil, newLiveQueryGraph(nil, memory.NewGoAllocator(), 10), "-- default", nil)
	inst2.SetCapabilities(t.Context(), inst.bus, inst.storage, zerolog.Nop())
	inst2.RestorePersistedSql()
	assert.Equal(t, "SELECT 1 AS persisted", inst2.sql,
		"Restore must replace default with the persisted value")
}

func TestPlayApp_RestorePersistedSql_NilStorage_NoOp(t *testing.T) {
	graph := newLiveQueryGraph(nil, memory.NewGoAllocator(), 10)
	inst := NewPlayApp(nil, graph, "-- initial", nil)
	// No SetCapabilities → inst.storage stays nil.
	inst.RestorePersistedSql()
	assert.Equal(t, "-- initial", inst.sql, "Restore is a no-op when storage is nil")
}

func TestPlayApp_RestorePersistedSql_EmptyValue_KeepsDefault(t *testing.T) {
	inst, _, cleanup := setupPlayWithCaps(t)
	defer cleanup()
	// Storage has nothing set yet — Restore should leave inst.sql alone.
	original := inst.sql
	inst.RestorePersistedSql()
	assert.Equal(t, original, inst.sql)
}

func TestManifest_DeclaresFsAndPersist(t *testing.T) {
	m := (&PlayLauncher{}).Manifest()
	// Ten declared Caps: fs dialog + chlocalbroker pool for the time-range
	// evaluator + runtime.windowhost.open for the Save-as-applet launch (ADR-0135
	// §SD7) + runtime.adhoc.publish for the timeseries fixture lab (ADR-0163 §SD7) +
	// runtime.adhoc.resolve and runtime.adhoc.event.> for a launched window that follows
	// dataset aliases (ADR-0240 §SD7) + runtime.clipboard.write for the Copy buttons
	// + the regex explorer's own chlocalbroker pool, which gloss/regexp's
	// block face embeds. The applet-store save cap moved
	// out with the O4 authoring form (now apps/sqlappletcreator); the
	// runtime.fs.handle.> wildcard came out once the broker's dynamic per-handle
	// grant was shown to be sufficient.
	//
	// The count is asserted on purpose: a capability is an authority this app
	// is granted, so adding one has to be a deliberate edit here rather than
	// something that rides along with a feature.
	//
	// Three more open ad-hoc bundles (ADR-0288 §SD4): runtime.adhoc.bundle.resolve
	// and runtime.adhoc.bundle.event.> for a window that follows one, and
	// runtime.keelson.query.adhoc_bundles for list_bundles. The Model tab's
	// runtime.llm.complete and runtime.keelson.query.sql_passes left with the tab
	// (ADR-0254, Updates 2026-10-07). runtime.adhoc.bundle.publish for
	// publish_result and the Publish menu, runtime.adhoc.read for the column values
	// list_bundles shows (ADR-0288 §SD4, §SD5). runtime.task.> for the query runs,
	// write runs, projector, vector-field builds and publishes the window
	// starts, which run as keelson tasks owned by it. runtime.externaledit.offer,
	// .wait and .close for the Editor's buffer handed to the host's editor
	// app (the window open is the applet creator's). runtime.audio.out.open for the
	// audio/wav gloss's play button (ADR-0372). runtime.sessiondata.define,
	// .prepare, .release, .list, .drop, .open, .handover and .claim for
	// session data sets (ADR-0406): keep_as and the Data sets tab define,
	// runs read, list_datasets lists, drop_dataset drops, a window opens its
	// own data session and hands it to a window Open in play opens.
	// runtime.adhoc.expose, .expose.revoke and .expose.list for exposing an
	// ad-hoc dataset to programs on this machine (ADR-0407, proposed):
	// expose_dataset, revoke_exposure, list_datasets and the Data sets tab.
	// runtime.link.follow and runtime.link.describe for a boxer: link clicked
	// in a cell, the docs, a snippet or the definition, and its hover
	// (ADR-0409).
	require.Len(t, m.Caps, 32)
	patterns := make([]string, 0, len(m.Caps))
	for _, cap := range m.Caps {
		patterns = append(patterns, cap.Pattern)
	}
	assert.Contains(t, patterns, fsbroker.SubjectDialogRead)
	// No static runtime.fs.handle.> — the broker grants the narrow runtime.fs.handle.{uuid}.>
	// when the USER approves the picker and revokes it on close, so the
	// wildcard would only convert a per-file, revocable grant into standing
	// authority over every handle. TestPlayApp_LoadFromPicker_RoundTrip runs
	// on exactly these caps, which is what shows it is unnecessary.
	for _, cap := range m.Caps {
		assert.NotContains(t, cap.Pattern, fsbroker.HandleSubjectPrefix,
			"handle caps are granted dynamically, never declared")
	}
	assert.Contains(t, patterns, "runtime.ch.local.exec."+timerangepicker.PoolName)
	assert.Contains(t, patterns, windowopen.OpenSubject)
	assert.Contains(t, patterns, applink.FollowSubject)
	assert.Contains(t, patterns, applink.DescribeSubject)
	assert.Contains(t, patterns, adhocdata.SubjectPublish)
	assert.Contains(t, patterns, adhocdata.SubjectBundleResolve)
	assert.Contains(t, patterns, adhocdata.SubjectBundleEventAll)
	assert.Contains(t, patterns, adhocdata.SubjectResolve)
	assert.Contains(t, patterns, adhocdata.SubjectEventAll)
	// runtime.clipboard.write — the Definition pane's per-fence Copy buttons and
	// gloss/taggedid's block face both request it. It was missing until
	// 2026-08-16, which made those Copy buttons render and then be denied;
	// CanCopy gates the affordance on the bus, not on the grant, so an
	// undeclared cap fails silently. Declared, it is audited on every use.
	assert.Contains(t, patterns, clipboardbroker.SubjectWrite)
	// The regex explorer's pool, separate from the time-range evaluator's:
	// each consumer gets an isolated chlocalbroker pool, and the widget that
	// embeds the explorer (gloss/regexp's block face) carries no manifest of
	// its own, so the grant has to be declared here or every tab in the
	// inspector window is denied.
	assert.Contains(t, patterns, regexsummary.ChLocalCapPattern)
	assert.NotContains(t, patterns, appletstore.SubjectSave)
	// The basemap's tile destination (ADR-0262): the map panes fetch
	// through the host, never over a socket of their own.
	assert.Contains(t, patterns, httpegress.Subject(basemap.Destination))
	// PersistedKeys → host-injected runtime.persist.play.> cap. Both keys
	// are read-only now (ADR-0148 §SD8): the buffers are saved as a
	// workingset record, and the cap is what the one-release read bridge
	// needs. Drop the keys and this assertion when the bridge retires.
	require.Len(t, m.PersistedKeys, 2)
	assert.Contains(t, m.PersistedKeys, persistKeyLastSql)
	assert.Contains(t, m.PersistedKeys, persistKeyTimelineBandsSql)
	// Workingset participation (§SD7) requires a launch kind.
	assert.True(t, m.Workingset)
	assert.Equal(t, launchcfg.Kind, m.LaunchKind)
	require.NoError(t, m.Validate())
}

// TestRegisteredAsFactory pins the half of workingset participation the
// manifest cannot state (ADR-0148 §SD4): a singleton registration hands one
// instance to every window, and a config — a restored record included — is
// delivered at the Mount that runs once per instance, so play must mint one
// instance per Open. The registration mode is what keelson('apps').registration
// reports.
func TestRegisteredAsFactory(t *testing.T) {
	for _, r := range app.DefaultRegistry.Registrations() {
		if r.Manifest.Id != AppId {
			continue
		}
		assert.False(t, r.Singleton, "play declares a workingset, so each window needs its own instance")
		return
	}
	t.Fatalf("play is not in the default registry; its init() should have registered %s", AppId)
}

// TestPlayApp_LoadFromPicker_OutlastsTheTransportDefault is the regression
// guard on a defect the round-trip test above could not see, because it
// resolves the dialog immediately: runtime.fs.dialog.read is answered when somebody
// finishes choosing in a file picker, and the bus transport's own default is
// far shorter than that. Under it the load failed with "request timeout" while
// the picker was still on screen.
//
// The default is set deliberately tiny here and the dialog held well past it.
// A picker path that waits the transport default fails; one that asks for
// fsbroker.DialogTimeout does not.
func TestPlayApp_LoadFromPicker_OutlastsTheTransportDefault(t *testing.T) {
	inst, fsSvc, cleanup := setupPlayWithCapsTimeout(t, 40*time.Millisecond)
	defer cleanup()

	tmpFile := filepath.Join(t.TempDir(), "slow.sql")
	require.NoError(t, os.WriteFile(tmpFile, []byte("SELECT 'picked late'"), 0600))

	done := make(chan struct{})
	go func() {
		inst.loadFromPicker()
		close(done)
	}()

	var reqId string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := fsSvc.Pending(); len(pending) == 1 {
			reqId = pending[0].Id
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	require.NotEmpty(t, reqId)

	// Stand in for a person reading the dialog: far longer than the transport
	// default, far shorter than what the picker path asks for.
	time.Sleep(300 * time.Millisecond)
	_, err := fsSvc.Resolve(reqId, tmpFile)
	require.NoError(t, err)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loadFromPicker did not finish after a slow Resolve")
	}

	assert.True(t, inst.problems.Snapshot().Source(problemSourceLoad).Empty(), "a dialog answered slowly is not an error")
}
