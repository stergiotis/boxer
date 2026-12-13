package tabhost

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
)

// An app's copy on the tab's bus is acknowledged, recorded, and waits for the
// frame that emits it; nothing is left for the frame after. The record is a
// row of keelson('clipboard_copies') in the registry the tab answers SQL
// over.
func TestClipboardServiceHoldsACopyForTheFrame(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	reg := introspect.NewRegistry()
	svc := startClipboard(bus, reg)
	require.NotNil(t, svc)
	t.Cleanup(svc.Close)
	copies, registered := reg.Lookup(clipboardbroker.TableCopies)
	require.True(t, registered)
	rows := func() int64 {
		batch, err := copies.Snapshot(t.Context(), introspect.AllColumns())
		require.NoError(t, err)
		defer batch.Release()
		return batch.NumRows()
	}
	require.Zero(t, rows())

	client := bus.NewClient("test.app", []app.SubjectFilter{clipboardbroker.WriteCap("test: copy")})
	_, err := client.Request(t.Context(), clipboardbroker.SubjectWrite, []byte("copied in a tab"))
	require.NoError(t, err)

	require.Len(t, svc.Records(), 1, "the copy is recorded")
	require.EqualValues(t, 1, rows())
	require.Equal(t, clipboardbroker.PolicyModeRecord, svc.Policy().Mode, "a tab prevents no copy")
	require.Equal(t, []string{"copied in a tab"}, svc.DrainPending())
	require.Empty(t, svc.DrainPending())

	// A tab without a registry runs the broker all the same.
	plain := startClipboard(inprocbus.NewInst(zerolog.Nop()), nil)
	require.NotNil(t, plain)
	plain.Close()
}
