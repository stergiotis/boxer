package llm

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
)

// The states of a lane (ADR-0420 (proposed) §SD4): the names this host has
// sent a lane's server, each a state the server may be keeping. The model
// service keeps the table because every window's calls pass through it; an
// app knows its own conversation and no other.

// StateWantedFor is how long after its last answer a name's state counts
// as wanted: its conversation is taken to be in use, and what the host
// starts of its own accord leaves it a place. A constant of this cut.
const StateWantedFor = 5 * time.Minute

const (
	// maxLaneStates bounds the names kept for one lane; past it the name
	// longest without a call is forgotten, with no word to the server.
	maxLaneStates = 256
	// maxReleasedNames bounds the finished names one call carries.
	maxReleasedNames = 32
	// maxPendingReleased bounds the finished names that wait for a call.
	maxPendingReleased = 256
)

// TableStates is keelson('llm_states'): one row per name a lane's server
// was sent and may still hold a state for.
const TableStates = "llm_states"

// State is one name on one lane as the service has seen it.
type State struct {
	Lane string
	// Name is the name without the host's prefix; Parent is the name it
	// extends, empty for a conversation's own.
	Name   string
	Parent string
	// App and Instance are who called under the name last.
	App      app.AppIdT
	Instance uint64
	First    time.Time
	Last     time.Time
	// Inflight is the calls under the name not yet answered.
	Inflight int
	Calls    uint64
	// PromptTokens is the size of the name's last answered prompt: what
	// the server can at most have kept of it.
	PromptTokens int64
	// RereadTokens is, over the name's calls, the prompt tokens the server
	// had read before and read again though the request continued the
	// previous one: a state given up, or one the server could not rewind
	// to. Rereads counts the calls that had any. ChangedTokens and Changes
	// are the same for requests that did not continue the previous one, as
	// after a compaction: the harness changed what the server had read.
	// All stay 0 for a server that reports no cached tokens.
	RereadTokens  int64
	Rereads       uint64
	ChangedTokens int64
	Changes       uint64
	// messages and tools are the name's last answered request: one hash
	// per message and the digest of its tools.
	messages []string
	tools    string
	// releasing says the name was released while a call under it ran: it
	// goes, and is told to the server, when that call has ended, since a
	// server cannot mark a state finished that a request is still using.
	releasing bool
	// Wanted says a call is in flight or the last answer is younger than
	// [StateWantedFor].
	Wanted bool
	// LaneStates is the lane's number of states, 0 for unknown.
	LaneStates int32
}

// LaneStates is what an app is told of a lane's states: the lane's number
// and how many names beside the asker's own are wanted on it. It names no
// other window's conversation.
type LaneStates struct {
	Lane string
	// States is the lane's number, 0 for unknown; Source says where it
	// came from (LaneDescription.StatesSource).
	States int32
	Source string
	// Wanted counts the wanted names that are neither the asker's
	// conversation nor below it.
	Wanted int
}

type laneStateTable struct {
	byName map[string]*State
	// released are the finished names the lane's next call carries.
	released []string
}

// stateTable is the service's table of states, by lane.
type stateTable struct {
	mu    sync.Mutex
	lanes map[string]*laneStateTable
}

func (inst *stateTable) lane(id string) (l *laneStateTable) {
	if inst.lanes == nil {
		inst.lanes = map[string]*laneStateTable{}
	}
	l = inst.lanes[id]
	if l == nil {
		l = &laneStateTable{byName: map[string]*State{}}
		inst.lanes[id] = l
	}
	return
}

// parentOfName is the name that name extends: what precedes its first
// "/subrun/", or its last slash for a side call.
func parentOfName(name string) (parent string) {
	if i := strings.Index(name, "/subrun/"); i > 0 {
		return name[:i]
	}
	if i := strings.LastIndexByte(name, '/'); i > 0 {
		return name[:i]
	}
	return ""
}

// isBelow says name is conversation or a name below it.
func isBelow(name string, conversation string) bool {
	return conversation != "" && (name == conversation || strings.HasPrefix(name, conversation+"/"))
}

