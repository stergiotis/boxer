package chat

import (
	"encoding/json/v2"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
)

// Context length and compaction history read from a conversation's journal
// (ADR-0316): one point per main model call — both what the provider reported
// and what the compaction plan's anchored meter sized — plus every elision,
// summary, superseded-read batch, refusal, failed summary, recall and lane
// migration, with pre- and post-event sizes and the uncompacted counterfactual.
// Reading the journal covers the full session, resumed runs included.

// aliasContext is the ad-hoc dataset Open in play publishes the context
// history under.
const aliasContext = "chat_context"

// contextEventKindE classifies a compaction or context-shaping event in the
// conversation's journal.
type contextEventKindE uint8

const (
	ctxEventElideTurn contextEventKindE = iota
	ctxEventElideRound
	ctxEventSummary
	ctxEventSupersede
	ctxEventRefused
	ctxEventFailed
	ctxEventRecall
	ctxEventMigration
)

func (inst contextEventKindE) String() string {
	switch inst {
	case ctxEventElideTurn:
		return "elide_turn"
	case ctxEventElideRound:
		return "elide_round"
	case ctxEventSummary:
		return "summary"
	case ctxEventSupersede:
		return "superseded"
	case ctxEventRefused:
		return "refused"
	case ctxEventFailed:
		return "failed"
	case ctxEventRecall:
		return "recall"
	case ctxEventMigration:
		return "migration"
	}
	return "event"
}

func (inst contextEventKindE) displayName() string {
	switch inst {
	case ctxEventElideTurn:
		return "elide (turn cut)"
	case ctxEventElideRound:
		return "elide (round cut)"
	case ctxEventSummary:
		return "summary"
	case ctxEventSupersede:
		return "superseded reads"
	case ctxEventRefused:
		return "compaction refused"
	case ctxEventFailed:
		return "summariser failed"
	case ctxEventRecall:
		return "recall"
	case ctxEventMigration:
		return "migration"
	}
	return "event"
}

// isReduction reports whether the event reduces projected context length.
func (inst contextEventKindE) isReduction() bool {
	return inst == ctxEventElideTurn || inst == ctxEventElideRound || inst == ctxEventSummary || inst == ctxEventSupersede
}

// contextSpec holds the profile and per-lane context limits used to compute
// threshold lines for each call in the journal.
type contextSpec struct {
	profile      ProfileT
	defaultLimit int32
	laneLimits   map[string]int32
}

func (inst contextSpec) limitFor(lane string) int64 {
	if lane != "" && len(inst.laneLimits) > 0 {
		if n := inst.laneLimits[lane]; n > 0 {
			return int64(n)
		}
	}
	if inst.defaultLimit > 0 {
		return int64(inst.defaultLimit)
	}
	return 0
}

// contextCall is one main-conversation model call (excluding title and
// summariser side calls).
type contextCall struct {
	index        int
	turn         int
	round        int
	turnId       string
	callId       string
	ordinal      uint32
	at           time.Time
	lane         string
	promptTokens int64
	outputTokens int64
	estimated    int64
	fixed        int64
	uncompacted  int64
	limit        int64
	trigger      int64
	target       int64
	messages     uint32
	tools        uint32
	open         bool
}

// contextEvent is one compaction, superseding, refusal, recall or migration
// event recorded in the journal.
type contextEvent struct {
	kind       contextEventKindE
	callX      float64
	beforeCall int
	turn       int
	ordinal    uint32
	at         time.Time
	before     int64
	after      int64
	cut        uint32
	from       uint32
	count      int
	summaryIn  int64
	summaryOut int64
	note       string
}

// contextPlotSeries holds pre-built float64 slices for one X-axis mode so
// rendering allocates nothing per frame.
type contextPlotSeries struct {
	// Prompt tokens (provider-reported InputTokens > 0).
	repXs []float64
	repYs []float64
	// Estimated (plan's anchored size, including pre/post-compaction sawtooth vertices).
	estXs []float64
	estYs []float64
	// Fixed overhead (system prompt + tools).
	fixedXs []float64
	fixedYs []float64
	// Uncompacted counterfactual (estimated size had no compaction or superseding run).
	uncompXs []float64
	uncompYs []float64
	// Stepped threshold series (used when thresholds change across calls, e.g. migration
	// or fixed anchoring; constant thresholds use InfLinesH).
	stepXs    []float64
	limitYs   []float64
	triggerYs []float64
	targetYs  []float64
	// Event marker coordinates by visual category.
	elideXs, elideYs         []float64
	summaryXs, summaryYs     []float64
	supersedeXs, supersedeYs []float64
	recallXs, recallYs       []float64
	alertXs, alertYs         []float64
	// Per-call and per-event x coordinates for hit-test overlays and drop connectors.
	callXs  []float64
	callYs  []float64
	eventXs []float64
	eventYs []float64
}

