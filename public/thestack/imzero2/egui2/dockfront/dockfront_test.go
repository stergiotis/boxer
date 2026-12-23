package dockfront

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The strip and the window's value follow each other: a value set elsewhere
// brings its tab forward, a click on a tab becomes the value, and neither
// answers the other's echo.
func TestAStripFollowsTheValueAndTheClick(t *testing.T) {
	var f Follow
	_, ok := f.Step(1, 0)
	assert.False(t, ok)
	assert.True(t, f.Raising(), "nothing is drawn yet: the value's tab is asked for")
	_, ok = f.Step(1, 1<<0)
	assert.False(t, ok, "the host's own first tab is no click")
	assert.True(t, f.Raising())
	_, ok = f.Step(1, 1<<1)
	assert.False(t, ok)
	assert.False(t, f.Raising())

	picked, ok := f.Step(1, 1<<3)
	assert.True(t, ok, "a click brought tab 3 forward")
	assert.Equal(t, uint8(3), picked)
	_, ok = f.Step(1, 1<<3)
	assert.False(t, ok, "asked once, though the value has not moved")
	_, ok = f.Step(3, 1<<3)
	assert.False(t, ok)
	assert.False(t, f.Raising())

	_, ok = f.Step(2, 1<<3)
	assert.False(t, ok, "a command set the value: the tab in front is the old one")
	assert.True(t, f.Raising())
	_, ok = f.Step(2, 1<<2|1<<3)
	assert.False(t, ok, "a tab dragged beside the value's is no change of it")
	assert.False(t, f.Raising())
}
