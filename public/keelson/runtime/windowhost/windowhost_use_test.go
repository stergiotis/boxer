package windowhost

import (
	"math"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Time counts between inputs in one window that are close together: a pause,
// another window in between and a frame without a window end it.
func TestUseIsTheTimeBetweenInputsInOneWindow(t *testing.T) {
	inst := &Inst{}
	a, b := &window{key: 1}, &window{key: 2}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(w *window, s int) { inst.noteUse(w, t0.Add(time.Duration(s)*time.Second)) }
	at(a, 0)
	assert.Zero(t, a.use.active, "one input takes no time")
	at(a, 10)
	at(a, 40)
	assert.Equal(t, 40*time.Second, a.use.active, "a pause of useGap still counts")
	at(a, 71)
	assert.Equal(t, 40*time.Second, a.use.active, "a longer one does not, not even in part")
	at(b, 73)
	at(a, 75)
	assert.Equal(t, 40*time.Second, a.use.active, "the time spent in the other window is not this one's")
	assert.Zero(t, b.use.active)
	at(nil, 76)
	at(a, 77)
	assert.Equal(t, 40*time.Second, a.use.active)
	at(a, 78)
	assert.Equal(t, 41*time.Second, a.use.active)
	assert.Equal(t, t0.Add(78*time.Second), a.use.lastInput)
	assert.Equal(t, t0.Add(73*time.Second), b.use.lastInput)
}

func TestInputOutsideTheWindowIsNotItsUse(t *testing.T) {
	g := c.WindowGeomValue{MinX: 10, MinY: 10, MaxX: 20, MaxY: 20}
	assert.True(t, inRect(g, c.PointerValue{X: 10, Y: 20}))
	assert.False(t, inRect(g, c.PointerValue{X: 21, Y: 15}))
	assert.False(t, inRect(g, c.PointerValue{X: 15, Y: 9}))
	g.MinX = float32(math.NaN())
	assert.True(t, inRect(g, c.PointerValue{}), "a window without a measured place takes what comes")
}

// Commands are the catalog's, run by the person and carried out.
func TestCommandsThePersonRan(t *testing.T) {
	w := &window{manifest: app.Manifest{Operations: &app.OperationsCatalog{Operations: []app.OperationSpec{{Name: "run"}, {Name: "set_filter"}}}}}
	t0 := time.Now()
	note := func(op string, writer string, phase opwire.PhaseE, ms int) {
		w.noteCommand(opengine.LogEntry{Op: op, Writer: writer, Phase: phase}, t0.Add(time.Duration(ms)*time.Millisecond))
	}
	note("run", "agent:t0", opwire.PhaseApplied, 0)
	assert.True(t, w.use.lastInput.IsZero(), "an agent's command does not")
	note("run", opwire.WriterPerson, opwire.PhaseApplied, 0)
	note("run", opwire.WriterPerson, opwire.PhaseRefused, 5000)
	note("run", "agent:t1", opwire.PhaseApplied, 5000)
	note("undo run", opwire.WriterPerson, opwire.PhaseApplied, 5000)
	note("", opwire.WriterPerson, opwire.PhaseApplied, 5000)
	note("run", opwire.WriterPerson, opwire.PhaseApplied, 9000)
	for i := range 20 {
		note("set_filter", opwire.WriterPerson, opwire.PhaseApplied, 9000+i*300)
	}
	require.Len(t, w.use.commands, 2)
	assert.Equal(t, t0.Add((9000+19*300)*time.Millisecond), w.use.lastInput, "a command says the person was there, whatever input ran it")
	assert.Zero(t, w.use.active)
	assert.EqualValues(t, 2, w.use.commands["run"].count)
	assert.EqualValues(t, 1, w.use.commands["set_filter"].count, "a text being typed is one command")
}

// A link's call is logged again when its work ends, which is no second run
// and no input.
func TestALinksCallCountsOnce(t *testing.T) {
	w := &window{manifest: app.Manifest{Operations: &app.OperationsCatalog{Operations: []app.OperationSpec{{Name: "run"}}}}}
	t0 := time.Now()
	for i, id := range []string{"c1", "c2", "c1", "c2"} {
		w.noteCommand(opengine.LogEntry{Op: "run", CallId: id, Writer: opwire.WriterPerson, Phase: opwire.PhaseApplied}, t0.Add(time.Duration(i)*time.Minute))
	}
	assert.EqualValues(t, 2, w.use.commands["run"].count)
	assert.Equal(t, t0.Add(time.Minute), w.use.lastInput)
}

// Every window is reported once as it leaves, one nobody touched too.
func TestAWindowReportsItsUseAsItLeaves(t *testing.T) {
	reg, _ := mkRegistryWithSingleton(t, "test.a")
	h := NewInst(t.Context(), reg, zerolog.Nop())
	var got []WindowUse
	h.SetUseAudit(func(u WindowUse) { got = append(got, u) })
	key, err := h.Open("test.a")
	require.NoError(t, err)
	h.ReapAll(t.Context(), "shutdown")
	require.Len(t, got, 1)
	assert.Equal(t, key, got[0].Key)
	assert.EqualValues(t, "test.a", got[0].AppId)
	assert.True(t, got[0].LastInput.IsZero())
	assert.Zero(t, got[0].Active)

	_, err = h.Open("test.a")
	require.NoError(t, err)
	now := time.Now()
	w := h.windows[0]
	h.noteUse(w, now)
	h.noteUse(w, now.Add(3*time.Second))
	w.use.commands = map[string]commandMeter{"b": {count: 2}, "a": {count: 1}}
	h.ReapAll(t.Context(), "shutdown")
	require.Len(t, got, 2)
	assert.Equal(t, 3*time.Second, got[1].Active)
	assert.Equal(t, []CommandUse{{"a", 1}, {"b", 2}}, got[1].Commands)
}

// The first frame has nothing to compare with, so it is no input.
func TestTheFirstFrameIsNotUse(t *testing.T) {
	w := &window{key: 1}
	inst := &Inst{windows: []*window{w}, activeKey: 1}
	inst.SetUseAudit(func(WindowUse) {})
	inst.noteInput(c.NewStateManager(), time.Now())
	assert.True(t, inst.inputSeenOnce)
	assert.True(t, w.use.lastInput.IsZero())
}