// contextModel is the conversation's context length and compaction history.
type contextModel struct {
	calls  []contextCall
	events []contextEvent
	at     time.Time

	// Summary tallies.
	elides      int
	elideRounds int
	summaries   int
	supersedes  int
	refused     int
	failed      int
	recalls     int
	migrations  int
	reportedN   int
	peakPrompt  int64
	peakEst     int64
	peakUncomp  int64
	lastFixed   int64
	lastLimit   int64
	lastTrigger int64
	lastTarget  int64

	// Whether each threshold is constant across all calls with a known limit.
	hasLimit        bool
	limitConstant   bool
	triggerConstant bool
	targetConstant  bool
	hasFixed        bool

	// Pre-built plot slices: [0] = By call, [1] = Over time.
	byCall contextPlotSeries
	byTime contextPlotSeries
	from   time.Time
	to     time.Time
}

// hasCompactions reports whether any compaction or superseding edit occurred.
func (inst *contextModel) hasCompactions() bool {
	return inst.elides+inst.summaries+inst.supersedes > 0
}

// hasEvents reports whether any compaction, superseding, refusal, recall or
// migration event occurred.
func (inst *contextModel) hasEvents() bool {
	return len(inst.events) > 0
}

// contextHistoryOf folds a conversation's journal entries into its context
// length trajectory and compaction events. It is pure and safe off the render
// thread.
func contextHistoryOf(entries []agentrun.Entry, spec contextSpec, now time.Time) (m *contextModel) {
	m = &contextModel{at: now}
	if len(entries) == 0 {
		return
	}
	if spec.profile.Id == "" {
		spec.profile = profileNow()
	}
	es := slices.Clone(entries)
	slices.SortFunc(es, func(a, b agentrun.Entry) int { return int(a.Ordinal) - int(b.Ordinal) })
	order := sectionOrder()

	// Index side calls (title, summariser), replies, outcomes and ordinals.
	sideCalls := make(map[string]string, 8)
	replies := make(map[string]*agentrun.Entry, 32)
	byOrdinal := make(map[uint32]agentrun.Entry, len(es))
	for i := range es {
		e := &es[i]
		byOrdinal[e.Ordinal] = *e
		switch e.Kind {
		case agentrun.KindIntent:
			switch {
			case e.Compact != nil:
				sideCalls[e.Key] = "summarise"
			case e.Name == "title":
				sideCalls[e.Key] = "title"
			}
		case agentrun.KindReply:
			if _, seen := replies[e.Key]; !seen {
				replies[e.Key] = e
			}
		}
	}

	// Track provider anchoring state exactly as projection.PlanCompaction /
	// lastReported does: the most recent KindReply sets (repTokens, baseTokens).
	var repTokens int64
	var baseTokens int64

	anchor := func(b projection.Batch) int64 {
		n := projection.Tokens(b)
		if repTokens > 0 && baseTokens > 0 {
			if moved := repTokens + n - baseTokens; moved > n {
				n = moved
			}
		}
		return n
	}
	anchoredSize := func(prefix []agentrun.Entry) int64 {
		return anchor(projection.Fold(prefix, order))
	}
	anchoredFixed := func(prefix []agentrun.Entry) int64 {
		b := projection.Fold(prefix, order)
		fixed := projection.Batch{Tools: b.Tools}
		for _, msg := range b.Messages {
			if msg.Part == projection.PartHead {
				fixed.Messages = append(fixed.Messages, msg)
			}
		}
		return anchor(fixed)
	}

	// uncompPrefix mirrors es[:i] with KindCompact, its immediately re-told
	// snapshot notes, and KindEdit{Form: formSupersede} omitted so we can
	// compute the counterfactual uncompacted length when any compaction ran.
	uncompPrefix := make([]agentrun.Entry, 0, len(es))
	uncompDiverged := false
	skipSnapshotsAfterCompact := false

	uncompactedSize := func(est int64) int64 {
		if !uncompDiverged {
			return est
		}
		b := projection.Fold(uncompPrefix, order)
		n := projection.Tokens(b)
		if repTokens > 0 && baseTokens > 0 {
			if overhead := repTokens - baseTokens; overhead > 0 {
				n += overhead
			}
		}
		return max(n, est)
	}

	turnNums := make(map[string]int, 16)
	turnOf := func(id string) int {
		if id == "" {
			return len(turnNums)
		}
		if n, ok := turnNums[id]; ok {
			return n
		}
		n := len(turnNums) + 1
		turnNums[id] = n
		return n
	}

	// pendingEvents holds events (supersede, elide, summary, refused, failed,
	// migration) that occurred after the previous call and before the next.
	var pendingEvents []int

	assignPending := func(beforeCall int) {
		if len(pendingEvents) == 0 {
			return
		}
		var redIdxs []int
		for _, idx := range pendingEvents {
			ev := &m.events[idx]
			ev.beforeCall = beforeCall
			if ev.kind == ctxEventMigration {
				ev.callX = max(float64(beforeCall)-0.45, 0.55)
			} else {
				redIdxs = append(redIdxs, idx)
			}
		}
		k := len(redIdxs)
		for pos, idx := range redIdxs {
			if k == 1 {
				m.events[idx].callX = max(float64(beforeCall)-0.18, 0.5)
			} else {
				// Spread multiple pre-call events cleanly in [beforeCall-0.36, beforeCall-0.12].
				frac := float64(pos) / float64(k-1)
				m.events[idx].callX = max(float64(beforeCall)-0.36+0.24*frac, 0.5)
			}
		}
		pendingEvents = pendingEvents[:0]
	}

	// summariserCosts sums the summariser outcome tokens for a compact entry
	// at index idx (target cut ordinal).
	summariserCosts := func(idx int, target uint32, turn string) (in int64, out int64, parts int) {
		prefix := "compact#" + strconv.FormatUint(uint64(target), 10)
		for j := idx - 1; j >= 0; j-- {
			o := &es[j]
			if o.Kind == agentrun.KindCompact {
				break
			}
			if turn != "" && o.Turn != "" && o.Turn != turn {
				break
			}
			if o.Kind == agentrun.KindOutcome && o.Reply != nil && (o.Key == prefix || strings.HasPrefix(o.Key, prefix+"/")) {
				in += int64(o.Reply.InputTokens)
				out += int64(o.Reply.OutputTokens)
				parts++
			}
		}
		return
	}

	for i := 0; i < len(es); i++ {
		e := es[i]

		// Track whether we are still in the re-told snapshot notes directly
		// after a KindCompact entry.
		if skipSnapshotsAfterCompact {
			if e.Kind == agentrun.KindNote && e.Form == agentrun.FormSnapshot {
				// Skip re-told snapshot in uncompPrefix; do not emit an event.
				continue
			}
			skipSnapshotsAfterCompact = false
		}

		// Group consecutive supersede edits into one event before updating uncompPrefix.
		if e.Kind == agentrun.KindEdit && e.Form == formSupersede {
			j := i + 1
			for j < len(es) && es[j].Kind == agentrun.KindEdit && es[j].Form == formSupersede && es[j].Turn == e.Turn {
				j++
			}
			before := anchoredSize(es[:i])
			after := anchoredSize(es[:j])
			uncompDiverged = true
			ev := contextEvent{
				kind:    ctxEventSupersede,
				turn:    turnOf(e.Turn),
				ordinal: e.Ordinal,
				at:      e.At,
				before:  before,
				after:   after,
				count:   j - i,
			}
			m.events = append(m.events, ev)
			pendingEvents = append(pendingEvents, len(m.events)-1)
			m.supersedes++
			i = j - 1
			continue
		}

		if e.Kind == agentrun.KindCompact {
			before := anchoredSize(es[:i])
			// Include immediately following re-told snapshot notes and tool sync
			// in the post-compaction size so after matches what setProjected computed.
			afterIdx := i + 1
			for afterIdx < len(es) {
				next := es[afterIdx]
				if (next.Kind == agentrun.KindNote && next.Form == agentrun.FormSnapshot) || next.Kind == agentrun.KindTools {
					afterIdx++
					continue
				}
				break
			}
			after := anchoredSize(es[:afterIdx])
			uncompDiverged = true
			skipSnapshotsAfterCompact = true

			ev := contextEvent{
				turn:    turnOf(e.Turn),
				ordinal: e.Ordinal,
				at:      e.At,
				before:  before,
				after:   after,
				cut:     e.Target,
				from:    e.From,
			}
			if e.Form == projection.FormSummary {
				ev.kind = ctxEventSummary
				ev.summaryIn, ev.summaryOut, ev.count = summariserCosts(i, e.Target, e.Turn)
				m.summaries++
			} else if target, ok := byOrdinal[e.Target]; ok && target.Kind == agentrun.KindReply {
				ev.kind = ctxEventElideRound
				m.elides++
				m.elideRounds++
			} else {
				ev.kind = ctxEventElideTurn
				m.elides++
			}
			m.events = append(m.events, ev)
			pendingEvents = append(pendingEvents, len(m.events)-1)
			continue
		}

		// Record the entry in the uncompacted stream before processing.
		uncompPrefix = append(uncompPrefix, e)

		switch e.Kind {
		case agentrun.KindUser:
			turnOf(e.Turn)

		case agentrun.KindIgnorable:
			switch {
			case e.Name == compactNoteName && e.Form == compactNoteRefused:
				sz := anchoredSize(es[:i])
				m.events = append(m.events, contextEvent{
					kind:    ctxEventRefused,
					turn:    turnOf(e.Turn),
					ordinal: e.Ordinal,
					at:      e.At,
					before:  sz,
					after:   sz,
					note:    e.Body,
				})
				pendingEvents = append(pendingEvents, len(m.events)-1)
				m.refused++
			case e.Name == compactNoteName && e.Form == compactNoteFailed:
				sz := anchoredSize(es[:i])
				m.events = append(m.events, contextEvent{
					kind:    ctxEventFailed,
					turn:    turnOf(e.Turn),
					ordinal: e.Ordinal,
					at:      e.At,
					before:  sz,
					after:   sz,
					note:    e.Body,
				})
				pendingEvents = append(pendingEvents, len(m.events)-1)
				m.failed++
			case e.Name == migrationEntryName:
				if mig, stayed, ok := migrationOf(e); ok && !stayed {
					sz := anchoredSize(es[:i])
					m.events = append(m.events, contextEvent{
						kind:    ctxEventMigration,
						turn:    turnOf(e.Turn),
						ordinal: e.Ordinal,
						at:      e.At,
						before:  sz,
						after:   sz,
						note:    mig.From + " → " + mig.To,
					})
					pendingEvents = append(pendingEvents, len(m.events)-1)
					m.migrations++
				}
			}

		case agentrun.KindIntent:
			if e.Name == "recall" && len(m.calls) > 0 {
				last := &m.calls[len(m.calls)-1]
				ord := parseRecallOrdinal(e.Arguments)
				y := last.promptTokens
				if y <= 0 {
					y = last.estimated
				}
				note := "recalled elided tool result"
				if ord > 0 {
					note = "recalled ordinal " + strconv.FormatUint(uint64(ord), 10)
				}
				m.events = append(m.events, contextEvent{
					kind:       ctxEventRecall,
					callX:      float64(last.index),
					beforeCall: last.index,
					turn:       turnOf(e.Turn),
					ordinal:    e.Ordinal,
					at:         e.At,
					before:     y,
					after:      y,
					cut:        ord,
					note:       note,
				})
				m.recalls++
			}

		case agentrun.KindRequest:
			if e.Request == nil || sideCalls[e.Key] != "" {
				continue
			}
			callIdx := len(m.calls) + 1
			assignPending(callIdx)

			est := anchoredSize(es[:i])
			fixed := anchoredFixed(es[:i])
			uncomp := uncompactedSize(est)

			var promptTok, outTok int64
			var callId string
			open := true
			if rep := replies[e.Key]; rep != nil {
				open = false
				if rep.Reply != nil {
					promptTok = int64(rep.Reply.InputTokens)
					outTok = int64(rep.Reply.OutputTokens)
					callId = rep.Reply.CallId
				}
			}
			// A request without a reply that is followed by later entries in the
			// journal was retried or aborted, not still open.
			if open && i < len(es)-1 {
				open = false
			}

			lane := e.Request.Route
			limit := spec.limitFor(lane)
			var trigger, target int64
			if limit > 0 {
				trigger = triggerTokens(spec.profile, int32(limit), fixed)
				target = limit * int64(spec.profile.CompactTargetPercent) / 100
			}

			c := contextCall{
				index:        callIdx,
				turn:         turnOf(e.Turn),
				round:        int(e.Request.Round),
				turnId:       e.Turn,
				callId:       callId,
				ordinal:      e.Ordinal,
				at:           e.At,
				lane:         lane,
				promptTokens: promptTok,
				outputTokens: outTok,
				estimated:    est,
				fixed:        fixed,
				uncompacted:  uncomp,
				limit:        limit,
				trigger:      trigger,
				target:       target,
				messages:     e.Request.Messages,
				tools:        e.Request.Tools,
				open:         open,
			}
			m.calls = append(m.calls, c)
			if promptTok > 0 {
				m.reportedN++
				if promptTok > m.peakPrompt {
					m.peakPrompt = promptTok
				}
			}
			if est > m.peakEst {
				m.peakEst = est
			}
			if uncomp > m.peakUncomp {
				m.peakUncomp = uncomp
			}
			if fixed > 0 {
				m.hasFixed = true
				m.lastFixed = fixed
			}
			if limit > 0 {
				m.hasLimit = true
				m.lastLimit, m.lastTrigger, m.lastTarget = limit, trigger, target
			}

		case agentrun.KindReply:
			if e.Reply != nil && e.Reply.InputTokens > 0 {
				repTokens = int64(e.Reply.InputTokens)
				baseTokens = projection.Tokens(projection.Fold(es[:i], order))
			} else {
				repTokens, baseTokens = 0, 0
			}
		}
	}

	// Any compaction/refusal that happened after the last recorded request
	// (e.g. while a new request is being prepared or after a failed migration).
	if len(pendingEvents) > 0 {
		tailX := float64(len(m.calls)) + 0.35
		for _, idx := range pendingEvents {
			m.events[idx].beforeCall = len(m.calls) + 1
			m.events[idx].callX = tailX
			tailX += 0.12
		}
	}

	// Track pre-compaction peaks in peakEst so the headline reflects peaks that
	// were cut back before the provider saw them.
	for i := range m.events {
		if m.events[i].before > m.peakEst {
			m.peakEst = m.events[i].before
		}
	}

	m.buildPlotSeries()
	return
}

