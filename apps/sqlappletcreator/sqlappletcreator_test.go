package sqlappletcreator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/sqlappletcreator/appletcreatecfg"
	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appletstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// fakeSaveBus captures the runtime.applet.store.save request the creator makes and
// answers with a canned reply or transport error.
type fakeSaveBus struct {
	mu         sync.Mutex
	gotSubject string
	gotPayload []byte
	reply      appletstore.SaveReply
	err        error
}

var _ app.BusI = (*fakeSaveBus)(nil)

func (f *fakeSaveBus) Publish(subject string, payload []byte) (err error) { return }
func (f *fakeSaveBus) Subscribe(subject string, handler app.MsgHandlerFunc) (unsubscribe func(), err error) {
	return
}

func (f *fakeSaveBus) Request(ctx context.Context, subject string, payload []byte) (reply []byte, err error) {
	f.mu.Lock()
	f.gotSubject = subject
	f.gotPayload = append([]byte(nil), payload...)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return appletstore.EncodeSaveReply(f.reply)
}

func TestMountSeedsFromLaunchConfig(t *testing.T) {
	raw, err := buscodec.Encode(appletcreatecfg.AppletCreate{
		Sql:      "SELECT 42",
		Endpoint: appletcreatecfg.EndpointIntrospection,
	})
	require.NoError(t, err)

	inst := &App{}
	mc := app.NewStaticMountContext(appletcreatecfg.AppId, zerolog.Nop(), nil, nil, nil)
	mc.SetLaunchConfig(raw)
	require.NoError(t, inst.Mount(mc))

	assert.Equal(t, "SELECT 42", inst.sql)
	assert.Equal(t, appletcreatecfg.EndpointIntrospection, inst.endpoint)
}

func TestMountPlainOpenLeavesBufferEmpty(t *testing.T) {
	inst := &App{}
	mc := app.NewStaticMountContext(appletcreatecfg.AppId, zerolog.Nop(), nil, nil, nil)
	require.NoError(t, inst.Mount(mc))
	assert.Empty(t, inst.sql)
	assert.Empty(t, inst.endpoint)
}

func TestMountRejectsGarbageConfig(t *testing.T) {
	// The host validated the kind at the boundary, so a decode failure here is
	// a real defect — a failed mount, never a silently empty buffer (§SD4).
	inst := &App{}
	mc := app.NewStaticMountContext(appletcreatecfg.AppId, zerolog.Nop(), nil, nil, nil)
	mc.SetLaunchConfig([]byte{0x01, 0x02, 0x03, 0x04})
	err := inst.Mount(mc)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode launch config")
}

func TestSubmitComposesAndSaves(t *testing.T) {
	bus := &fakeSaveBus{reply: appletstore.SaveReply{OK: true, Class: "read"}}
	inst := &App{
		bus:      bus,
		log:      zerolog.Nop(),
		sql:      "SELECT 1",
		slug:     "my-applet",
		title:    "My Applet",
		summary:  "Count the things this applet counts",
		icon:     "🧩",
		endpoint: appletcreatecfg.EndpointIntrospection,
	}
	inst.submit()

	// The reply lands off the frame goroutine; poll the status line.
	require.Eventually(t, func() bool {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		return strings.Contains(inst.status, "saved my-applet")
	}, 20*time.Second, 10*time.Millisecond)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	assert.Equal(t, appletstore.SubjectSave, bus.gotSubject)
	req, err := appletstore.DecodeSaveRequest(bus.gotPayload)
	require.NoError(t, err)
	assert.Equal(t, "my-applet", req.Slug)
	doc := string(req.Doc)
	assert.Contains(t, doc, `title: "My Applet"`)
	assert.Contains(t, doc, "```sql\nSELECT 1\n```")
	assert.Contains(t, doc, `endpoint: "introspection"`)
}

func TestSubmitGuardsEmptyTitle(t *testing.T) {
	// Title is required (ComposeAppletDoc guard); the guard is synchronous and
	// no request is made.
	bus := &fakeSaveBus{reply: appletstore.SaveReply{OK: true}}
	inst := &App{ioCtx: t.Context(), bus: bus, log: zerolog.Nop(), sql: "SELECT 1", slug: "x"}
	inst.submit()

	e, ok := inst.board().Snapshot().Source(sourceSave).Worst()
	require.True(t, ok)
	assert.Equal(t, codeDraftInvalid, e.Code)
	assert.Contains(t, e.Message, "title is required")

	bus.mu.Lock()
	defer bus.mu.Unlock()
	assert.Empty(t, bus.gotSubject, "no save request should be made without a title")
}

// fakeFsBus drives the fs Powerbox export flow: it grants a write handle for
// runtime.fs.dialog.write and captures the bytes written to the granted handle.
type fakeFsBus struct {
	mu          sync.Mutex
	dialogReq   []byte
	wrote       []byte
	grant       bool
	grantReason string
	// waits records the timeout each subject was requested with, so a test can
	// assert the export asks for a HUMAN-length wait on the dialog. Under the
	// transport default the picker times out while it is still on screen.
	waits map[string]time.Duration
}

var _ app.BusI = (*fakeFsBus)(nil)

