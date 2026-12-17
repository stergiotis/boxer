package chat

import (
	chatstops "github.com/stergiotis/boxer/apps/chat/internal/stops"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Stops (ADR-0370): domain compilation, SQL vetting, and journal folding live
// in apps/chat/internal/stops so UI code cannot couple into stop evaluation.

type stopActionE = chatstops.ActionE

const (
	stopActionNone  = chatstops.ActionNone
	stopActionPause = chatstops.ActionPause
	stopActionAsk   = chatstops.ActionAsk
	stopActionStop  = chatstops.ActionStop
	stopActionEnd   = chatstops.ActionEnd
	stopActionClose = chatstops.ActionClose
)

var allStopActions = chatstops.AllActions

func parseStopAction(s string) (a stopActionE, ok bool) { return chatstops.ParseAction(s) }

// Stop is a stop as it is declared: a name, an action, and exactly one kind.
type Stop = chatstops.Spec

const (
	maxStops       = chatstops.MaxStops
	maxStopName    = chatstops.MaxName
	maxStopSQL     = chatstops.MaxSQL
	maxStopPattern = chatstops.MaxPattern
	maxStopRows    = chatstops.MaxRows
	maxStopShown   = chatstops.MaxShown
	stopMatchClip  = chatstops.MatchClip
	minStopAfter   = chatstops.MinAfter

	stopRelJournal   = chatstops.RelJournal
	stopRelToolcalls = chatstops.RelToolcalls
	stopRelArtefact  = chatstops.RelArtefact
	stopRelClock     = chatstops.RelClock
)

var stopRelations = chatstops.Relations

type stopOriginE = chatstops.OriginE

const (
	stopOriginPerson = chatstops.OriginPerson
	stopOriginPreset = chatstops.OriginPreset
)

// stop is a declared stop, constructed: its action, and the statement its
// kind spells.
type stop struct {
	spec   Stop
	then   stopActionE
	kind   string
	origin stopOriginE
	what   string
	sql    string
}

func compileStop(spec Stop, origin stopOriginE) (s stop, err error) {
	c, err := spec.Compile(origin)
	if err != nil {
		return stop{}, err
	}
	return stop{spec: c.Spec, then: c.Then, kind: c.Kind, origin: c.Origin, what: c.What, sql: c.SQL}, nil
}

func cleanStopSQL(sql string) string                  { return chatstops.CleanSQL(sql) }
func checkStopPattern(name string, pattern string) error { return chatstops.CheckPattern(name, pattern) }
func vetStopSQL(name string, sql string) error        { return chatstops.VetSQL(name, sql) }

// stopSet is the stops in force in a conversation: a preset's first, then
// the person's.
type stopSet []stop

func compileStops(specs []Stop, origin stopOriginE) (set stopSet, err error) {
	for _, spec := range specs {
		s, cerr := compileStop(spec, origin)
		if cerr != nil {
			return nil, cerr
		}
		set = append(set, s)
	}
	return set, set.check()
}

func (inst stopSet) check() (err error) {
	if len(inst) > maxStops {
		return eb.Build().Int("count", len(inst)).Int("max", maxStops).Errorf("stop: too many stops")
	}
	seen := make(map[string]struct{}, len(inst))
	for _, s := range inst {
		if _, dup := seen[s.spec.Name]; dup {
			return eb.Build().Str("stop", s.spec.Name).Errorf("stop: two stops share a name")
		}
		seen[s.spec.Name] = struct{}{}
	}
	return
}

func (inst stopSet) specs() (out []Stop) {
	for _, s := range inst {
		out = append(out, s.spec)
	}
	return
}

func (inst stopSet) find(name string) (s stop, ok bool) {
	for _, c := range inst {
		if c.spec.Name == name {
			return c, true
		}
	}
	return
}