// parseRecallOrdinal extracts the ordinal argument of a recall tool call.
func parseRecallOrdinal(arguments string) uint32 {
	if arguments == "" {
		return 0
	}
	var a struct {
		Ordinal float64 `json:"ordinal"`
	}
	if json.Unmarshal([]byte(arguments), &a) != nil || math.IsNaN(a.Ordinal) || math.IsInf(a.Ordinal, 0) || a.Ordinal < 1 || a.Ordinal > math.MaxUint32 {
		return 0
	}
	return uint32(a.Ordinal)
}

// buildPlotSeries populates byCall and byTime slices once per model build so
// rendering allocates nothing per frame.
func (inst *contextModel) buildPlotSeries() {
	if len(inst.calls) == 0 && len(inst.events) == 0 {
		return
	}

	// Check whether thresholds stay constant across calls with a known limit.
	inst.limitConstant, inst.triggerConstant, inst.targetConstant = true, true, true
	var firstLimit, firstTrigger, firstTarget int64
	for i := range inst.calls {
		c := &inst.calls[i]
		if !c.at.IsZero() {
			if inst.from.IsZero() || c.at.Before(inst.from) {
				inst.from = c.at
			}
			if c.at.After(inst.to) {
				inst.to = c.at
			}
		}
		if c.limit <= 0 {
			continue
		}
		if firstLimit == 0 {
			firstLimit, firstTrigger, firstTarget = c.limit, c.trigger, c.target
			continue
		}
		if c.limit != firstLimit {
			inst.limitConstant = false
		}
		if c.trigger != firstTrigger {
			inst.triggerConstant = false
		}
		if c.target != firstTarget {
			inst.targetConstant = false
		}
	}
	for i := range inst.events {
		at := inst.events[i].at
		if !at.IsZero() {
			if inst.from.IsZero() || at.Before(inst.from) {
				inst.from = at
			}
			if at.After(inst.to) {
				inst.to = at
			}
		}
	}

	inst.byCall = inst.makeSeries(false)
	inst.byTime = inst.makeSeries(true)
}