func (f *fakeFsBus) Publish(subject string, payload []byte) (err error) { return }
func (f *fakeFsBus) Subscribe(subject string, handler app.MsgHandlerFunc) (unsubscribe func(), err error) {
	return
}

// Request records the wait — ctx's deadline — and then answers instantly.
// The wait is the point of the record: a dialog answered by a person cannot
// use the transport default, and nothing else in this test would notice if
// it did.
func (f *fakeFsBus) Request(ctx context.Context, subject string, payload []byte) (reply []byte, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.waits == nil {
		f.waits = make(map[string]time.Duration, 2)
	}
	if dl, has := ctx.Deadline(); has {
		f.waits[subject] = time.Until(dl).Round(time.Second)
	}
	switch {
	case subject == fsbroker.SubjectDialogWrite:
		f.dialogReq = append([]byte(nil), payload...)
		if !f.grant {
			return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: false, Reason: f.grantReason})
		}
		return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: true, HandleSubjectPrefix: "runtime.fs.handle.abc123"})
	case strings.HasPrefix(subject, "runtime.fs.handle.") && strings.HasSuffix(subject, ".write"):
		f.wrote = append([]byte(nil), payload...)
		return fsbroker.MarshalDialogReply(fsbroker.DialogReply{Granted: true})
	default:
		return nil, fmt.Errorf("fakeFsBus: unexpected subject %q", subject)
	}
}

func TestExportComposesAndWritesFile(t *testing.T) {
	bus := &fakeFsBus{grant: true}
	inst := &App{ioCtx: t.Context(), bus: bus, log: zerolog.Nop(), sql: "SELECT 9", slug: "exp-applet", title: "Exp Applet", summary: "Export fixture applet", icon: "📄"}
	inst.export()

	require.Eventually(t, func() bool {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		return strings.Contains(inst.status, "exported exp-applet.md")
	}, 20*time.Second, 10*time.Millisecond)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	// The save dialog was opened with the slug-derived suggested filename.
	dreq, err := fsbroker.UnmarshalDialogRequest(bus.dialogReq)
	require.NoError(t, err)
	assert.Equal(t, "exp-applet.md", dreq.SuggestedName)
	// The composed document landed at the granted write handle.
	doc := string(bus.wrote)
	assert.Contains(t, doc, `title: "Exp Applet"`)
	assert.Contains(t, doc, "```sql\nSELECT 9\n```")
}

func TestExportCancelledSurfaces(t *testing.T) {
	bus := &fakeFsBus{grant: false, grantReason: "cancelled"}
	inst := &App{ioCtx: t.Context(), bus: bus, log: zerolog.Nop(), sql: "SELECT 1", slug: "x", title: "X", summary: "Export fixture applet"}
	inst.export()

	require.Eventually(t, func() bool {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		return strings.Contains(inst.status, "cancelled")
	}, 20*time.Second, 10*time.Millisecond)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	assert.Empty(t, bus.wrote, "nothing is written when the dialog is not granted")
}

func TestExportGuardsEmptyTitle(t *testing.T) {
	// The compose guard is synchronous; no dialog is opened without a title.
	bus := &fakeFsBus{grant: true}
	inst := &App{ioCtx: t.Context(), bus: bus, log: zerolog.Nop(), sql: "SELECT 1", slug: "x"}
	inst.export()

	e, ok := inst.board().Snapshot().Source(sourceExport).Worst()
	require.True(t, ok)
	assert.Equal(t, codeDraftInvalid, e.Code)
	assert.Contains(t, e.Message, "title is required")

	bus.mu.Lock()
	defer bus.mu.Unlock()
	assert.Nil(t, bus.dialogReq, "no dialog opened without a title")
}

// TestExportWaitsLongEnoughForAPerson is the regression guard on a defect that
// made the whole export unusable and was invisible to every other test here:
// runtime.fs.dialog.write is answered when somebody finishes choosing in a file
// picker, and the bus transport's default wait is five seconds. Under it the
// export reported a timeout while the picker was still open. The fakes answer
// instantly, so only the requested duration can show the difference.
func TestExportWaitsLongEnoughForAPerson(t *testing.T) {
	bus := &fakeFsBus{grant: true}
	inst := &App{ioCtx: t.Context(), bus: bus, log: zerolog.Nop(), sql: "SELECT 9", slug: "exp-applet", title: "Exp Applet", summary: "Export fixture applet", icon: "📄"}
	inst.export()

	require.Eventually(t, func() bool {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		return strings.Contains(inst.status, "exported")
	}, 20*time.Second, 10*time.Millisecond)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	assert.Equal(t, fsbroker.DialogTimeout, bus.waits[fsbroker.SubjectDialogWrite],
		"the save dialog waits on a person, not on a service")
	assert.Equal(t, fsbroker.HandleOpTimeout, bus.waits["runtime.fs.handle.abc123.write"],
		"the handle write has no human in it and should not wait like the dialog")
	assert.Greater(t, bus.waits[fsbroker.SubjectDialogWrite], time.Minute,
		"anything near the transport default fails while the picker is open")
}

