package play

import (
	"strings"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A panel's status line has two halves. The counts describe what is drawn, for
// a person at work on the query. The notes say what the picture leaves out of
// its result or could not follow, and a reader of a page needs those too. A
// panel drawn as a picture (its `static` field) shows the notes alone.

// pictureNote is the notes half on its own: each clause of it starts with the
// separator that would join it to the counts.
func pictureNote(notes string) string {
	return strings.TrimPrefix(notes, " · ")
}

// renderPictureNote draws the notes above a picture, and nothing when there is
// nothing to say.
func renderPictureNote(notes string) {
	note := pictureNote(notes)
	if note == "" {
		return
	}
	for rt := range c.RichTextLabel(note) {
		rt.Small().Weak()
	}
}