// begin counts a call under name in, and hands over the finished names
// that wait for a call on the lane. A final call keeps no state and gets
// no row.
func (inst *stateTable) begin(lane string, name string, final bool, sender app.AppIdT, instance uint64, now time.Time) (released []string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	l := inst.lane(lane)
	if !final && name != "" && len(l.released) > 0 {
		// A name called under again must not also be handed out as released.
		l.released = slices.DeleteFunc(l.released, func(s string) bool { return s == name })
	}
	if n := min(len(l.released), maxReleasedNames); n > 0 {
		released = slices.Clone(l.released[:n])
		l.released = slices.Delete(l.released, 0, n)
	}
	if final {
		return
	}
	s := l.byName[name]
	if s == nil {
		s = &State{Lane: lane, Name: name, Parent: parentOfName(name), First: now, Last: now}
		l.byName[name] = s
		inst.boundLocked(l)
	}
	s.App, s.Instance = sender, instance
	s.Inflight++
	// A name called under again is in use, whatever was said of it before.
	s.releasing = false
	return
}

// boundLocked forgets the name longest without a call once the lane holds
// more than maxLaneStates; a name with a call in flight stays.
func (inst *stateTable) boundLocked(l *laneStateTable) {
	for len(l.byName) > maxLaneStates {
		var oldest *State
		for _, s := range l.byName {
			if s.Inflight == 0 && (oldest == nil || s.Last.Before(oldest.Last)) {
				oldest = s
			}
		}
		if oldest == nil {
			return
		}
		delete(l.byName, oldest.Name)
	}
}

// readAgain is what a call read of its name's previous prompt again.
// Known says it could be told: the name had a previous call and the server
// reported its cached tokens. Exactly one of Reread and Changed can be
// more than 0: Reread where the request continued the previous one,
// Changed where it did not.
type readAgain struct {
	Known   bool
	Reread  int64
	Changed int64
}

// continues says a request of messages and tools continues the one before
// it: the same tools, and the earlier messages unchanged at its start.
func continues(prevMessages []string, prevTools string, messages []string, tools string) bool {
	return prevTools == tools && len(messages) >= len(prevMessages) && slices.Equal(prevMessages, messages[:len(prevMessages)])
}

// end counts a call under name out. answered says the server answered it;
// prompt and cached are the answer's prompt tokens and those served from
// the server's state; messages and tools are the request's. What was read
// again is the name's previous prompt, or this one where it is the
// shorter, less what was served from state.
func (inst *stateTable) end(lane string, name string, final bool, answered bool, prompt int64, cached option.Option[int32], messages []string, tools string, now time.Time) (again readAgain) {
	if final {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	l := inst.lane(lane)
	s := l.byName[name]
	if s == nil {
		// Released or forgotten while the call ran.
		return
	}
	s.Inflight = max(s.Inflight-1, 0)
	if s.releasing && s.Inflight == 0 {
		// Released while the call ran: only tell the server if it actually
		// answered at least one call under this name.
		hadState := s.Calls > 0 || answered
		defer func() {
			delete(l.byName, name)
			if hadState {
				l.released = boundReleased(append(l.released, name))
			}
		}()
	}
	if !answered {
		if s.Calls == 0 && s.Inflight == 0 && !s.releasing {
			// The server never read anything under the name.
			delete(l.byName, name)
		}
		return
	}
	if s.Calls > 0 && cached.Has {
		again.Known = true
		n := max(min(s.PromptTokens, prompt)-int64(cached.Val), 0)
		switch {
		case n == 0:
		case continues(s.messages, s.tools, messages, tools):
			again.Reread = n
			s.RereadTokens += n
			s.Rereads++
		default:
			again.Changed = n
			s.ChangedTokens += n
			s.Changes++
		}
	}
	s.Calls++
	s.Last = now
	s.PromptTokens = prompt
	s.messages, s.tools = messages, tools
	return
}

// requeue puts names back that a call took and did not deliver, skipping any
// name that has since become active again on the lane.
func (inst *stateTable) requeue(lane string, names []string) {
	if len(names) == 0 {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	l := inst.lane(lane)
	var keep []string
	for _, n := range names {
		if _, active := l.byName[n]; !active {
			keep = append(keep, n)
		}
	}
	if len(keep) == 0 {
		return
	}
	l.released = boundReleased(append(keep, l.released...))
}

func boundReleased(names []string) []string {
	if len(names) > maxPendingReleased {
		// The oldest go: a server ages out what it was never told of.
		names = names[len(names)-maxPendingReleased:]
	}
	return names
}

// release forgets the names sender's instance called under, and each name
// below them, on every lane, and queues them for the lane's next call. A
// name with a call still running goes when that call has ended (end). A
// name another sender called under is left alone.
func (inst *stateTable) release(names []string, sender app.AppIdT, instance uint64) (n int) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, l := range inst.lanes {
		var gone []string
		for _, s := range l.byName {
			if s.App != sender || s.Instance != instance {
				continue
			}
			for _, name := range names {
				if !isBelow(s.Name, name) {
					continue
				}
				n++
				if s.Inflight > 0 {
					s.releasing = true
				} else {
					gone = append(gone, s.Name)
				}
				break
			}
		}
		// Sorted, so a call's list is the same for the same table.
		slices.Sort(gone)
		for _, name := range gone {
			delete(l.byName, name)
		}
		l.released = boundReleased(append(l.released, gone...))
	}
	return
}

func wantedAt(s *State, now time.Time) bool {
	return s.Inflight > 0 || now.Sub(s.Last) < StateWantedFor
}

// snapshot is every name, by lane and name. states gives a lane's number.
func (inst *stateTable) snapshot(now time.Time, states func(lane string) int32) (rows []State) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for id, l := range inst.lanes {
		n := states(id)
		for _, s := range l.byName {
			row := *s
			row.messages = nil
			row.releasing = false
			row.Wanted, row.LaneStates = wantedAt(s, now), n
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a State, b State) int {
		return cmp.Or(cmp.Compare(a.Lane, b.Lane), cmp.Compare(a.Name, b.Name))
	})
	return
}