func timeSec(t time.Time) float64 {
	return float64(t.UnixMicro()) / 1e6
}

func (inst *contextModel) makeSeries(byTime bool) (s contextPlotSeries) {
	nCalls := len(inst.calls)
	s.callXs = make([]float64, nCalls)
	s.callYs = make([]float64, nCalls)
	s.eventXs = make([]float64, len(inst.events))
	s.eventYs = make([]float64, len(inst.events))

	// Group pre-call events by the call index they precede so estXs/estYs
	// interleaves every pre-compaction peak and post-compaction drop in exact
	// chronological order.
	eventsBefore := make(map[int][]int, len(inst.events))
	for i := range inst.events {
		ev := &inst.events[i]
		if ev.kind == ctxEventRecall {
			continue
		}
		eventsBefore[ev.beforeCall] = append(eventsBefore[ev.beforeCall], i)
	}

	evX := func(ev *contextEvent) float64 {
		if byTime {
			return timeSec(ev.at)
		}
		return ev.callX
	}

	emitPreEvents := func(callIdx int) {
		for _, idx := range eventsBefore[callIdx] {
			ev := &inst.events[idx]
			x := evX(ev)
			if ev.kind.isReduction() {
				// Sawtooth vertex: peak before the cut, then vertical cliff to after.
				s.estXs = append(s.estXs, x, x)
				s.estYs = append(s.estYs, float64(ev.before), float64(ev.after))
			} else if ev.kind == ctxEventRefused || ev.kind == ctxEventFailed {
				s.estXs = append(s.estXs, x)
				s.estYs = append(s.estYs, float64(ev.before))
			}
		}
	}

	for i := range inst.calls {
		c := &inst.calls[i]
		emitPreEvents(c.index)
		x := float64(c.index)
		if byTime {
			x = timeSec(c.at)
		}
		s.callXs[i] = x
		if c.promptTokens > 0 {
			s.callYs[i] = float64(c.promptTokens)
			s.repXs = append(s.repXs, x)
			s.repYs = append(s.repYs, float64(c.promptTokens))
		} else {
			s.callYs[i] = float64(c.estimated)
		}
		s.estXs = append(s.estXs, x)
		s.estYs = append(s.estYs, float64(c.estimated))
		if c.fixed > 0 {
			s.fixedXs = append(s.fixedXs, x)
			s.fixedYs = append(s.fixedYs, float64(c.fixed))
		}
		s.uncompXs = append(s.uncompXs, x)
		s.uncompYs = append(s.uncompYs, float64(c.uncompacted))
		if c.limit > 0 {
			s.stepXs = append(s.stepXs, x)
			s.limitYs = append(s.limitYs, float64(c.limit))
			s.triggerYs = append(s.triggerYs, float64(c.trigger))
			s.targetYs = append(s.targetYs, float64(c.target))
		}
	}
	// Trailing events after the last call (if any).
	emitPreEvents(nCalls + 1)

	// Extend step curves slightly past the last point so Stairs draws a flat
	// tread for the final call too.
	if len(s.stepXs) > 0 {
		lastX := s.stepXs[len(s.stepXs)-1]
		pad := 0.4
		if byTime {
			pad = 1.0
			if len(s.stepXs) > 1 {
				if span := lastX - s.stepXs[0]; span > 0 {
					pad = max(span*0.02, 0.5)
				}
			}
		}
		s.stepXs = append(s.stepXs, lastX+pad)
		s.limitYs = append(s.limitYs, s.limitYs[len(s.limitYs)-1])
		s.triggerYs = append(s.triggerYs, s.triggerYs[len(s.triggerYs)-1])
		s.targetYs = append(s.targetYs, s.targetYs[len(s.targetYs)-1])
	}
	if len(s.fixedXs) > 0 {
		lastX := s.fixedXs[len(s.fixedXs)-1]
		pad := 0.4
		if byTime {
			pad = 1.0
			if len(s.fixedXs) > 1 {
				if span := lastX - s.fixedXs[0]; span > 0 {
					pad = max(span*0.02, 0.5)
				}
			}
		}
		s.fixedXs = append(s.fixedXs, lastX+pad)
		s.fixedYs = append(s.fixedYs, s.fixedYs[len(s.fixedYs)-1])
	}

	// Event marker series.
	for i := range inst.events {
		ev := &inst.events[i]
		x := evX(ev)
		y := float64(ev.after)
		if ev.kind == ctxEventRefused || ev.kind == ctxEventFailed || ev.kind == ctxEventRecall {
			y = float64(ev.before)
		}
		s.eventXs[i] = x
		s.eventYs[i] = y
		switch ev.kind {
		case ctxEventElideTurn, ctxEventElideRound:
			s.elideXs = append(s.elideXs, x)
			s.elideYs = append(s.elideYs, y)
		case ctxEventSummary:
			s.summaryXs = append(s.summaryXs, x)
			s.summaryYs = append(s.summaryYs, y)
		case ctxEventSupersede:
			s.supersedeXs = append(s.supersedeXs, x)
			s.supersedeYs = append(s.supersedeYs, y)
		case ctxEventRecall:
			s.recallXs = append(s.recallXs, x)
			s.recallYs = append(s.recallYs, y)
		case ctxEventRefused, ctxEventFailed:
			s.alertXs = append(s.alertXs, x)
			s.alertYs = append(s.alertYs, y)
		}
	}
	return
}

