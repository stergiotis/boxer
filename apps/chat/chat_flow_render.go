package chat

import (
	"context"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/observability/eh"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
)

const (
	// flowLiveEvery is the least time between two reads of the flow while
	// a turn or a sub-run is running: their bars grow, and a sub-run's
	// calls do not move the conversation's journal.
	flowLiveEvery = 2 * time.Second

	tipFlowScope   = "What followed your last message — the turn, the sub-runs it started and the turns their answers woke — or every turn of the conversation."
	tipFlowRefresh = "Read the conversation's and its sub-runs' journals again."
	flowEmpty      = "No turn yet. The flow of a turn appears here once the model has answered."
	// flowHint names the gesture and the one thing the colours do not say.
	flowHint = "Hover a bar for its numbers. A tools bar above a sub-run's row is the call that waits for it."
)

// The flags' colours, apart from those of the near and far bars.
const (
	flowMarkDone   int32 = 3
	flowMarkFailed int32 = 5
)

// flowView is the Analytics panel's Flow section (ADR-0412 §SD11): the
// flow last read, the job that reads it, and the timeline that draws it.
type flowView struct {
	job   bgjob.Runner[flowRunModel]
	model *flowRunModel
	err   string
	// all widens the scope from the last message to the conversation.
	all bool
	// What the last read started from: stale when any differs.
	conv    string
	entries uint32
	running int
	scope   bool
	// tl draws the last message on an axis of seconds from its start and
	// the whole conversation on the clock; the axis is fixed when a
	// timeline is made, so there is one of each.
	tl [2]*timeline.Timeline
	// drawn is the model a timeline holds, by scope.
	drawn  [2]*flowRunModel
	events [2][]*layout.IntervalEvent
}

// flowTone is an activity's colour, in the picture and its legend.
func flowTone(a flowActivityE) styletokens.RGBA8 {
	switch a {
	case flowNear:
		return styletokens.QualitativeCycle(0)
	case flowFar:
		return styletokens.QualitativeCycle(1)
	case flowTools:
		return styletokens.NeutralTextDisabled
	case flowWaiting:
		return styletokens.WarningDefault
	}
	return styletokens.QualitativeCycle(2)
}

func flowColors() (cs []color.Color) {
	for a := range flowActivities {
		cs = append(cs, color.Hex(flowTone(a).AsHex()).Keep())
	}
	return
}

// flowSource is what a read of the flow starts from: the conversation's
// entries as its writer holds them, and where its sub-runs' runs are kept.
func (inst *coordinator) flowSource() (conv []agentrun.Entry, store agentrun.StoreI, owner string, run uint64) {
	w := inst.journalNow()
	if w == nil {
		return
	}
	conv, run = w.Entries(), w.Run().Id
	inst.mu.Lock()
	store, owner = inst.store, inst.ownerAppLocked()
	inst.mu.Unlock()
	return
}

// readFlow reads the sub-runs' runs and builds the flow. It reads the
// store, so it runs off the render thread.
func readFlow(ctx context.Context, conv []agentrun.Entry, store agentrun.StoreI, owner string, run uint64, all bool) (m *flowRunModel, err error) {
	var children []flowChild
	if store != nil && run != 0 {
		var runs []agentrun.Run
		if runs, err = store.ListRuns(ctx, owner, 0); err != nil {
			err = eh.Errorf("list the sub-runs' runs: %w", err)
			return
		}
		for _, r := range runs {
			if r.ParentRun != run {
				continue
			}
			var entries []agentrun.Entry
			if entries, err = store.Entries(ctx, r.Id, 0); err != nil {
				err = eh.Errorf("read a sub-run's run: %w", err)
				return
			}
			children = append(children, flowChild{parentKey: r.ParentKey, entries: entries})
		}
	}
	m = flowOf(conv, children, !all, time.Now())
	return
}

// refreshFlow lands a finished read and starts another when what it read
// from has moved.
func (inst *App) refreshFlow(force bool) {
	fv := &inst.flow
	if res, _, ok := fv.job.TakeResult(); ok {
		fv.model, fv.err = res, ""
	} else if snap := fv.job.Snapshot(); snap.State == bgjob.StateFailed {
		fv.job.Invalidate()
		fv.err = "Could not read the flow"
		if snap.Err != nil {
			fv.err += ": " + snap.Err.Error()
		}
	}
	if inst.coord == nil || fv.job.Running() {
		return
	}
	var entries uint32
	if w := inst.coord.journalNow(); w != nil {
		entries = w.Len()
	}
	running := inst.coord.runningSubruns()
	if inst.pending != nil {
		running++
	}
	stale := force || fv.conv != inst.conv.id || fv.entries != entries || fv.running != running || fv.scope != fv.all
	if !stale && fv.err == "" && fv.model != nil && running > 0 && time.Since(fv.model.at) > flowLiveEvery {
		stale = true
	}
	if fv.model == nil && fv.err == "" {
		stale = true
	}
	if !stale {
		return
	}
	if fv.conv != inst.conv.id {
		fv.model, fv.err = nil, ""
	}
	fv.conv, fv.entries, fv.running, fv.scope = inst.conv.id, entries, running, fv.all
	conv, store, owner, run := inst.coord.flowSource()
	all := fv.all
	// Not a task: it re-runs through a turn (see App.tasks).
	fv.job.Start(nil, bgjob.Spec{Kind: "chat-flow", Title: "the conversation's flow"},
		func(ctx context.Context) (*flowRunModel, error) {
			return readFlow(ctx, conv, store, owner, run, all)
		})
}

