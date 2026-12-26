package recordtable

import (
	"encoding/binary"
	"math"
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A wrapping grid keeps a height per record row, from the frame that drew
// it, and starts over on another record.
func TestRenderGridWrapKeepsRowHeights(t *testing.T) {
	t.Cleanup(egui2test.Install())
	rec := sortRec(t, []string{"a long sentence that wraps\nand a second line", "short"}, []bool{true, true}, []int64{2, 1})
	defer rec.Release()
	var st State
	in := Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Record: rec, Columns: gridColumns(), State: &st, WrapText: true}
	require.NoError(t, frame(in).Err)
	require.NotNil(t, st.rowH, "a wrapping grid keeps row heights")
	assert.Same(t, rec, st.wrapRec)

	in.noteRowHeight(0, 60, DefaultRowHeight)
	in.noteRowHeight(1, 10, DefaultRowHeight)
	assert.Equal(t, 60+wrapRowSlack, st.rowH[0], "a row takes its tallest cell and some slack")
	assert.Equal(t, DefaultRowHeight, st.rowH[1], "never less than the row height")
	assert.False(t, st.rowCut[0])
	require.NoError(t, frame(in).Err)
	assert.Equal(t, 60+wrapRowSlack, st.rowH[0], "heights last across frames of the same record")

	other := sortRec(t, []string{"x", "y"}, []bool{true, true}, []int64{1, 2})
	defer other.Release()
	in.Record = other
	require.NoError(t, frame(in).Err)
	assert.Empty(t, st.rowH, "heights measured on another record are dropped")
}

// A row stops growing at the ceiling, is marked cut there, and a grid
// without WrapText keeps none.
func TestRenderGridWrapCeiling(t *testing.T) {
	t.Cleanup(egui2test.Install())
	rec := sortRec(t, []string{"a", "b"}, []bool{true, true}, []int64{2, 1})
	defer rec.Release()
	var st State
	in := Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Record: rec, Columns: gridColumns(), State: &st, WrapText: true, WrapMaxLines: 3}
	require.NoError(t, frame(in).Err)
	in.noteRowHeight(0, 500, DefaultRowHeight)
	assert.Equal(t, 3*DefaultRowHeight, st.rowH[0])
	assert.True(t, st.rowCut[0], "a cell cut at the ceiling shows its text on hover")

	in.WrapText = false
	require.NoError(t, frame(in).Err)
	assert.Nil(t, st.rowH)
}

// Wrapping converges in three frames without stalling on an idle host:
// Frame 1 fits columns and schedules Frame 2; Frame 2 emits cell probes and
// schedules Frame 3; Frame 3 drains those probes BEFORE sending EtRowHeight
// (applying the measured height immediately) and stops requesting repaints.
func TestRenderGridWrapDrainsProbesBeforeRowHeightsAndRequestsBoundedRepaints(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	rec := sortRec(t, []string{"first wrapped line\nsecond wrapped line", "one line"}, []bool{false, false}, []int64{1, 2})
	defer rec.Release()
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "w", Record: rec,
		Columns: gridColumns()[:2], State: &st, WrapText: true,
	}

	step := func() (heights []float32, repaints int) {
		require.NoError(t, frame(in).Err)
		recording := take()
		hmsgs, err := egui2test.FindOpcode(recording, c.FuncProcIdEtRowHeight)
		require.NoError(t, err)
		for _, m := range hmsgs {
			p := m.Payload(recording)
			require.GreaterOrEqual(t, len(p), 4)
			heights = append(heights, math.Float32frombits(binary.LittleEndian.Uint32(p[:4])))
		}
		rmsgs, err := egui2test.FindOpcode(recording, c.FuncProcIdRequestRepaint)
		require.NoError(t, err)
		return heights, len(rmsgs)
	}

	// Frame 1: column fit frame — requests repaint so Frame 2 runs to probe wraps.
	h1, r1 := step()
	assert.Equal(t, []float32{DefaultRowHeight, DefaultRowHeight}, h1)
	assert.GreaterOrEqual(t, r1, 1, "fit frame schedules wrap-probe frame")
	assert.Empty(t, st.wrapProbes, "fit frame does not wrap")

	// Frame 2: wrap probes emitted — requests repaint so Frame 3 reads GetUiRect.
	h2, r2 := step()
	assert.Equal(t, []float32{DefaultRowHeight, DefaultRowHeight}, h2)
	assert.Equal(t, 1, r2, "newly probed rows schedule one repaint")
	require.NotEmpty(t, st.wrapProbes)

	// Script the measured rect for row 0's probe before Frame 3 runs.
	sm := c.CurrentApplicationState.StateManager
	for _, wp := range st.wrapProbes {
		if wp.row == 0 {
			sm.ScriptUiRect(wp.probe, c.UiRectValue{MinY: 10, MaxY: 54}) // height 44
		}
	}

	// Frame 3: sendRowHeights drains Frame 2's probes BEFORE emitting EtRowHeight,
	// so the taller height is sent on Frame 3 itself, and no further repaint is requested.
	h3, r3 := step()
	assert.Equal(t, []float32{44 + wrapRowSlack, DefaultRowHeight}, h3)
	assert.Zero(t, r3, "steady state requests no further repaints")
}
