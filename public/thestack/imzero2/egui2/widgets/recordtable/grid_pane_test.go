package recordtable

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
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