// summary is the headline count line above the context plot.
func (inst *contextModel) summary() string {
	parts := []string{plural(len(inst.calls), "model call")}
	peak := max(inst.peakPrompt, inst.peakEst)
	switch {
	case inst.lastLimit > 0 && peak > 0:
		pct := (peak*100 + inst.lastLimit/2) / inst.lastLimit
		parts = append(parts, "peak "+tokens(peak)+" of "+tokens(inst.lastLimit)+" ("+strconv.FormatInt(pct, 10)+"%)")
	case peak > 0:
		label := "peak " + tokens(peak) + " tokens"
		if inst.reportedN == 0 {
			label += " (estimated)"
		}
		parts = append(parts, label)
	}
	if inst.lastFixed > 0 {
		parts = append(parts, "fixed ~"+tokens(inst.lastFixed))
	}
	compactions := inst.elides + inst.summaries
	if compactions > 0 {
		var kinds []string
		if inst.elides > 0 {
			kinds = append(kinds, strconv.Itoa(inst.elides)+" elide")
		}
		if inst.summaries > 0 {
			kinds = append(kinds, strconv.Itoa(inst.summaries)+" summary")
		}
		parts = append(parts, plural(compactions, "compaction")+" ("+strings.Join(kinds, ", ")+")")
	} else {
		parts = append(parts, "no compaction")
	}
	if inst.supersedes > 0 {
		parts = append(parts, plural(inst.supersedes, "superseded batch"))
	}
	if inst.refused > 0 {
		parts = append(parts, strconv.Itoa(inst.refused)+" refused")
	}
	if inst.failed > 0 {
		parts = append(parts, strconv.Itoa(inst.failed)+" failed")
	}
	if inst.recalls > 0 {
		parts = append(parts, plural(inst.recalls, "recall"))
	}
	if inst.hasCompactions() && len(inst.calls) > 0 {
		last := inst.calls[len(inst.calls)-1]
		cur := last.promptTokens
		if cur <= 0 {
			cur = last.estimated
		}
		if saved := last.uncompacted - cur; saved > 0 {
			parts = append(parts, "saved ~"+tokens(saved))
		}
	}
	if !inst.hasLimit {
		parts = append(parts, "context size unknown")
	}
	return strings.Join(parts, " · ")
}

