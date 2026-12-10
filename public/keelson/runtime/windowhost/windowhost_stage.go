package windowhost

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Stages (ADR-0417 §SD5). A window hands the host streams it emitted into
// buffers; the host replays each alone, off the window, and hands back one
// SVG per stream. The request goes through a capture service of the host's
// own, and the render waits in the queue the captures wait in, so a stage
// and a capture do not take each other's answer from the client.

// RenderStage queues a stage for the capture service (capture.StageSourceI).
func (inst *Inst) RenderStage(window uint64, stage capture.Stage) (job string, err error) {
	inst.caps.mu.Lock()
	defer inst.caps.mu.Unlock()
	if inst.caps.jobs == nil {
		inst.caps.jobs = make(map[string]*captureJob)
	}
	// A stage whose window closed before it asked for the pictures is
	// forgotten here, with what it holds.
	for id, old := range inst.caps.jobs {
		if old.stage && old.status.Phase != opwire.PhaseRunning && time.Since(old.requested) > 4*captureTimeout {
			delete(inst.caps.jobs, id)
		}
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	job = "cap-" + hex.EncodeToString(b[:])
	j := &captureJob{id: job, requested: time.Now(), stage: true,
		status: opwire.CaptureStatus{Phase: opwire.PhaseRunning},
		pixel:  &pixelJob{keys: []WindowKeyT{WindowKeyT(window)}, format: replayFormatSvg, stage: capture.NewStageReplay(stage)}}
	inst.caps.jobs[job] = j
	inst.caps.pixelQueue = append(inst.caps.pixelQueue, j)
	return
}

// stageStepLocked advances the stage in flight by one frame; done says the
// job left the host's hands.
func (inst *Inst) stageStepLocked(j *captureJob, sm *c.StateManager) (done bool) {
	replay := j.pixel.stage
	res, done, progressed := replay.Step(sm, func() uint64 {
		inst.caps.nextRequestId++
		return inst.caps.nextRequestId
	})
	if progressed {
		// Each picture has the capture's time to itself.
		j.requested = time.Now()
	}
	switch {
	case done:
		inst.caps.pixelActive = nil
		if replay.Holes > 0 {
			// Textures the live window never drew: pictures with holes.
			inst.logger.Warn().Uint64("refusedUploads", replay.Holes).Str("job", j.id).
				Msg("windowhost: a stage has textures it could not draw")
		}
		if res.Phase == opwire.PhaseCompleted {
			j.result = res
		}
		j.status = opwire.CaptureStatus{Phase: res.Phase, Reason: res.Reason}
		j.pixel.stage = nil
	case time.Since(j.requested) > captureTimeout:
		inst.failPixelJobLocked(j, "the client did not answer the stage in time")
		done = true
	}
	return
}

// stageHost is one window's stage capability (app.StageHostI): what its
// frame context calls.
type stageHost struct {
	inst *Inst
	key  WindowKeyT
	app  app.AppIdT
	// jobs are the stages this window started: a window is told of no
	// other's. The window's frame and its reaping both touch them.
	mu   sync.Mutex
	jobs map[string]struct{}
}

var _ app.StageHostI = (*stageHost)(nil)

// stages is the host's capture service for stages, made at first use, and
// each open window's stage capability.
type stages struct {
	once  sync.Once
	svc   *capture.Service
	mu    sync.Mutex
	hosts map[WindowKeyT]*stageHost
}

// newStageHost is the stage capability of the window key.
func (inst *Inst) newStageHost(key WindowKeyT, appId app.AppIdT) (h *stageHost) {
	h = &stageHost{inst: inst, key: key, app: appId}
	inst.stages.mu.Lock()
	if inst.stages.hosts == nil {
		inst.stages.hosts = make(map[WindowKeyT]*stageHost)
	}
	inst.stages.hosts[key] = h
	inst.stages.mu.Unlock()
	return
}

// releaseStages forgets the stages a closing window started and did not
// collect: nobody is left to ask for their pictures.
func (inst *Inst) releaseStages(key WindowKeyT) {
	inst.stages.mu.Lock()
	h := inst.stages.hosts[key]
	delete(inst.stages.hosts, key)
	inst.stages.mu.Unlock()
	if h == nil {
		return
	}
	h.mu.Lock()
	jobs := h.jobs
	h.jobs = nil
	h.mu.Unlock()
	for id := range jobs {
		inst.stageService().Release(id, 0)
	}
}

func (inst *Inst) stageService() *capture.Service {
	inst.stages.once.Do(func() {
		inst.stages.svc = capture.NewService(capture.GrantPolicy{}, capture.NewRegistry(), inst)
	})
	return inst.stages.svc
}

func (inst *stageHost) RenderStage(stage app.Stage) (job string, refusal string) {
	st := capture.Stage{WidthPt: stage.WidthPt, MaxHeightPt: stage.MaxHeightPt,
		BackgroundRgba: stage.BackgroundRgba, EmbedFonts: stage.EmbedFonts,
		Pictures: make([]capture.StagePicture, 0, len(stage.Pictures))}
	names := make([]string, 0, len(stage.Pictures))
	for _, p := range stage.Pictures {
		st.Pictures = append(st.Pictures, capture.StagePicture{Name: p.Name, Stream: p.Stream, IdPrefix: p.IdPrefix})
		names = append(names, p.Name)
	}
	window := uint64(inst.key)
	req := capture.Request{Windows: []uint64{window}, Format: capture.FormatStage, Stage: &st}
	id, d, err := inst.inst.stageService().Capture(req, capture.OwnWindow(window), nil)
	switch {
	case err != nil:
		refusal = err.Error()
	case d.Effect != capture.EffectPermit:
		refusal = d.Reason
	}
	if refusal != "" {
		inst.inst.logger.Info().Uint64("window", window).Str("app", string(inst.app)).Strs("pictures", names).
			Str("decision", "deny").Str("policy", d.Policy).Str("reason", refusal).Msg("windowhost: stage")
		return "", refusal
	}
	inst.mu.Lock()
	if inst.jobs == nil {
		inst.jobs = make(map[string]struct{})
	}
	inst.jobs[id] = struct{}{}
	inst.mu.Unlock()
	// The render starts with the next frame.
	c.RequestRepaint()
	return id, ""
}

func (inst *stageHost) StageResult(job string) (res app.StageResult) {
	inst.mu.Lock()
	_, mine := inst.jobs[job]
	inst.mu.Unlock()
	if !mine {
		return app.StageResult{Phase: app.StagePhaseRefused, Reason: "this window started no stage by that name"}
	}
	forget := func() {
		inst.mu.Lock()
		delete(inst.jobs, job)
		inst.mu.Unlock()
	}
	svc := inst.inst.stageService()
	st, ok := svc.Status(job)
	if !ok {
		forget()
		return app.StageResult{Phase: app.StagePhaseFailed, Reason: "the stage is gone"}
	}
	switch st.Phase {
	case opwire.PhaseRunning:
		return app.StageResult{Phase: app.StagePhaseRunning}
	case opwire.PhaseCompleted:
		res.Phase = app.StagePhaseCompleted
		res.Pictures, _ = svc.Pictures(job)
	case opwire.PhaseRefused:
		res = app.StageResult{Phase: app.StagePhaseRefused, Reason: st.Reason}
	default:
		res = app.StageResult{Phase: app.StagePhaseFailed, Reason: st.Reason}
	}
	// One export is one record, naming the pictures drawn (ADR-0417 §SD5).
	info, _ := svc.Info(job)
	inst.inst.logger.Info().Uint64("window", uint64(inst.key)).Str("app", string(inst.app)).Strs("pictures", info.Pictures).
		Str("decision", "permit").Str("policy", info.Decision.Policy).Strs("obligations", info.Obligations).
		Str("phase", st.Phase.String()).Str("reason", st.Reason).Str("digest", info.Digest).Int64("bytes", info.Bytes).
		Msg("windowhost: stage")
	svc.Release(job, 0)
	forget()
	return
}
