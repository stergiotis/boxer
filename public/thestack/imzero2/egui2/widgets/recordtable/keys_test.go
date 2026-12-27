package recordtable

import (
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// The keys step over group lines, stop at the ends, and stay put when there
// is no record row that way.
func TestStepLine(t *testing.T) {
	const lines = "GG..G...G" // G a group line, . a record row
	leaf := func(line int64) bool { return lines[line] == '.' }
	n := int64(len(lines))
	for _, tc := range []struct {
		name      string
		cur, page int64
		key       keycodes.Code
		want      int64
	}{
		{"down", 2, 4, keycodes.ArrowDown, 3},
		{"down over a group", 3, 4, keycodes.ArrowDown, 5},
		{"down at the end", 7, 4, keycodes.ArrowDown, 7},
		{"up over a group", 5, 4, keycodes.ArrowUp, 3},
		{"up at the top", 2, 4, keycodes.ArrowUp, 2},
		{"home", 6, 4, keycodes.Home, 2},
		{"end", 2, 4, keycodes.End, 7},
		{"page down", 2, 4, keycodes.PageDown, 6},
		{"page down past the end", 5, 20, keycodes.PageDown, 7},
		{"page up onto groups", 6, 20, keycodes.PageUp, 2},
		{"another key", 6, 4, keycodes.Enter, 6},
	} {
		assert.Equal(t, tc.want, stepLine(tc.cur, n, tc.page, tc.key, leaf), tc.name)
	}
}

// A fit is made again only while it measured few rows and more now show.
func TestThinFit(t *testing.T) {
	assert.False(t, thinFit(0, 0, 100), "no record row in view yet")
	assert.True(t, thinFit(0, 3, 100), "fitted over group lines alone")
	assert.False(t, thinFit(3, 5, 100))
	assert.True(t, thinFit(3, 6, 100))
	assert.False(t, thinFit(8, 40, 100), "enough rows measured")
	assert.False(t, thinFit(2, 2, 2), "the whole record measured")
}

func TestIsCutAndNumberLike(t *testing.T) {
	assert.False(t, isCut("", 0))
	assert.False(t, isCut("abc", 200))
	assert.True(t, isCut(strings.Repeat("abc", 30), 60))
	assert.True(t, numberLike(arrow.PrimitiveTypes.Float64))
	assert.True(t, numberLike(&arrow.Decimal128Type{Precision: 10, Scale: 2}))
	assert.False(t, numberLike(arrow.FixedWidthTypes.Boolean))
	assert.False(t, numberLike(arrow.BinaryTypes.String))
}

func TestKeyMoveRecoversFromUnselectedAndFoldedSelection(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager

	// Groups: ent 1 -> rows 0, 1; ent 2 -> row 2; ent 3 -> row 3.
	rec := groupRec(t, []int64{1, 1, 2, 3}, []string{"/a", "/b", "/c", "/d"}, []float64{1, 2, 3, 4})
	defer rec.Release()

	var groups GroupState
	groups.SetLevels([]GroupLevel{{Arrow: colEnt}})
	var st State
	in := Input{
		Ids: c.NewWidgetIdStack(), ScopeKey: "km", Record: rec,
		Columns: aggCols(AggNone), Groups: &groups, State: &st,
	}

	// Render once to establish st.keyFrame.
	require.NoError(t, frame(in).Err)
	kh := widgethandle.Make(st.keyFrame)

	// 1. No selection: ArrowDown enters at the first visible leaf (row 0);
	// End enters at the last visible leaf (row 3).
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowDown}})
	assert.Equal(t, int64(0), frame(in).Clicked)

	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.End}})
	assert.Equal(t, int64(3), frame(in).Clicked)

	// 2. Select row 2 (under ent 2), then fold ent 2 so row 2 is hidden.
	in.HasSelection, in.Selected = true, 2
	lay := groups.Layout()
	ent2Group := lay.GroupAt(lay.PosOf(2) - 1)
	require.Greater(t, ent2Group, int32(0))
	groups.Apply(Result{GroupToggled: ent2Group, GroupOrderClicked: -1})
	require.NoError(t, frame(in).Err)
	assert.Equal(t, int64(-1), groups.Layout().PosOf(2), "row 2 is folded away")

	// ArrowDown from folded ent 2 lands on ent 3's leaf (row 3).
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowDown}})
	assert.Equal(t, int64(3), frame(in).Clicked)

	// ArrowUp from folded ent 2 lands on ent 1's last visible leaf (row 1).
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowUp}})
	assert.Equal(t, int64(1), frame(in).Clicked)

	// 3. When every group is collapsed, no leaf is visible so key presses never
	// emit a group line index as Clicked.
	groups.CollapseAll()
	sm.ScriptCapturedKeys(kh, []c.CapturedKey{{Code: keycodes.ArrowDown}})
	assert.Equal(t, int64(-1), frame(in).Clicked)
}