// line is one event's concise summary line under the plot.
func (inst contextEvent) line(num int) string {
	parts := []string{"#" + strconv.Itoa(num)}
	if inst.beforeCall > 0 {
		if inst.kind == ctxEventRecall {
			parts = append(parts, "call "+strconv.Itoa(inst.beforeCall))
		} else {
			parts = append(parts, "before call "+strconv.Itoa(inst.beforeCall))
		}
	}
	parts = append(parts, inst.kind.displayName())
	switch {
	case inst.kind.isReduction():
		drop := tokens(inst.before) + " → " + tokens(inst.after)
		if inst.before > 0 && inst.after < inst.before {
			pct := ((inst.before-inst.after)*100 + inst.before/2) / inst.before
			drop += " (-" + strconv.FormatInt(pct, 10) + "%)"
		}
		parts = append(parts, drop)
		if inst.kind == ctxEventSupersede && inst.count > 0 {
			parts = append(parts, plural(inst.count, "result"))
		}
		if inst.kind == ctxEventSummary && (inst.summaryIn > 0 || inst.summaryOut > 0) {
			sum := "summariser " + tokens(inst.summaryIn) + " in, " + tokens(inst.summaryOut) + " out"
			if inst.count > 1 {
				sum = strconv.Itoa(inst.count) + " parts · " + sum
			}
			parts = append(parts, sum)
		}
	case inst.kind == ctxEventRecall || inst.kind == ctxEventMigration:
		if inst.note != "" {
			parts = append(parts, inst.note)
		}
	case inst.kind == ctxEventRefused || inst.kind == ctxEventFailed:
		if inst.before > 0 {
			parts = append(parts, "at ~"+tokens(inst.before)+" tokens")
		}
		if inst.note != "" {
			parts = append(parts, clip(inst.note, 80))
		}
	}
	return strings.Join(parts, " · ")
}