// TestExport_RunsOnTheManifestCapsAlone is the check the fake bus above cannot
// make: it answers every subject regardless of authority, so it would keep
// passing after the manifest lost a cap the flow actually needs.
//
// The manifest deliberately does NOT declare runtime.fs.handle.> — the broker adds the
// narrow runtime.fs.handle.{uuid}.> to this app's live client when the USER approves
// the save dialog, and revokes it on close, so the wildcard would only convert
// a per-file, revocable, user-approved grant into standing authority over
// every handle the broker ever mints. This runs the whole export against a
// REAL broker wired with exactly the manifest's caps, which is what turns that
// from an assumption into a demonstration.
func TestExport_RunsOnTheManifestCapsAlone(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	bus.SetRequestTimeout(20 * time.Second)
	fs, err := fsbroker.NewService(bus, zerolog.Nop())
	require.NoError(t, err)
	defer fs.Close()

	busC := bus.NewClient(app.AppIdT(manifest.Id), manifest.Caps)
	inst := &App{ioCtx: t.Context(), bus: busC, log: zerolog.Nop(), sql: "SELECT 7", slug: "caps-check", title: "Caps Check", summary: "Export fixture applet", icon: "📄"}

	path := filepath.Join(t.TempDir(), "caps-check.md")
	inst.export()

	var reqId string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if pending := fs.Pending(); len(pending) == 1 {
			reqId = pending[0].Id
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	require.NotEmpty(t, reqId, "the save dialog must reach the broker on the manifest's caps")
	_, err = fs.Resolve(reqId, path)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		return strings.Contains(inst.status, "exported")
	}, 20*time.Second, 10*time.Millisecond, "the handle write must be permitted by the dynamic grant alone")

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(got), "```sql\nSELECT 7\n```")
}

// TestManifest_DeclaresNoWildcardHandleCap keeps the narrowing from being
// undone by a future flow that finds it easier to declare the wildcard than to
// trust the grant.
func TestManifest_DeclaresNoWildcardHandleCap(t *testing.T) {
	for _, c := range manifest.Caps {
		assert.NotContains(t, c.Pattern, fsbroker.HandleSubjectPrefix,
			"handle caps are granted dynamically by the broker, never declared")
	}
}

func TestMountSeedsTheDraftFromTheSeedVariable(t *testing.T) {
	envtest.Set(t, DraftSeed, `{"Sql":"SELECT 7","Endpoint":"introspection","Slug":"seven","Title":"Seven","Summary":"one line","Icon":"x"}`)
	inst := &App{}
	mc := app.NewStaticMountContext(appletcreatecfg.AppId, zerolog.Nop(), nil, nil, nil)
	require.NoError(t, inst.Mount(mc))
	assert.Equal(t, "SELECT 7", inst.sql)
	assert.Equal(t, appletcreatecfg.EndpointIntrospection, inst.endpoint)
	assert.Equal(t, [4]string{"seven", "Seven", "one line", "x"}, [4]string{inst.slug, inst.title, inst.summary, inst.icon})

	// A caller's launch config wins over the seed.
	raw, err := buscodec.Encode(appletcreatecfg.AppletCreate{Sql: "SELECT 42"})
	require.NoError(t, err)
	inst = &App{}
	mc = app.NewStaticMountContext(appletcreatecfg.AppId, zerolog.Nop(), nil, nil, nil)
	mc.SetLaunchConfig(raw)
	require.NoError(t, inst.Mount(mc))
	assert.Equal(t, "SELECT 42", inst.sql)
	assert.Empty(t, inst.slug)

	envtest.Set(t, DraftSeed, `{"Slug":"x","Colour":"red"}`)
	inst = &App{}
	mc = app.NewStaticMountContext(appletcreatecfg.AppId, zerolog.Nop(), nil, nil, nil)
	assert.ErrorContains(t, inst.Mount(mc), "draft seed", "an unknown field fails the mount")
}

// A save the store refuses is an event on the board with the store's
// reason, what the status line and the catalog's Status say until the
// person dismisses it; the save's outcome still settles with the refusal.
func TestARefusedSaveIsOnTheBoardUntilDismissed(t *testing.T) {
	bus := &fakeSaveBus{reply: appletstore.SaveReply{OK: false, Error: "slug already taken"}}
	inst := &App{ioCtx: t.Context(), bus: bus, log: zerolog.Nop(), sql: "SELECT 1", slug: "x", title: "X", summary: "y"}
	inst.submit()
	require.Eventually(t, func() bool {
		return !inst.board().Snapshot().Source(sourceSave).Empty()
	}, 20*time.Second, 10*time.Millisecond)
	e, _ := inst.board().Snapshot().Source(sourceSave).Worst()
	assert.Equal(t, codeSaveRefused, e.Code)
	assert.Contains(t, e.Message, "slug already taken")
	inst.mu.Lock()
	refused, status := inst.saveOutcome.Refused, inst.status
	inst.mu.Unlock()
	assert.Equal(t, "slug already taken", refused)
	assert.Equal(t, e.Message, inst.statusLine(status))

	require.True(t, inst.board().Dismiss(e.Id))
	assert.True(t, inst.board().Snapshot().Empty())
}
