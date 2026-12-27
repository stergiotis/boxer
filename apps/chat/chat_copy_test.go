package chat

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

// copyApp is appOver with a clipboard broker on the app's bus, and the
// closed-run copies the broker audited.
func copyApp(t *testing.T, store agentrun.StoreI) (inst *App, svc *clipboardbroker.Service, audited *[]clipboardbroker.CopyRecord) {
	t.Helper()
	inst = appOver(t, &fakeModel{}, store)
	bus := inprocbus.NewInst(zerolog.Nop())
	audited = new([]clipboardbroker.CopyRecord)
	svc, err := clipboardbroker.NewServiceWithPolicy(bus, zerolog.Nop(), clipboardbroker.DefaultPolicy(), clipboardbroker.WithCopyAudit(func(_ context.Context, rec clipboardbroker.CopyRecord) error {
		*audited = append(*audited, rec)
		return nil
	}))
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	inst.bus = bus.NewClient(ManifestId, manifest.Caps)
	return
}

func copyEntries(w *agentrun.Writer) (n int) {
	for _, e := range w.Entries() {
		if e.Kind == agentrun.KindCopy {
			n++
		}
	}
	return
}

func awaitCopy(t *testing.T, inst *App) {
	t.Helper()
	require.Eventually(t, func() bool { inst.drain(); return inst.note.text == "copied the message" }, 5*time.Second, 5*time.Millisecond, "copy: %s", inst.problemText())
}

// An open conversation's copy is journaled; a read-only one's journal is
// closed, so its copy goes on the audit trail and the journal stays as it
// was (ADR-0317, update of 2026-12-27).
func TestAReadOnlyConversationCopies(t *testing.T) {
	store := agentrun.NewMemStore()
	first := appOver(t, &fakeModel{}, store)
	sayAndSettle(t, first, "q1")
	id := first.conv.id
	run, _, _ := conversationRun(store, id)

	open, svc, audited := copyApp(t, store)
	open.coord = first.coord
	open.copyText("the message", "live")
	awaitCopy(t, open)
	assert.Equal(t, []string{"live"}, svc.DrainPending())
	assert.Equal(t, 1, copyEntries(first.coord.journalNow()))
	assert.Empty(t, *audited)

	for _, state := range []agentrun.StateE{agentrun.StateClosed, agentrun.StateStranded} {
		t.Run(state.String(), func(t *testing.T) {
			run, _, _ = conversationRun(store, id)
			run.State, run.Fingerprint = state, "another"
			run.Version++
			require.NoError(t, store.UpdateRun(context.Background(), run))
			second, svc, audited := copyApp(t, store)
			resumeIn(t, second, id)
			require.True(t, second.conv.stranded)
			w := second.coord.journalNow()
			before := w.Len()

			second.copyText("the message", "old text")
			awaitCopy(t, second)
			assert.Equal(t, []string{"old text"}, svc.DrainPending())
			assert.Equal(t, before, w.Len(), "the closed journal is untouched")
			require.Len(t, *audited, 1)
			assert.Equal(t, run.Id, (*audited)[0].ClosedRun)
			assert.Equal(t, uint8(agentrun.LevelOwnModel), (*audited)[0].Level)
		})
	}
}

// A deleted conversation's text does not leave by the clipboard.
func TestADeletedConversationDoesNotCopy(t *testing.T) {
	store := agentrun.NewMemStore()
	first := appOver(t, &fakeModel{}, store)
	sayAndSettle(t, first, "q1")
	inst, svc, audited := copyApp(t, store)
	inst.coord = first.coord
	require.NoError(t, first.coord.journalNow().Delete(t.Context(), "person"))
	inst.copyText("the message", "gone")
	require.Eventually(t, func() bool { inst.drain(); _, ok := inst.problem("copy_failed"); return ok }, 5*time.Second, 5*time.Millisecond)
	assert.Empty(t, svc.DrainPending())
	assert.Empty(t, *audited)
}
