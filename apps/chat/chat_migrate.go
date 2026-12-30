package chat

import (
	"context"
	"encoding/json/v2"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// Migrating a conversation to the other lane (ADR-0428 §SD4,
// §SD7). The person's act sets their pin, as the Settings control does, and
// the next turn chooses the lane under it. That turn prepares the history
// for the new lane: the compaction it would run anyway, under the new
// lane's context. The migration stands once the request fits; if it does
// not, the turn ends before its model call, and the lane and the pin go
// back to what they were. Either way one entry outside the projection says
// so: the model is not told.
//
// The preparation sits beside the turn's seams and not in them, since a new
// element would change every run's fingerprint.

const (
	// migrationEntryName names the journal's record of a migration, an
	// ignorable entry: migrated, or stayed when the preparation failed.
	migrationEntryName = "migration"
	migrationFormDone  = "migrated"
	migrationFormStays = "stayed"
)

// migration is one migration as its entry's body records it.
type migration struct {
	From      string `json:"from"`
	To        string `json:"to"`
	FromModel string `json:"from_model,omitempty"`
	ToModel   string `json:"to_model,omitempty"`
	// By is what chose the lane, as a request entry spells it, and Why the
	// reason in words.
	By  string `json:"by"`
	Why string `json:"why"`
	// Tier is the content's, Health and HealthReason the left lane's, when
	// it was chosen.
	Tier         string `json:"tier"`
	Health       string `json:"health,omitempty"`
	HealthReason string `json:"health_reason,omitempty"`
	// Prepared is what was done to the history first, empty for nothing,
	// and Failed why the conversation stayed.
	Prepared string `json:"prepared,omitempty"`
	Failed   string `json:"failed,omitempty"`
	// Pin is the person's pin the conversation goes on under.
	Pin string `json:"pin,omitempty"`
}

// line is the migration as the transcript's host line.
func (inst migration) line() string {
	s := "Migrated to " + inst.To
	if inst.ToModel != "" {
		s += " (" + inst.ToModel + ")"
	}
	s += " — " + inst.Why
	if inst.Prepared != "" {
		s += "; " + inst.Prepared
	}
	return s
}

// notMigratedError is a turn that ended because its history could not be
// made to fit the lane it was migrating to. Pin is the person's pin the
// conversation goes back to.
type notMigratedError struct {
	m   migration
	Pin string
}

func (inst *notMigratedError) Error() string {
	return "the conversation was not migrated to " + inst.m.To + " and stays on " + inst.m.From + ": " + inst.m.Failed
}

// laneStand is the lane a conversation is on: what a failed migration goes
// back to.
type laneStand struct {
	lane   string
	route  journalRoute
	choice laneChoice
	chosen bool
}

// laneStandNow is the lane the last turn ran on.
func (inst *coordinator) laneStandNow() (s laneStand) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	s.lane, s.route = inst.lane, inst.route
	s.choice, s.chosen = inst.choices[lanePurposeTurn]
	return
}

// stoodPinNow is the pin the conversation's lane was chosen under.
func (inst *coordinator) stoodPinNow() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.stoodPin
}

// resumeLane puts a resumed conversation on the lane its last turn ran on,
// under the person's pin: without it the first turn after a resume would
// not know that it migrates.
func (inst *coordinator) resumeLane(lane string, pin string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.lane, inst.lanePin, inst.stoodPin = lane, pin, pin
	if info, ok := inst.lanes[lane]; ok {
		inst.route = journalRoute{host: info.host, local: info.local, context: info.context}
	}
}

// lastLaneOf is the lane a run's latest turn ran on, empty when no entry
// says: a migration that failed leaves the lane it was leaving.
func lastLaneOf(entries []agentrun.Entry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if m, stayed, ok := migrationOf(e); ok {
			if stayed {
				return m.From
			}
			return m.To
		}
		// A title's request belongs to no turn and chooses for itself.
		if e.Kind == agentrun.KindRequest && e.Turn != "" && e.Request != nil && e.Request.Route != "" {
			return e.Request.Route
		}
	}
	return ""
}

