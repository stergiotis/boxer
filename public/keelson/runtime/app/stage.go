package app

// A stage is what a window has its host draw off the window (ADR-0417
// §SD5): widgets the app emitted into buffers instead of its window, each
// buffer replayed alone into a context of its own and written as SVG. It
// is how an app gets a picture of its own content that is not bounded by
// its window. Only what the app put into the buffers is drawn.

// StagePicture is one picture of a stage.
type StagePicture struct {
	// Name says what the picture is of; the host's record of the stage
	// names its pictures.
	Name string
	// Stream is what the app emitted into a buffer (bindings.CaptureStream):
	// whole messages, drawn into the root of a context of the stage's size.
	Stream []byte
	// IdPrefix goes before every id the picture's SVG defines, so pictures
	// placed in one HTML page share none.
	IdPrefix string
}

// Stage is one request: pictures of one width.
type Stage struct {
	Pictures []StagePicture
	// WidthPt is each picture's width, in points. MaxHeightPt bounds its
	// height: a picture ends where its content does.
	WidthPt     float32
	MaxHeightPt float32
	// BackgroundRgba is the pictures' background as 0xRRGGBBAA; none when
	// its alpha is 0.
	BackgroundRgba uint32
	// EmbedFonts embeds a subset of each font in every picture. Without
	// it the pictures name the font families, and whoever places them
	// supplies the faces.
	EmbedFonts bool
}

// StagePhaseE is where a stage stands.
type StagePhaseE uint8

const (
	// StagePhaseRunning is a stage whose pictures are not all drawn.
	StagePhaseRunning StagePhaseE = iota
	// StagePhaseCompleted has every picture.
	StagePhaseCompleted
	// StagePhaseRefused was not started: the host renders none, or its policy
	// denied this one. Reason says which.
	StagePhaseRefused
	// StagePhaseFailed was started and did not complete.
	StagePhaseFailed
)

// StageResult is a stage as the host reports it.
type StageResult struct {
	Phase  StagePhaseE
	Reason string
	// Pictures are a completed stage's SVG documents, one per picture
	// asked, in order.
	Pictures [][]byte
}

// StageHostI is the host's side of a stage, as StaticFrameContext takes it.
type StageHostI interface {
	// RenderStage starts a stage for the window; refusal says why none was
	// started.
	RenderStage(stage Stage) (job string, refusal string)
	// StageResult reports a stage; a completed or failed one is reported
	// once and then forgotten.
	StageResult(job string) (res StageResult)
}

// SetStageHost installs the host's stage renderer for the window carrying
// this context (ADR-0417 §SD5); nil removes it.
func (inst *StaticFrameContext) SetStageHost(h StageHostI) {
	inst.stage = h
}

func (inst *StaticFrameContext) RenderStage(stage Stage) (job string, refusal string) {
	if inst.stage == nil {
		return "", "this host draws nothing off the window"
	}
	return inst.stage.RenderStage(stage)
}

func (inst *StaticFrameContext) StageResult(job string) (res StageResult) {
	if inst.stage == nil {
		return StageResult{Phase: StagePhaseRefused, Reason: "this host draws nothing off the window"}
	}
	return inst.stage.StageResult(job)
}
