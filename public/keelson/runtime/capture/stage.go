package capture

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"

	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// FormatStage is pictures of what one window emitted into buffers, drawn
// off the window as SVG (ADR-0417 §SD5). Nothing another window drew can be
// in them: the streams are the asking window's own.
const FormatStage FormatE = "stage"

// Bounds of one stage.
const (
	// MaxStagePictures bounds the pictures of a stage.
	MaxStagePictures = 512
	// MaxStageBytes bounds the streams of a stage together.
	MaxStageBytes = 256 << 20
)

// StagePicture is one picture of a stage.
type StagePicture struct {
	// Name says what the picture is of, in the record.
	Name string
	// Stream is whole messages, as the window emitted them into a buffer.
	Stream []byte
	// IdPrefix goes before every id the picture defines, so the pictures
	// of one page share none.
	IdPrefix string
}

// Stage is what a stage request draws.
type Stage struct {
	Pictures []StagePicture
	// WidthPt is each picture's width; MaxHeightPt bounds its height, and
	// a picture ends where its content does.
	WidthPt     float32
	MaxHeightPt float32
	// BackgroundRgba is the pictures' background; none when its alpha is 0.
	BackgroundRgba uint32
	// EmbedFonts embeds a subset of each font in every picture; without
	// it the pictures name the families.
	EmbedFonts bool
}

func (inst *Stage) check() error {
	if inst == nil || len(inst.Pictures) == 0 {
		return eh.Errorf("a stage holds at least one picture")
	}
	if len(inst.Pictures) > MaxStagePictures {
		return eb.Build().Int("pictures", len(inst.Pictures)).Int("most", MaxStagePictures).Errorf("a stage holds too many pictures")
	}
	total := 0
	for i := range inst.Pictures {
		if len(inst.Pictures[i].Stream) == 0 {
			return eb.Build().Int("picture", i).Str("name", inst.Pictures[i].Name).Errorf("a picture of the stage is empty")
		}
		total += len(inst.Pictures[i].Stream)
	}
	if total > MaxStageBytes {
		return eh.Errorf("the stage's streams are larger than the bound")
	}
	for _, side := range []float32{inst.WidthPt, inst.MaxHeightPt} {
		if math.IsNaN(float64(side)) || math.IsInf(float64(side), 0) || side < 1 {
			return eh.Errorf("a stage names its width and the bound on its height, in points")
		}
	}
	return nil
}

// StageSourceI is a source that renders stages. A source without it
// renders none, and a stage asked of it is denied.
type StageSourceI interface {
	// RenderStage replays each picture's stream alone, off the window, and
	// answers through SourceStatus with one SVG per picture, in order.
	RenderStage(window uint64, stage Stage) (job string, err error)
}

// StageHandlerI carries out one obligation on a stage. A stage is drawn
// from what its window handed over, so a handler checks; there is nothing
// to cut afterwards.
type StageHandlerI interface {
	Phase() PhaseE
	Check(o Obligation) error
}

func (inst *Registry) RegisterStage(name string, h StageHandlerI) { inst.stage[name] = h }

// scopeStage: a stage is of one window, the one that asked, uncropped.
type scopeStage struct{}

func (inst scopeStage) Phase() PhaseE { return PhaseScope }

func (inst scopeStage) Check(o Obligation) error {
	if o.Scope == nil || len(o.Scope.Windows) != 1 {
		return eh.Errorf("a stage is of one window")
	}
	if o.Scope.Crop != nil {
		return eh.Errorf("a stage is not cropped")
	}
	return nil
}

// startStage starts a permitted stage's render.
func (inst *Service) startStage(req Request, scope *ScopeParams) (sourceJob string, reason string, err error) {
	if e := req.Stage.check(); e != nil {
		return "", e.Error(), nil
	}
	src, ok := inst.source.(StageSourceI)
	if !ok {
		return "", "this host renders no stage", nil
	}
	sourceJob, err = src.RenderStage(scope.Windows[0], *req.Stage)
	return
}

// finishStageLocked keeps a rendered stage's pictures for Pictures.
func (inst *Service) finishStageLocked(j *job, r SourceResult) {
	want := len(j.info.Request.Stage.Pictures)
	if len(r.Pictures) != want {
		j.status = opwire.CaptureStatus{Phase: opwire.PhaseFailed, Reason: "the render holds " + strconv.Itoa(len(r.Pictures)) +
			" pictures for a stage of " + strconv.Itoa(want)}
		return
	}
	for _, o := range j.info.Decision.Obligations {
		j.info.Obligations = append(j.info.Obligations, o.String())
	}
	h := blake3.New(32, nil)
	total := int64(0)
	for _, p := range r.Pictures {
		_, _ = h.Write(p)
		total += int64(len(p))
	}
	j.pictures = r.Pictures
	j.info.Digest = hex.EncodeToString(h.Sum(nil))
	j.info.Bytes = total
	// The request's streams are not needed again, and are large.
	names := make([]string, 0, want)
	for i := range j.info.Request.Stage.Pictures {
		names = append(names, j.info.Request.Stage.Pictures[i].Name)
	}
	j.info.Pictures = names
	j.info.Request.Stage = &Stage{WidthPt: j.info.Request.Stage.WidthPt, MaxHeightPt: j.info.Request.Stage.MaxHeightPt}
	j.status = opwire.CaptureStatus{Phase: opwire.PhaseCompleted, MediaType: "image/svg+xml", Bytes: total}
}

// Pictures returns a completed stage's pictures, one SVG document per
// picture asked, in order. They are held until Release.
func (inst *Service) Pictures(id string) (pictures [][]byte, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	j, found := inst.jobs[id]
	if !found || j.pictures == nil {
		return nil, false
	}
	return slices.Clone(j.pictures), true
}

// OwnWindow are the facts of a window asking about itself: its grant covers
// its own window and no other.
func OwnWindow(window uint64) Facts {
	return Facts{Covered: func(w uint64) bool { return w == window }}
}