// migrationOf reads a migration's entry.
func migrationOf(e agentrun.Entry) (m migration, stayed bool, ok bool) {
	if e.Kind != agentrun.KindIgnorable || e.Name != migrationEntryName || json.Unmarshal([]byte(e.Body), &m) != nil {
		return
	}
	return m, e.Form == migrationFormStays, true
}

// settleMigration runs after a turn's first request is composed and before
// it is sent: when the turn's lane is not the one the conversation was on,
// it records the migration, or puts the lane back and fails the turn when
// the request does not fit the new lane. Only a request that surely does
// not fit ends the turn; one that is over the compaction's trigger, or goes
// to a lane whose context is unknown, is the provider's to judge.
func (inst *coordinator) settleMigration(jctx context.Context, w *agentrun.Writer, turn string, was laneStand) (err error) {
	now := inst.laneStandNow()
	inst.mu.Lock()
	if was.lane == "" || was.lane == now.lane {
		inst.stoodPin = inst.lanePin
		inst.mu.Unlock()
		return
	}
	from, to, stood := inst.lanes[was.lane], inst.lanes[now.lane], inst.stoodPin
	tier := inst.curTier
	inst.mu.Unlock()
	m := migration{From: was.lane, To: now.lane, FromModel: from.model, ToModel: to.model, By: now.choice.by, Tier: tier.String(),
		Health: from.health.State.String(), HealthReason: from.health.Reason}
	switch {
	case m.By == laneBySetting:
		m.Why = "by your setting, since " + was.lane + " was not answering"
	case m.By == laneByPerson && from.health.State == llm.HealthDown:
		m.Why = "you chose it while " + was.lane + " was not answering"
	case m.By == laneByPerson:
		m.Why = "you chose it"
	default:
		m.Why = "chosen by " + m.By
	}
	entries := w.Entries()
	var failed string
	m.Prepared, failed = preparationOf(entries, turn)
	form := migrationFormDone
	reported, at := lastReported(entries)
	if size := projection.Size(entries, sectionOrder(), reported, at); to.context > 0 && size > int64(to.context) {
		form = migrationFormStays
		m.Failed = "its history, about " + tokens(size) + " tokens, does not fit the " + tokens(int64(to.context)) + " " + now.lane + " holds"
		if failed != "" {
			m.Failed += ", and " + failed
		}
		m.Pin = stood
	} else {
		if failed != "" {
			m.Prepared = "the history was not shortened, since " + failed
		}
		m.Pin = inst.lanePinNow()
	}
	body, err := json.Marshal(m)
	if err != nil {
		return
	}
	if _, err = inst.append(jctx, w, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: migrationEntryName, Form: form, Body: string(body), Turn: turn, Label: harnessLabel()}); err != nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if form == migrationFormDone {
		inst.stoodPin, inst.migrated = m.Pin, &m
		return
	}
	inst.lane, inst.route, inst.lanePin = was.lane, was.route, stood
	if was.chosen {
		inst.choices[lanePurposeTurn] = was.choice
	} else {
		delete(inst.choices, lanePurposeTurn)
	}
	return &notMigratedError{m: m, Pin: stood}
}

// takeMigrated hands over the migration the running turn made, once.
func (inst *coordinator) takeMigrated() (m *migration) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	m, inst.migrated = inst.migrated, nil
	return
}

// preparationOf says what the turn did to the history before its first
// request, and why a summary it asked for failed.
func preparationOf(entries []agentrun.Entry, turn string) (prepared string, failed string) {
	parts := 0
	for _, e := range entries {
		if e.Turn != turn {
			continue
		}
		switch {
		case e.Kind == agentrun.KindOutcome && e.Reply != nil && strings.HasPrefix(e.Key, "compact#") && strings.Contains(e.Key, "/"):
			parts++
		case e.Kind == agentrun.KindCompact && e.Form == projection.FormElide:
			prepared = "long results in the history were shortened first"
		case e.Kind == agentrun.KindCompact:
			prepared = "the history was summarised first"
			if parts > 1 {
				prepared = "the history was summarised in " + strconv.Itoa(parts) + " parts first"
			}
		case e.Kind == agentrun.KindIgnorable && e.Name == compactNoteName && e.Form == compactNoteFailed:
			failed, _, _ = strings.Cut(e.Body, "; the request stays over the trigger")
		}
	}
	return
}

