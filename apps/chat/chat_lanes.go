package chat

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Lanes (ADR-0410, proposed): every model call the chat makes goes to the
// near or the far lane. A chatlet's pin decides, then the person's, then
// the lane rule the profile selects for the window's kind; the lane chosen
// must be configured and clear the call's label at the sealed-data wall,
// or the call is not made and the refusal names the choice. The tier wall
// and its approval path stay the model service's: a tier above a lane's
// clearance may still be approved by the person there. A turn's lane is
// chosen when the turn starts and holds for its rounds and for the
// summariser, which extends the turn's request (turnLane); the title
// chooses per call. The choice is journaled on the request entry before
// the call leaves.

// The purposes a lane choice is kept under. A rule is asked about the turn
// and the title; the summariser's is the turn's choice.
const (
	lanePurposeTurn       = purpose
	lanePurposeTitle      = titlePurpose
	lanePurposeSummariser = compactPurpose
)

// Who chose a lane, as RequestMeta.RouteBy spells it.
const (
	laneByChatlet = "pin:chatlet"
	laneByPerson  = "pin:person"
	laneByRule    = "rule:"
	// laneBySetting is the harness, under the person's setting for when far
	// is down (chat_fardown.go).
	laneBySetting = "setting:far-down"
)

// laneChoice is a lane and what chose it.
type laneChoice struct {
	lane   string
	by     string
	reason string
}

// laneInfo is what the coordinator knows of one lane from describe.
type laneInfo struct {
	configured bool
	model      string
	host       string
	local      bool
	trusted    bool
	context    int32
	// streams is how many calls the lane carries at once, 0 for no limit
	// (ADR-0410 §SD12).
	streams int32
	// states is how many conversations' states the lane's server keeps at
	// once, 0 for unknown (ADR-0420 (proposed) §SD1).
	states int32
	// statesSource says where the number came from, and header is the
	// header the lane names a call's conversation with, empty when it
	// sends no name (llm.LaneDescription).
	statesSource string
	header       string
	reason       string
	// health is how the lane was answering when describe was last asked,
	// admits what its walls do with each tier (ADR-0428 (proposed)).
	health llm.LaneHealth
	admits llm.LaneAdmissions
}

// ValidLanePin says s is a pin: near, far, or empty for none.
func ValidLanePin(s string) bool { return s == "" || s == llm.RouteNear || s == llm.RouteFar }

// LaneRuleFor is the lane rule the running profile selects for a window
// kind.
func LaneRuleFor(chatlet bool) string {
	p := profileNow()
	if chatlet {
		return p.ChatletLaneRule
	}
	return p.LaneRule
}

// LaneRuleProblem is why the profile's lane rules cannot be used — an id no
// rule is registered under — naming the variable and the registered ids;
// empty when both are registered.
func LaneRuleProblem() string {
	p := profileNow()
	if why := laneRuleMissing(p.LaneRule, false); why != "" {
		return why
	}
	return laneRuleMissing(p.ChatletLaneRule, true)
}

// laneRuleMissing says id is no registered rule, naming the variable that
// selects the rule for the window kind and the ids that are registered.
func laneRuleMissing(id string, chatlet bool) string {
	if _, ok := harness.LookupLaneRule(id); ok {
		return ""
	}
	variable := LaneRuleEnv.Spec().Name
	if chatlet {
		variable = ChatletLaneRuleEnv.Spec().Name
	}
	return "no lane rule is registered as " + id + " (" + variable + "); the registered rules are " + strings.Join(harness.LaneRuleIds(), ", ")
}

