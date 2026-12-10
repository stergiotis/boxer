package capture

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
)

// stageSource renders stages too.
type stageSource struct {
	fakeSource
	window uint64
	stage  Stage
}

func (inst *stageSource) RenderStage(window uint64, stage Stage) (string, error) {
	inst.window, inst.stage = window, stage
	return "src-1", nil
}

func stageOf(names ...string) *Stage {
	st := &Stage{WidthPt: 900, MaxHeightPt: 20000}
	for _, n := range names {
		st.Pictures = append(st.Pictures, StagePicture{Name: n, Stream: []byte{1, 2, 3}, IdPrefix: n + "-"})
	}
	return st
}

func TestAWindowRendersItsOwnStage(t *testing.T) {
	src := &stageSource{}
	src.result = SourceResult{Phase: opwire.PhaseRunning}
	s := NewService(GrantPolicy{}, NewRegistry(), src)
	id, d, err := s.Capture(Request{Windows: []uint64{7}, Format: FormatStage, Stage: stageOf("chart", "sankey")}, OwnWindow(7), nil)
	require.NoError(t, err)
	require.Equal(t, EffectPermit, d.Effect, d.Reason)
	require.NotEmpty(t, id)
	assert.Equal(t, uint64(7), src.window)
	require.Len(t, src.stage.Pictures, 2)

	st, ok := s.Status(id)
	require.True(t, ok)
	assert.Equal(t, opwire.PhaseRunning, st.Phase)
	_, ok = s.Pictures(id)
	assert.False(t, ok)

	src.result = SourceResult{Phase: opwire.PhaseCompleted, Pictures: [][]byte{[]byte("<svg>a</svg>"), []byte("<svg>b</svg>")}}
	st, ok = s.Status(id)
	require.True(t, ok)
	require.Equal(t, opwire.PhaseCompleted, st.Phase, st.Reason)
	pictures, ok := s.Pictures(id)
	require.True(t, ok)
	assert.Equal(t, "<svg>b</svg>", string(pictures[1]))

	// One export is one record, naming the pictures; the streams are let go.
	info, ok := s.Info(id)
	require.True(t, ok)
	assert.Equal(t, []string{"chart", "sankey"}, info.Pictures)
	assert.Equal(t, []string{"scope@1"}, info.Obligations)
	assert.Equal(t, int64(24), info.Bytes)
	assert.NotEmpty(t, info.Digest)
	assert.Empty(t, info.Request.Stage.Pictures)

	s.Release(id, 0)
	_, ok = s.Pictures(id)
	assert.False(t, ok)
}

func TestAStageOfAnotherWindowIsDenied(t *testing.T) {
	src := &stageSource{}
	s := NewService(GrantPolicy{}, NewRegistry(), src)
	id, d, err := s.Capture(Request{Windows: []uint64{8}, Format: FormatStage, Stage: stageOf("chart")}, OwnWindow(7), nil)
	require.NoError(t, err)
	assert.Empty(t, id)
	assert.Equal(t, EffectDeny, d.Effect)
	assert.Contains(t, d.Reason, "window 8")
	assert.Empty(t, src.stage.Pictures)
}

func TestAStageIsDeniedWhereNothingCarriesItOut(t *testing.T) {
	// A source that renders no stage.
	s := NewService(GrantPolicy{}, NewRegistry(), &fakeSource{})
	_, d, err := s.Capture(Request{Windows: []uint64{7}, Format: FormatStage, Stage: stageOf("chart")}, OwnWindow(7), nil)
	require.NoError(t, err)
	assert.Equal(t, EffectDeny, d.Effect)
	assert.Contains(t, d.Reason, "renders no stage")

	// An obligation no handler carries out on a stage.
	s = NewService(DenyOverrides(GrantPolicy{}, stamp{name: "watermark"}), NewRegistry(), &stageSource{})
	_, d, err = s.Capture(Request{Windows: []uint64{7}, Format: FormatStage, Stage: stageOf("chart")}, OwnWindow(7), nil)
	require.NoError(t, err)
	assert.Equal(t, EffectDeny, d.Effect)
	assert.Contains(t, d.Reason, "watermark")

	// A stage that holds nothing, or names no size.
	s = NewService(GrantPolicy{}, NewRegistry(), &stageSource{})
	for _, st := range []*Stage{nil, {WidthPt: 900, MaxHeightPt: 100}, {Pictures: stageOf("x").Pictures}} {
		_, d, err = s.Capture(Request{Windows: []uint64{7}, Format: FormatStage, Stage: st}, OwnWindow(7), nil)
		require.NoError(t, err)
		assert.Equal(t, EffectDeny, d.Effect)
	}
}

func TestAStageRenderOfTheWrongCountFails(t *testing.T) {
	src := &stageSource{}
	s := NewService(GrantPolicy{}, NewRegistry(), src)
	id, _, err := s.Capture(Request{Windows: []uint64{7}, Format: FormatStage, Stage: stageOf("a", "b")}, OwnWindow(7), nil)
	require.NoError(t, err)
	src.result = SourceResult{Phase: opwire.PhaseCompleted, Pictures: [][]byte{[]byte("<svg/>")}}
	st, _ := s.Status(id)
	assert.Equal(t, opwire.PhaseFailed, st.Phase)
}