// wantedBeside counts lane's wanted names that are neither conversation
// nor below it.
func (inst *stateTable) wantedBeside(lane string, conversation string, now time.Time) (n int) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	l := inst.lanes[lane]
	if l == nil {
		return
	}
	for _, s := range l.byName {
		if wantedAt(s, now) && !isBelow(s.Name, conversation) {
			n++
		}
	}
	return
}

// States is the table of states, by lane and name (keelson('llm_states')).
func (inst *Service) States() (rows []State) {
	return inst.states.snapshot(time.Now(), func(lane string) (n int32) {
		if l, _ := inst.laneOf(lane); l != nil {
			n = l.describe().States
		}
		return
	})
}

// statesBeside is what an app that asks for conversation is told.
func (inst *Service) statesBeside(conversation string) (out []LaneStates) {
	now := time.Now()
	for _, l := range inst.lanes() {
		d := l.describe()
		if !d.Configured {
			continue
		}
		out = append(out, LaneStates{Lane: l.id, States: d.States, Source: d.StatesSource, Wanted: inst.states.wantedBeside(l.id, conversation, now)})
	}
	return
}

// StatesI is the read side of keelson('llm_states'); the service
// implements it beside CallsI.
type StatesI interface {
	States() []State
}

type statesProvider struct{ states StatesI }

func (statesProvider) Name() string                         { return TableStates }
func (statesProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (statesProvider) Schema() *arrow.Schema                { return statesTable(nil).Schema() }

func (p statesProvider) Snapshot(ctx context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var rows []State
	if p.states != nil {
		rows = p.states.States()
	}
	rec = statesTable(rows).Build(proj, len(rows))
	return
}

func statesTable(rows []State) *introspect.Table {
	return introspect.NewTable().
		String("lane", func(i int) string { return rows[i].Lane }).
		String("name", func(i int) string { return rows[i].Name }).
		String("parent", func(i int) string { return rows[i].Parent }).
		String("app", func(i int) string { return string(rows[i].App) }).
		Uint64("instance", func(i int) uint64 { return rows[i].Instance }).
		Bool("wanted", func(i int) bool { return rows[i].Wanted }).
		Int32("inflight", func(i int) int32 { return int32(rows[i].Inflight) }).
		Uint64("calls", func(i int) uint64 { return rows[i].Calls }).
		Int64("prompt_tokens", func(i int) int64 { return rows[i].PromptTokens }).
		Int64("reread_tokens", func(i int) int64 { return rows[i].RereadTokens }).
		Uint64("rereads", func(i int) uint64 { return rows[i].Rereads }).
		Int64("changed_tokens", func(i int) int64 { return rows[i].ChangedTokens }).
		Uint64("changes", func(i int) uint64 { return rows[i].Changes }).
		String("first_at", func(i int) string { return formatTime(rows[i].First) }).
		String("last_at", func(i int) string { return formatTime(rows[i].Last) }).
		Int32("lane_states", func(i int) int32 { return rows[i].LaneStates })
}
