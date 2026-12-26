package recordtable

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

func widthsOf(cols []Column) (names []string, widths []float32) {
	for _, col := range cols {
		names, widths = append(names, col.Header), append(widths, col.Width)
	}
	return
}

func TestColumnsLeaveAsThePaneNarrows(t *testing.T) {
	cols := []Column{
		{Header: "commit", Width: 90},
		{Header: "subject", Share: 3, Width: 160},
		{Header: "author", Share: 1},
		{Header: "files", Width: 60, From: 700},
	}
	names, widths := widthsOf(layOutColumns(cols, 950, 0))
	assert.Equal(t, []string{"commit", "subject", "author", "files"}, names)
	assert.Equal(t, []float32{90, 600, 200, 60}, widths, "3 to 1 of the 800 the others leave")

	names, widths = widthsOf(layOutColumns(cols, 650, 0))
	assert.Equal(t, []string{"commit", "subject", "author"}, names)
	assert.Equal(t, []float32{90, 420, 140}, widths)

	_, widths = widthsOf(layOutColumns(cols, 300, 0))
	assert.Equal(t, []float32{90, 160, MinSharedWidth}, widths, "never under the least of each")

	_, widths = widthsOf(layOutColumns(cols, 650+RowNumColWidth, 1))
	assert.Equal(t, []float32{90, 420, 140}, widths, "the row number has its own width")
	assert.Equal(t, float32(0), cols[2].Width, "the caller's columns stay as they were")
}

func TestWithoutASharedColumnTheOthersAreStillFitted(t *testing.T) {
	cols := []Column{{Header: "a", Width: 90}, {Header: "b"}, {Header: "c", From: 500}}
	out := layOutColumns(cols, 400, 1)
	require.Len(t, out, 2)
	for _, col := range out {
		assert.False(t, col.NoFit, col.Header)
	}
	for _, col := range layOutColumns(append(cols, Column{Header: "d", Share: 1}), 400, 1) {
		assert.True(t, col.NoFit, col.Header)
	}
}

func TestATextLosesTheEndItIsToldTo(t *testing.T) {
	const path = "public/thestack/imzero2/egui2/widgets/recordtable/grid.go"
	font := textmetrics.Monospace(styletokens.BodyPt)
	room := textmetrics.Width(path, font)
	for _, how := range []ElideE{ElideHost, ElideEnd, ElideStart} {
		assert.Equal(t, path, elide(path, room, how), "it fits")
	}
	assert.Equal(t, path, elide(path, room/2, ElideHost), "the client cuts it")
	start, end := elide(path, room/2, ElideStart), elide(path, room/2, ElideEnd)
	assert.True(t, strings.HasPrefix(start, "…") && strings.HasSuffix(start, "/grid.go"), start)
	assert.True(t, strings.HasSuffix(end, "…") && strings.HasPrefix(end, "public/"), end)
	for _, cut := range []string{start, end} {
		w := textmetrics.Width(cut, font)
		assert.LessOrEqual(t, w, room/2+0.5)
		assert.Greater(t, w, room/2-2*textmetrics.Width("m", font), "no more than needed")
	}
	assert.Equal(t, path, elide(path, 1, ElideStart), "no room for an ellipsis")
}