// label is the short accessible name of an event marker.
func (inst contextEvent) label(num int) string {
	return "#" + strconv.Itoa(num) + " " + inst.kind.displayName()
}

// tooltip is the multi-line hover detail of an event marker.
func (inst contextEvent) tooltip(num int) string {
	var lines []string
	head := "#" + strconv.Itoa(num) + " " + inst.kind.displayName()
	if inst.turn > 0 {
		head += " · turn " + strconv.Itoa(inst.turn)
	}
	if !inst.at.IsZero() {
		head += " · " + inst.at.Local().Format("15:04:05")
	}
	lines = append(lines, head)
	if inst.kind.isReduction() {
		saved := inst.before - inst.after
		line := tokens(inst.before) + " → " + tokens(inst.after) + " tokens"
		if saved > 0 && inst.before > 0 {
			pct := (saved*100 + inst.before/2) / inst.before
			line += " (-" + tokens(saved) + ", -" + strconv.FormatInt(pct, 10) + "%)"
		}
		lines = append(lines, line)
		if inst.kind == ctxEventSupersede && inst.count > 0 {
			lines = append(lines, plural(inst.count, "superseded result")+" replaced with stubs")
		}
		if inst.cut > 0 {
			lines = append(lines, "cut at ordinal "+strconv.FormatUint(uint64(inst.cut), 10)+" (from "+strconv.FormatUint(uint64(inst.from), 10)+")")
		}
		if inst.kind == ctxEventSummary && (inst.summaryIn > 0 || inst.summaryOut > 0) {
			sum := "summariser: " + tokens(inst.summaryIn) + " in, " + tokens(inst.summaryOut) + " out"
			if inst.count > 1 {
				sum += " (" + strconv.Itoa(inst.count) + " parts)"
			}
			lines = append(lines, sum)
		}
	} else {
		if inst.before > 0 {
			lines = append(lines, "context: ~"+tokens(inst.before)+" tokens")
		}
		if inst.note != "" {
			lines = append(lines, inst.note)
		}
	}
	return strings.Join(lines, "\n")
}

// label is the short accessible name of a model call point.
func (inst contextCall) label() string {
	return "Call " + strconv.Itoa(inst.index)
}

// tooltip is the multi-line hover detail of a model call point.
func (inst contextCall) tooltip() string {
	head := "Call " + strconv.Itoa(inst.index) + " (turn " + strconv.Itoa(inst.turn) + ", round " + strconv.Itoa(inst.round+1) + ")"
	if !inst.at.IsZero() {
		head += " · " + inst.at.Local().Format("15:04:05")
	}
	lines := []string{head}
	switch {
	case inst.promptTokens > 0:
		line := "Prompt: " + tokens(inst.promptTokens) + " in"
		if inst.outputTokens > 0 {
			line += " · " + tokens(inst.outputTokens) + " out"
		}
		if inst.estimated > 0 {
			diff := inst.promptTokens - inst.estimated
			sign := "+"
			if diff < 0 {
				sign = "-"
				diff = -diff
			}
			line += " (est. " + tokens(inst.estimated) + ", " + sign + tokens(diff) + ")"
		}
		lines = append(lines, line)
	case inst.open:
		lines = append(lines, "In flight · estimated "+tokens(inst.estimated)+" tokens")
	default:
		lines = append(lines, "Estimated: "+tokens(inst.estimated)+" tokens (no provider usage)")
	}
	var refs []string
	if inst.fixed > 0 {
		refs = append(refs, "fixed ~"+tokens(inst.fixed))
	}
	if inst.limit > 0 {
		cur := inst.promptTokens
		if cur <= 0 {
			cur = inst.estimated
		}
		pct := (cur*100 + inst.limit/2) / inst.limit
		refs = append(refs, "limit "+tokens(inst.limit)+" ("+strconv.FormatInt(pct, 10)+"%)")
		if inst.trigger > 0 {
			refs = append(refs, "trigger "+tokens(inst.trigger))
		}
		if inst.target > 0 {
			refs = append(refs, "target "+tokens(inst.target))
		}
	}
	if len(refs) > 0 {
		lines = append(lines, strings.Join(refs, " · "))
	}
	if inst.uncompacted > max(inst.promptTokens, inst.estimated) {
		lines = append(lines, "Without compaction: ~"+tokens(inst.uncompacted)+" tokens")
	}
	var meta []string
	if inst.lane != "" {
		meta = append(meta, "lane "+inst.lane)
	}
	if inst.messages > 0 {
		meta = append(meta, plural(int(inst.messages), "message"))
	}
	if inst.tools > 0 {
		meta = append(meta, plural(int(inst.tools), "tool"))
	}
	if len(meta) > 0 {
		lines = append(lines, strings.Join(meta, " · "))
	}
	return strings.Join(lines, "\n")
}

