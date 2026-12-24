package windowhost

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A window a task opens takes the focus without anybody there: it does not end
// the person's Away.
func TestAWindowTakingTheFocusIsNotInput(t *testing.T) {
	inst := &Inst{}
	n := 0
	inst.SetInputListener(func(time.Time) { n++ })
	sm := c.NewStateManager()
	inst.activeKey = 1
	inst.noteInput(sm, time.Now())
	was := n
	inst.activeKey = 2
	inst.noteInput(sm, time.Now())
	assert.Equal(t, was, n)
}