func TestSharedColumnsRespectStoredOverridesWithoutMidDragEcho(t *testing.T) {
	// Direct unit check on sizeSharedColumns: both a fixed column override and
	// a shared column override deduct from the remaining shared pool.
	base := []Column{
		{Header: "fixed", Width: 100},
		{Header: "shareA", Share: 1},
		{Header: "shareB", Share: 1},
	}
	_, ws := widthsOf(sizeSharedColumns(base, 600, 0, []float64{240, 0, 0}, []bool{true, false, false}))
	assert.Equal(t, []float32{100, 180, 180}, ws, "fixed override of 240 leaves 360 split 1:1")

	_, ws = widthsOf(sizeSharedColumns(base, 600, 0, []float64{0, 260, 0}, []bool{false, true, false}))
	assert.Equal(t, []float32{100, 0, 240}, ws, "overridden shareA leaves 500-260=240 for shareB without mutating base")

	// End-to-end through RenderGrid + colwidth.Resolver.
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	rec := sortRec(t, []string{"alpha", "beta"}, []bool{false, false}, []int64{1, 2})
	defer rec.Release()

	store := statestore.NewMemory()
	cols := []Column{
		{Arrow: 0, Width: 100},
		{Arrow: 1, Share: 1},
	}
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "sp", TableTag: "sp",
		Record: rec, Columns: cols, PaneWidth: 600, NoRowNumbers: true,
	}
	wcols := in.WidthColumns()
	require.NoError(t, store.WriteColumnWidth(t.Context(), statestore.ColumnWidthRow{
		AppId: "org.test.pane", Tier: statestore.ColWidthTierColumn,
		ColumnKey: wcols[0].Key(), Points: 250,
	}))
	widths, err := colwidth.New(t.Context(), store, colwidth.Opts{
		AppId: "org.test.pane", MinPoints: 20, MaxPoints: 1000,
	})
	require.NoError(t, err)
	require.NoError(t, widths.Load())

	var st State
	in.State = &st
	in.Widths = widths

	declaredWidths := func() (out []float32) {
		recording := take()
		msgs, ferr := egui2test.FindOpcode(recording, c.FuncProcIdEtColumn)
		require.NoError(t, ferr)
		for _, m := range msgs {
			payload := m.Payload(recording)
			require.GreaterOrEqual(t, len(payload), 4)
			out = append(out, math.Float32frombits(binary.LittleEndian.Uint32(payload[:4])))
		}
		return
	}

	// Frame 1: fixed column resolves to stored 250, shared column takes remaining 350.
	require.NoError(t, frame(in).Err)
	assert.Equal(t, []float32{250, 350}, declaredWidths())

	// Lookup table widget handle to script EtColWidths reports.
	var tableHandle widgethandle.WidgetHandle
	for range c.IdScope(in.Ids.PrepareStr("sp")) {
		for range c.IdScope(in.Ids.PrepareStr(keysScope)) {
			tableHandle = widgethandle.Make(in.Ids.PrepareStr("table").Derive())
		}
	}
	sm := c.CurrentApplicationState.StateManager

	// Settle firstShow + reseed window so subsequent reports are live drags.
	for range 3 {
		sm.ScriptEtColWidths(tableHandle, []float32{250, 350})
		require.NoError(t, frame(in).Err)
		_ = take()
	}
	epochBeforeDrag := widths.Epoch("sp")

	// Live drag on column 0 to 290: observed at the end of the drag frame, and
	// reflected in Resolve on the next frame while Share stays latched at 350
	// so Resolver.Resolve never bumps the epoch mid-drag.
	sm.ScriptEtColWidths(tableHandle, []float32{290, 350})
	require.NoError(t, frame(in).Err)
	_ = take()
	sm.ScriptEtColWidths(tableHandle, []float32{290, 350})
	require.NoError(t, frame(in).Err)
	assert.Equal(t, []float32{290, 350}, declaredWidths())
	assert.Equal(t, epochBeforeDrag, widths.Epoch("sp"), "live drag must not bump epoch mid-gesture")
	_, ferr := widths.Flush(time.Now().Add(time.Hour))
	require.NoError(t, ferr)

	// Pane resize refreshes the snapshot, sizing Share against the new 290 override.
	in.PaneWidth = 700
	require.NoError(t, frame(in).Err)
	assert.Equal(t, []float32{290, 410}, declaredWidths())

	// Clearing the override immediately reclaims the space on the next frame.
	require.NoError(t, widths.Clear("sp", wcols[0]))
	require.NoError(t, frame(in).Err)
	assert.Equal(t, []float32{100, 600}, declaredWidths())
}