var contextSchema = arrow.NewSchema([]arrow.Field{
	{Name: "seq", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "kind", Type: arrow.BinaryTypes.String},
	{Name: "call", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "turn", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "round", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "ordinal", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "at", Type: tsType},
	{Name: "lane", Type: arrow.BinaryTypes.String},
	{Name: "prompt_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "output_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "estimated_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "after_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "fixed_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "uncompacted_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "limit_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "trigger_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "target_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "summary_in_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "summary_out_tokens", Type: arrow.PrimitiveTypes.Int64},
	{Name: "note", Type: arrow.BinaryTypes.String},
}, nil)

// contextArrow encodes the context length trajectory and compaction events as
// an Arrow IPC stream for Open in play, ordered by journal ordinal.
func contextArrow(m *contextModel) (stream []byte, err error) {
	type row struct {
		ordinal uint32
		kind    string
		call    uint32
		turn    uint32
		round   uint32
		at      time.Time
		lane    string
		prompt  int64
		out     int64
		est     int64
		after   int64
		fixed   int64
		uncomp  int64
		limit   int64
		trigger int64
		target  int64
		sumIn   int64
		sumOut  int64
		note    string
	}
	rows := make([]row, 0, len(m.calls)+len(m.events))
	for i := range m.calls {
		c := &m.calls[i]
		rows = append(rows, row{
			ordinal: c.ordinal,
			kind:    "call",
			call:    uint32(c.index),
			turn:    uint32(c.turn),
			round:   uint32(c.round),
			at:      c.at,
			lane:    c.lane,
			prompt:  c.promptTokens,
			out:     c.outputTokens,
			est:     c.estimated,
			after:   c.estimated,
			fixed:   c.fixed,
			uncomp:  c.uncompacted,
			limit:   c.limit,
			trigger: c.trigger,
			target:  c.target,
			note:    c.callId,
		})
	}
	for i := range m.events {
		ev := &m.events[i]
		rows = append(rows, row{
			ordinal: ev.ordinal,
			kind:    ev.kind.String(),
			call:    uint32(ev.beforeCall),
			turn:    uint32(ev.turn),
			at:      ev.at,
			est:     ev.before,
			after:   ev.after,
			sumIn:   ev.summaryIn,
			sumOut:  ev.summaryOut,
			note:    ev.note,
		})
	}
	slices.SortStableFunc(rows, func(a, b row) int { return int(a.ordinal) - int(b.ordinal) })

	rb := array.NewRecordBuilder(memory.DefaultAllocator, contextSchema)
	defer rb.Release()
	for seq, r := range rows {
		rb.Field(0).(*array.Uint32Builder).Append(uint32(seq + 1))
		rb.Field(1).(*array.StringBuilder).Append(r.kind)
		rb.Field(2).(*array.Uint32Builder).Append(r.call)
		rb.Field(3).(*array.Uint32Builder).Append(r.turn)
		rb.Field(4).(*array.Uint32Builder).Append(r.round)
		rb.Field(5).(*array.Uint32Builder).Append(r.ordinal)
		rb.Field(6).(*array.TimestampBuilder).Append(arrow.Timestamp(r.at.UnixMicro()))
		rb.Field(7).(*array.StringBuilder).Append(r.lane)
		rb.Field(8).(*array.Int64Builder).Append(r.prompt)
		rb.Field(9).(*array.Int64Builder).Append(r.out)
		rb.Field(10).(*array.Int64Builder).Append(r.est)
		rb.Field(11).(*array.Int64Builder).Append(r.after)
		rb.Field(12).(*array.Int64Builder).Append(r.fixed)
		rb.Field(13).(*array.Int64Builder).Append(r.uncomp)
		rb.Field(14).(*array.Int64Builder).Append(r.limit)
		rb.Field(15).(*array.Int64Builder).Append(r.trigger)
		rb.Field(16).(*array.Int64Builder).Append(r.target)
		rb.Field(17).(*array.Int64Builder).Append(r.sumIn)
		rb.Field(18).(*array.Int64Builder).Append(r.sumOut)
		rb.Field(19).(*array.StringBuilder).Append(r.note)
	}
	rec := rb.NewRecordBatch()
	defer rec.Release()
	return adhocdata.EncodeRecord(rec)
}
