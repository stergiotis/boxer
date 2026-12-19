package bindings

import (
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/thestack/imzero2/metrics"
)

type ApplicationState struct {
	idStack      *WidgetIdStack
	StateManager *StateManager
	frameSeq     uint64
}

func NewApplicationState() *ApplicationState {
	return &ApplicationState{
		idStack:      NewWidgetIdStack(),
		StateManager: NewStateManager(),
	}
}
func (inst *ApplicationState) GetIdStack() *WidgetIdStack {
	return inst.idStack
}

// FrameSeq returns the number of frames started on this ApplicationState.
func (inst *ApplicationState) FrameSeq() uint64 {
	return inst.frameSeq
}

func (inst *ApplicationState) StartServersideFrame() {
	inst.frameSeq++
	metrics.Current.BeginFrame()
	inst.idStack.pushIdToStackLabeled(inst.idStack.baseSalt, "<startServersideFrame>")
	PrepareNextFrame()
}
func (inst *ApplicationState) FinishServersideFrame() {
	End()
	inst.StateManager.Reset()
	metrics.Current.BeforeSync()
	inst.StateManager.Sync()
	if inst.idStack.Depth() != 1 {
		log.Warn().Msg("nesting id stack contains items at end of frame (incorrect nesting/id handling)")
	}
	inst.idStack.Reset()
	metrics.Current.EndFrame()
}

var CurrentApplicationState = NewApplicationState()
