package bindings_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/observability/ph"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestRunIsolatedCommitsWireBindingsAndIdsOnSuccess(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	ids := c.NewWidgetIdStack()
	var flag bool
	res := c.RunIsolated(func() {
		id := ids.PrepareStr("ok-btn").Derive()
		c.CurrentApplicationState.StateManager.AddR10Databinding(id, &flag)
		c.Label("Healthy").Send()
	}, ids)

	require.False(t, res.Panicked)
	require.NoError(t, res.Err)
	ops, err := egui2test.Opcodes(take())
	require.NoError(t, err)
	assert.Contains(t, ops, c.FuncProcIdLabel)
	assert.Equal(t, 0, ids.Depth())
}

func TestRunIsolatedRollsBackWireCapturesIdsSeenIdsAndBindingsOnPanic(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	var violations []string
	prevHook := c.OnIdViolation(func(what string, _ uint64) {
		violations = append(violations, what)
	})
	defer func() { _ = c.OnIdViolation(prevHook) }()

	ids := c.NewWidgetIdStack()
	outerId := ids.PrepareStr("outer").DeriveStacked()
	defer ids.PopIdFromStackChecked(outerId)

	// Emit a pre-existing widget whose id must remain in seenIds after rollback.
	c.Button(ids.PrepareStr("kept-btn"), c.Atoms().Text("Kept").Keep()).Send()
	before := take()
	require.NotEmpty(t, before)

	var preBool bool
	preBindingId := uint64(0x1111)
	c.CurrentApplicationState.StateManager.AddR10Databinding(preBindingId, &preBool)

	var doomedBool bool
	doomedBindingId := uint64(0x2222)

	res := c.RunIsolated(func() {
		// Open container without closing + raw unclosed capture + databinding + unconsumed PrepareStr.
		c.Horizontal().Send()
		c.Button(ids.PrepareStr("reusable-btn"), c.Atoms().Text("Doomed").Keep()).Send()
		c.CurrentApplicationState.StateManager.AddR10Databinding(doomedBindingId, &doomedBool)
		typed.GetCurrentFffiVar().BeginCapture(new(bytes.Buffer), binary.LittleEndian)
		ids.PushIdToStack(0xdeadbeef)
		ids.PrepareStr("unconsumed-prepare")
		panic("mid-frame boom")
	}, ids)

	require.True(t, res.Panicked)
	assert.Equal(t, "mid-frame boom", res.Summary)
	assert.ErrorIs(t, res.Err, ph.ErrPanic)
	assert.Contains(t, res.Stack, "TestRunIsolatedRollsBackWireCapturesIdsSeenIdsAndBindingsOnPanic")

	// Zero wire bytes escaped.
	assert.Empty(t, take(), "no wire bytes from the panicked scope may reach the channel")
	// Leaked capture unwound.
	assert.False(t, typed.GetCurrentFffiVar().IsCapturing())
	assert.Equal(t, 0, typed.GetCurrentFffiVar().CaptureDepth())
	// Stack depth and prepared state cleanly restored.
	assert.Equal(t, 1, ids.Depth())
	// Re-emitting "reusable-btn" in fallback UI triggers zero duplicate-id violations.
	c.Button(ids.PrepareStr("reusable-btn"), c.Atoms().Text("Fallback").Keep()).Send()
	assert.Empty(t, violations)
	// Pre-existing databinding survived; doomed databinding was discarded.
	var foundPre, foundDoomed bool
	for id := range c.CurrentApplicationState.StateManager.IterateDatabindingWidgetsByBPtr(&preBool) {
		if id == preBindingId {
			foundPre = true
		}
	}
	for id := range c.CurrentApplicationState.StateManager.IterateDatabindingWidgetsByBPtr(&doomedBool) {
		if id == doomedBindingId {
			foundDoomed = true
		}
	}
	assert.True(t, foundPre, "pre-existing databinding must survive rollback")
	assert.False(t, foundDoomed, "panicked scope's databinding must be rolled back")
}

func TestRunIsolatedRejectsInlineFetcherInsideStaging(t *testing.T) {
	_, reset := egui2test.InstallRecording()
	defer reset()

	ids := c.NewWidgetIdStack()
	res := c.RunIsolated(func() {
		c.Label("Before fetch").Send()
		c.NewFetcher().FetchF1KeyPressed()
	}, ids)

	require.True(t, res.Panicked)
	assert.ErrorIs(t, res.Err, ph.ErrPanic)
	assert.Contains(t, res.Summary, "fetcher opcode")
	assert.False(t, typed.GetCurrentFffiVar().IsStaging())
}

func TestRunIsolatedRollsBackLeakedCaptureOnNormalReturn(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	ids := c.NewWidgetIdStack()
	res := c.RunIsolated(func() {
		c.Label("Before leak").Send()
		typed.GetCurrentFffiVar().BeginCapture(new(bytes.Buffer), binary.LittleEndian)
		// Returns normally without EndCapture().
	}, ids)

	require.True(t, res.Panicked)
	assert.ErrorIs(t, res.Err, ph.ErrPanic)
	assert.Contains(t, res.Summary, "unclosed capture scope")
	assert.Empty(t, take())
	assert.Equal(t, 0, typed.GetCurrentFffiVar().CaptureDepth())
}

func TestRunIsolatedWithTeeStreamCommitsAndRollsBack(t *testing.T) {
	take, reset := egui2test.InstallRecording()
	defer reset()

	ids := c.NewWidgetIdStack()
	var buf bytes.Buffer
	res := c.RunIsolated(func() {
		for range c.TeeStream(&buf) {
			c.Label("Teed").Send()
		}
	}, ids)
	require.False(t, res.Panicked)
	ops, err := egui2test.Opcodes(take())
	require.NoError(t, err)
	assert.Contains(t, ops, c.FuncProcIdLabel)
	assert.NotEmpty(t, buf.Bytes())

	// Now panic inside TeeStream: nothing escapes to the wire.
	buf.Reset()
	res = c.RunIsolated(func() {
		for range c.TeeStream(&buf) {
			c.Label("Teed boom").Send()
			panic("inside tee")
		}
	}, ids)
	require.True(t, res.Panicked)
	assert.Empty(t, take())
	assert.False(t, typed.GetCurrentFffiVar().IsCapturing())
	assert.False(t, typed.GetCurrentFffiVar().IsStaging())
}
