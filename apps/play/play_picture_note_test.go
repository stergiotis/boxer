package play

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A picture on a page keeps what its panel left out, and not the counts.
func TestPictureNoteIsTheStatusLineWithoutItsCounts(t *testing.T) {
	d := &SankeyDriver{}
	d.stats.nodes, d.stats.links = 6, 7
	assert.Equal(t, "6 nodes · 7 flows", d.statusLine())
	assert.Empty(t, pictureNote(d.statusNotes()))

	d.stats.droppedSelf = 2
	assert.Equal(t, "6 nodes · 7 flows · 2 self-flow(s) dropped", d.statusLine())
	assert.Equal(t, "2 self-flow(s) dropped", pictureNote(d.statusNotes()))
}