// prepE is what migrating would do to the history first.
type prepE uint8

const (
	prepFits prepE = iota
	prepShorten
	prepSummarise
	prepImpossible
)

// historyForecast is a history against a lane's context.
type historyForecast struct {
	size    int64
	context int64
	prep    prepE
	// parts is how many parts a summary is read in, 1 for a whole one.
	parts int
}

// words is the forecast as a sentence about lane.
func (inst historyForecast) words(lane string) string {
	s := "The history is about " + tokens(inst.size) + " tokens"
	if inst.context <= 0 {
		return s + "; how much " + lane + " holds is not known."
	}
	s += " and " + lane + " holds " + tokens(inst.context) + ": "
	switch inst.prep {
	case prepFits:
		return s + "it fits."
	case prepShorten:
		return s + "long results in it are shortened first."
	case prepImpossible:
		return s + "it does not fit, not even summarised."
	}
	if inst.parts > 1 {
		return s + lane + " summarises it first, in about " + strconv.Itoa(inst.parts) + " parts. Your messages are kept as you wrote them, up to a limit."
	}
	return s + lane + " summarises it first. Your messages are kept as you wrote them, up to a limit."
}

// forecastHistory says what migrating to lane would do to the history: the
// plan the next turn would make, under that lane's context and without the
// message still to be written.
func (inst *coordinator) forecastHistory(lane string) (f historyForecast) {
	inst.mu.Lock()
	p, w, size := inst.profile, inst.journal, inst.lanes[lane].context
	inst.mu.Unlock()
	f.context = int64(size)
	if w == nil {
		return
	}
	entries := w.Entries()
	reported, at := lastReported(entries)
	f.size = projection.Size(entries, sectionOrder(), reported, at)
	if size <= 0 || p.Id == "" {
		return
	}
	whole := prepFits
	if f.size > f.context {
		whole = prepImpossible
	}
	c, cerr := constantsUnder(p, size, projection.Fixed(entries, sectionOrder(), reported, at), headTokens(projection.Fold(entries, sectionOrder())))
	if cerr != nil {
		f.prep = whole
		return
	}
	plan := projection.PlanCompaction(entries, sectionOrder(), c, reported, at)
	switch plan.Verdict {
	case projection.VerdictElide:
		f.prep = prepShorten
	case projection.VerdictSummarise:
		f.prep, f.parts = prepSummarise, 1
		budget := summaryBudgetOf(c, inst.summaryReasoning(lane), size)
		if _, fits := wholeBudget(plan, summariserInstruction(plan.CutText, true, budget), budget, size); !fits {
			pieces, bytes, ok := partsOf(plan, c, budget, size)
			if !ok {
				f.prep = whole
				return
			}
			f.parts = projection.CountParts(pieces, bytes)
		}
	default:
		f.prep = whole
	}
	return
}

// laneAdmission is what lane's walls do with content of tier. A service
// that does not say leaves the one wall the chat knows by itself: confined
// content goes to a local lane alone.
func (inst laneInfo) admission(tier agentrun.TierE, confined bool) llm.AdmissionE {
	if a := inst.admits.Of(uint8(tier), confined); a != llm.AdmissionUnknown {
		return a
	}
	if confined && !inst.local {
		return llm.AdmissionRefused
	}
	return llm.AdmissionUnknown
}

// admissionLine is the forecast for lane as a line, for the badge's hover,
// the inspector and the panel.
func admissionLine(lane string, info laneInfo, tier agentrun.TierE, confined bool) string {
	switch info.admission(tier, confined) {
	case llm.AdmissionFree:
		return lane + " — may receive this conversation (" + modelWhere(info.local, info.trusted) + ")"
	case llm.AdmissionAsks:
		return lane + " — asks you first: the content is TLP:" + tier.String()
	case llm.AdmissionRefused:
		if confined {
			return lane + " — may not receive this conversation: it is confined"
		}
		return lane + " — may not receive this conversation: the content is TLP:" + tier.String()
	}
	return lane + " — the host does not say whether it may receive this conversation"
}