// ResolveLane decides a model call's lane (ADR-0410 §SD6): preset's pin,
// then the person's, then rule — the id of the lane rule the profile
// selects for the window's kind. The lane is checked to be configured and
// to clear the call's label (CheckLaneAnswer); a lane that fails is
// refused, naming the pin or rule and how to configure it, and no other
// lane is tried.
func ResolveLane(preset *Preset, personPin string, rule string, q harness.LaneQuestion) (lane string, by string, reason string, err error) {
	q.Chatlet = preset != nil
	var a harness.LaneAnswer
	switch {
	case preset != nil && preset.Lane != "":
		a, by = harness.LaneAnswer{Lane: preset.Lane, Reason: "this chatlet pins it"}, laneByChatlet
	case personPin != "":
		a, by = harness.LaneAnswer{Lane: personPin, Reason: "you pinned it"}, laneByPerson
	default:
		by = laneByRule + rule
		fn, ok := harness.LookupLaneRule(rule)
		if !ok {
			return "", by, "", &LaneRefusedError{By: by, Why: laneRuleMissing(rule, q.Chatlet)}
		}
		if a, err = fn(q); err != nil {
			return "", by, "", eb.Build().Str("rule", rule).Errorf("the lane rule refused the call: %w", err)
		}
	}
	if cerr := harness.CheckLaneAnswer(q, a); cerr != nil {
		why := cerr.Error()
		if l, ok := q.Lane(a.Lane); ok && !l.Configured {
			why = "the " + a.Lane + " lane is not configured on this host (" + llm.LaneVariables(a.Lane) + ")"
		}
		return "", by, "", &LaneRefusedError{Lane: a.Lane, By: by, Why: why}
	}
	return a.Lane, by, a.Reason, nil
}

// laneRule is the rule the run's profile selects for this window's kind,
// or what the variables select before the run has a profile.
func (inst *coordinator) laneRule() string {
	inst.mu.Lock()
	p, chatlet := inst.profile, inst.preset != nil
	inst.mu.Unlock()
	if p.Id == "" {
		if chatlet {
			return laneRuleOf(ChatletLaneRuleEnv.Get())
		}
		return laneRuleOf(LaneRuleEnv.Get())
	}
	if chatlet {
		return p.ChatletLaneRule
	}
	return p.LaneRule
}

// LaneRefusedError is a model call not made because the lane chosen for it
// is not configured or would carry its content past a wall: the lane, what
// chose it, and why.
type LaneRefusedError struct {
	Lane string
	By   string
	Why  string
}

func (inst *LaneRefusedError) Error() string {
	return "the model call was not made: " + inst.Why + ", chosen by " + inst.By
}

// setLanes takes what describe reports of the lanes.
func (inst *coordinator) setLanes(d llm.Description) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.lanes == nil {
		inst.lanes = map[string]laneInfo{}
	}
	for _, l := range d.Lanes {
		inst.lanes[l.Id] = laneInfo{configured: l.Configured, model: l.Model, host: l.EndpointHost, local: l.Local, trusted: l.Trusted, context: l.ContextTokens, streams: l.Streams, states: l.States, statesSource: l.StatesSource, header: l.SessionHeader, reason: l.Reason, health: l.Health, admits: l.Admits}
	}
	on := inst.lane
	if on == "" {
		on = llm.RouteNear
	}
	if info, ok := inst.lanes[on]; ok {
		inst.route = journalRoute{host: info.host, local: info.local, context: info.context}
	}
}

// lanesNow are the configured lanes as describe reported them, near first.
func (inst *coordinator) lanesNow() (rows []laneRow) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, id := range []string{llm.RouteNear, llm.RouteFar} {
		if info, ok := inst.lanes[id]; ok && info.configured {
			rows = append(rows, laneRow{id: id, info: info})
		}
	}
	return
}

// setLanePin takes the person's pin, near, far or empty; the next turn
// runs under it.
func (inst *coordinator) setLanePin(pin string) { inst.setLanePinBy(pin, false) }

// setLanePinBy is setLanePin with who pins: the person, or the harness under
// their setting.
func (inst *coordinator) setLanePinBy(pin string, bySetting bool) {
	inst.mu.Lock()
	inst.lanePin, inst.pinBySetting = pin, bySetting
	inst.mu.Unlock()
}

// setLaneHealth takes a lane event.
func (inst *coordinator) setLaneHealth(lane string, h llm.LaneHealth) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if info, ok := inst.lanes[lane]; ok {
		info.health = h
		inst.lanes[lane] = info
	}
}

// lanePinNow is the person's pin.
func (inst *coordinator) lanePinNow() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.lanePin
}

