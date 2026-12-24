package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// A window shows no number, so a name carries one only where it separates two.
func TestWindowsAreNamedByTitle(t *testing.T) {
	n := windowNames{
		titles: map[uint64]string{1: "Chat", 2: "Notes", 3: "Notes"},
		alike:  map[string]int{"Chat": 1, "Notes": 2},
		perApp: map[app.AppIdT]int{"chat": 1, "notes": 2},
	}
	assert.Equal(t, "Chat", n.window(1))
	assert.Equal(t, "Notes (window 3)", n.window(3))
	assert.Equal(t, "window 9", n.window(9), "closed: only the number is left")
	assert.Equal(t, "Chat", n.asker("Chat", "chat", 1))
	assert.Equal(t, "Notes (window 2)", n.asker("Notes", "notes", 2))
	assert.Equal(t, "Notes", bareTitle("\ue582 Notes"))
	assert.Equal(t, "Replace the note text.", sentence("replace the note text"))
}