// renderFlow is the Analytics panel's Flow section: who worked when.
func (inst *App) renderFlow(w float32) {
	if inst.coord == nil {
		return
	}
	sectionhead.New("Flow").Send()
	fv := &inst.flow
	refresh := false
	for range c.HorizontalTop().KeepIter() {
		for range c.HoverText(tipFlowScope).KeepIter() {
			selector.Segmented(inst.ids, "flow-scope", &fv.all).Option(false, "Since your last message").Option(true, "All").Send()
		}
		for range c.HoverText(tipFlowRefresh).KeepIter() {
			refresh = c.Button(inst.ids.PrepareStr("flow-refresh"), atomsSurfaceRefresh).AccessibleName("Refresh the flow").SendResp().HasPrimaryClicked()
		}
		if fv.job.Running() && fv.model == nil {
			c.Spinner().Send()
		}
	}
	inst.refreshFlow(refresh)
	if fv.err != "" {
		c.Label(fv.err).Wrap().Send()
	}
	m := fv.model
	if m == nil || len(m.spans)+len(m.marks) == 0 {
		if fv.err == "" && !fv.job.Running() {
			weak(flowEmpty)
		}
		return
	}
	c.Label(m.summary()).Wrap().Send()
	inst.renderFlowTimeline(m, w)
	used := [flowActivities]bool{}
	for _, s := range m.spans {
		used[s.act] = true
	}
	for range c.HorizontalWrapped().KeepIter() {
		for a := range flowActivities {
			if !used[a] {
				continue
			}
			// The mark carries the colour, the word the reader's own ink.
			for rt := range c.RichTextLabelColored(color.Hex(flowTone(a).AsHex()), color.Transparent, "■") {
				rt.Small()
			}
			for rt := range c.RichTextLabel(a.String()) {
				rt.Small()
			}
		}
	}
	weak(flowHint)
	for i, k := range m.marks {
		for rt := range c.RichTextLabel("#" + strconv.Itoa(i+1) + " at " + k.at.Local().Format("15:04:05") + " · " + k.line()) {
			rt.Small()
		}
	}
	for _, r := range m.rows {
		for rt := range c.RichTextLabel(r.line()) {
			rt.Small()
		}
	}
}

// renderFlowTimeline draws m: a row per run, a bar per span.
func (inst *App) renderFlowTimeline(m *flowRunModel, w float32) {
	fv := &inst.flow
	i := 0
	if fv.all {
		i = 1
	}
	if fv.tl[i] == nil {
		opts := timeline.Options{ContainerWidth: w, IntervalColors: flowColors(), LockedView: true, TimeZone: time.Local}
		key := "chat-flow-last"
		if fv.all {
			key = "chat-flow-all"
		} else {
			opts.OffsetAxis = true
		}
		fv.tl[i] = timeline.New(inst.ids, key, nil, opts)
	}
	tl := fv.tl[i]
	tl.Opts.ContainerWidth = w
	if fv.drawn[i] != m {
		fv.drawn[i] = m
		// The last message is drawn from zero, the conversation on the
		// clock.
		units := func(t time.Time) int64 {
			if fv.all {
				return t.UnixMilli()
			}
			return t.Sub(m.from).Milliseconds()
		}
		events := make([]*layout.IntervalEvent, 0, len(m.spans))
		for _, s := range m.spans {
			note := s.note
			if s.open {
				note += " · still running"
			}
			events = append(events, &layout.IntervalEvent{FromMS: units(s.from), ToMS: max(units(s.to), units(s.from)), KindID: int32(s.act),
				Intensity: 1, LaneHint: m.rows[s.row].label, Note: s.act.String() + " · " + note})
		}
		fv.events[i] = events
		tl.SetIntervals(events)
		// A numbered flag per migration; the line under the picture with
		// its number says what it was, so the colour is not alone in it.
		marks := make([]*layout.Annotation, 0, len(m.marks))
		for j, k := range m.marks {
			tone := flowMarkDone
			if k.stayed {
				tone = flowMarkFailed
			}
			marks = append(marks, &layout.Annotation{TMS: units(k.at), Number: int32(j + 1), PaletteIdx: tone, Label: k.line()})
		}
		tl.SetAnnotations(marks)
		lo, hi := units(m.from), units(m.to)
		pad := max((hi-lo)/40, 1)
		tl.SetRangeUnits(lo-pad, hi+pad)
	}
	tl.Render()
}