// laneQuestion is the question a rule is asked about a call under label.
func (inst *coordinator) laneQuestion(purposeOf string, label agentrun.Label, confined bool) (q harness.LaneQuestion) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	q = harness.LaneQuestion{Purpose: purposeOf, App: inst.ownerAppLocked(), Previous: inst.lane,
		Label: harness.LaneLabel{Tier: uint8(label.Tier), Confined: confined, Tainted: inst.tainted}}
	for _, id := range llm.Routes {
		info, known := inst.lanes[id]
		if !known {
			// Before describe answers, near is the one route the coordinator
			// knows of (setRoute), and far is not there.
			info = laneInfo{configured: id == llm.RouteNear, host: inst.route.host, local: inst.route.local, context: inst.route.context}
			if id != llm.RouteNear {
				info = laneInfo{}
			}
		}
		q.Lanes = append(q.Lanes, harness.LaneView{Id: id, Configured: info.configured, Model: info.model, EndpointHost: info.host,
			Local: info.local, Trusted: info.trusted, ContextTokens: int64(info.context), Streams: info.streams, Clears: !confined || info.local})
	}
	return
}

func (inst *coordinator) ownerAppLocked() string {
	if inst.owner != "" {
		return inst.owner
	}
	return string(ManifestId)
}

// chooseLane decides the lane of a call of purposeOf under label and keeps
// the choice for the call's request entry.
func (inst *coordinator) chooseLane(purposeOf string, label agentrun.Label, confined bool) (c laneChoice, err error) {
	inst.mu.Lock()
	fixed := inst.fixedLane
	inst.mu.Unlock()
	if fixed != nil {
		// A sub-run's lane is chosen once, at its start (ADR-0412 §SD8).
		c = *fixed
		inst.mu.Lock()
		if inst.choices == nil {
			inst.choices = map[string]laneChoice{}
		}
		inst.choices[purposeOf] = c
		inst.mu.Unlock()
		return
	}
	q := inst.laneQuestion(purposeOf, label, confined)
	c.lane, c.by, c.reason, err = ResolveLane(inst.preset, inst.lanePinNow(), inst.laneRule(), q)
	if err != nil {
		return
	}
	c = inst.chosenBy(c)
	inst.mu.Lock()
	if inst.choices == nil {
		inst.choices = map[string]laneChoice{}
	}
	inst.choices[purposeOf] = c
	inst.mu.Unlock()
	return
}

// chosenBy is c with who set the pin it came from: the person, or the
// harness under their setting.
func (inst *coordinator) chosenBy(c laneChoice) laneChoice {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if c.by == laneByPerson && inst.pinBySetting {
		c.by, c.reason = laneBySetting, "far was not answering, and When far is down is set to Migrate to near"
	}
	return c
}

// turnLane is the running turn's choice, taken for a further call of
// purposeOf that extends the turn's request: the call reads the prefix the
// turn's model holds cached, which another lane would read from the start
// (ADR-0316 §SD3, ADR-0410 §SD6). Neither the rule nor a pin moved since
// the turn began is asked. The lane is checked again, since the turn may
// have read sealed data after it was chosen, and no other is tried. Before
// a turn chose one, the call chooses for itself.
func (inst *coordinator) turnLane(purposeOf string, label agentrun.Label, confined bool) (c laneChoice, err error) {
	inst.mu.Lock()
	turn, chosen := inst.choices[lanePurposeTurn]
	fixed := inst.fixedLane
	inst.mu.Unlock()
	if fixed != nil || !chosen {
		return inst.chooseLane(purposeOf, label, confined)
	}
	if cerr := harness.CheckLaneAnswer(inst.laneQuestion(purposeOf, label, confined), harness.LaneAnswer{Lane: turn.lane}); cerr != nil {
		return c, &LaneRefusedError{Lane: turn.lane, By: turn.by, Why: cerr.Error()}
	}
	c = laneChoice{lane: turn.lane, by: turn.by, reason: "the turn's lane, whose cached prefix the call extends"}
	inst.mu.Lock()
	inst.choices[purposeOf] = c
	inst.mu.Unlock()
	return
}

// useLane makes c the turn's lane: the route the marks and compaction read.
func (inst *coordinator) useLane(c laneChoice) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.lane = c.lane
	if info, ok := inst.lanes[c.lane]; ok {
		inst.route = journalRoute{host: info.host, local: info.local, context: info.context}
	}
}

// laneNow is the turn's lane, empty before the first turn chose one.
func (inst *coordinator) laneNow() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.lane
}

// recordLane fills a request entry's lane from the choice kept for the
// call's purpose (ADR-0410 §SD9).
func (inst *coordinator) recordLane(purposeOf string, meta *agentrun.RequestMeta) {
	if meta == nil {
		return
	}
	inst.mu.Lock()
	c, ok := inst.choices[purposeOf]
	inst.mu.Unlock()
	if ok {
		meta.Route, meta.RouteBy, meta.RouteReason = c.lane, c.by, c.reason
	}
}

// lanePinOf is the person's pin a run's entries leave: the lane of the
// latest request a person's pin or their setting chose, or none when a rule or the chatlet
// chose the latest. decided is false when no request records what chose
// it, and the run row's setting stands. A migration that failed leaves the
// pin it went back to.
func lanePinOf(entries []agentrun.Entry) (pin string, decided bool) {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if m, stayed, ok := migrationOf(e); ok && stayed {
			return m.Pin, true
		}
		if e.Kind != agentrun.KindRequest || e.Request == nil || e.Request.RouteBy == "" {
			continue
		}
		if e.Request.RouteBy == laneByPerson || e.Request.RouteBy == laneBySetting {
			return e.Request.Route, true
		}
		return "", true
	}
	return "", false
}

// withLaneRule is what describe said, unless a lane rule the profile
// selects is not registered: then the window offers no model and says why
// (ADR-0410 §SD7), since a misspelt rule must not read as the default.
func withLaneRule(d llm.Description) llm.Description {
	if why := LaneRuleProblem(); why != "" {
		d.Configured, d.Reason = false, why
	}
	return d
}

// laneOption is one choice of the person's lane pin.
type laneOption struct {
	pin   string
	label string
}

// laneOptions are the pins the person may choose under d — Automatic, then
// each configured lane — or, when a chatlet pins the lane, the line that
// says so and no options (ADR-0410 §SD8).
func laneOptions(d llm.Description, preset *Preset, rule string) (options []laneOption, fixed string) {
	if preset != nil && preset.Lane != "" {
		fixed = "Lane: " + preset.Lane + ", set by this chatlet"
		if l, ok := d.Lane(preset.Lane); ok && !l.Configured {
			fixed += "; the host does not configure it (" + llm.LaneVariables(preset.Lane) + "), so nothing is sent"
		}
		return
	}
	options = append(options, laneOption{pin: "", label: "Automatic (rule " + rule + ")"})
	for _, id := range llm.Routes {
		l, ok := d.Lane(id)
		if !ok && id == llm.RouteNear {
			l, ok = llm.LaneDescription{Id: id, Configured: d.Configured, Model: d.Model}, true
		}
		if ok && l.Configured {
			options = append(options, laneOption{pin: id, label: laneLabel(l)})
		}
	}
	return
}

// laneLabel names a lane with its model.
func laneLabel(l llm.LaneDescription) string {
	name := strings.ToUpper(l.Id[:1]) + l.Id[1:]
	if l.Model != "" {
		name += " — " + l.Model
	}
	return name
}

// laneReadout is the bar inspector's line for the lane the conversation's
// calls go to and what chose it; empty before a turn chose one.
func (inst *coordinator) laneReadout() string {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	c, ok := inst.choices[lanePurposeTurn]
	if !ok {
		return ""
	}
	if far := inst.lanes[llm.RouteFar]; !far.configured && c.by == laneByRule+harness.LaneRuleNear {
		// One lane, the near rule: the model line says all there is.
		return ""
	}
	line := "lane " + c.lane
	if info, known := inst.lanes[c.lane]; known && info.model != "" {
		line += " (" + info.model + ")"
	}
	return line + " · chosen by " + c.by + ": " + c.reason
}
