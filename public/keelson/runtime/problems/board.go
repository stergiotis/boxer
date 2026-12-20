package problems

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// Board holds one app instance's problems. Every method is safe from any
// goroutine, and on a nil board does nothing: a test that builds an app
// without mounting it needs no board of its own. Create it with [Attach] in Mount, or [NewBoard] where there is
// no mount context.
type Board struct {
	appId    app.AppIdT
	instance uint64
	log      zerolog.Logger

	mu sync.Mutex
	// conditions holds each source's records in the order it published
	// them; order lists the sources in the order they first published.
	conditions map[string][]Entry
	order      []string
	events     []Entry
	nextId     uint64
	version    uint64
	// snap is the snapshot of version snapVersion, rebuilt on read after a
	// change.
	snap        Snapshot
	snapVersion uint64
	now         func() time.Time
}

// NewBoard returns an empty board for appId's instance. logger receives one
// line per record that appears (ADR-0413 §SD4); a disabled logger is fine.
func NewBoard(appId app.AppIdT, instance uint64, logger zerolog.Logger) (inst *Board) {
	inst = &Board{
		appId:      appId,
		instance:   instance,
		log:        logger,
		conditions: make(map[string][]Entry),
		now:        time.Now,
		// version 1 against snapVersion 0 builds the first snapshot.
		version: 1,
	}
	return
}

// AppId is the app the board belongs to.
func (inst *Board) AppId() (id app.AppIdT) {
	if inst == nil {
		return
	}
	return inst.appId
}

// Instance is the instance key the board belongs to; zero where the host
// allocated none.
func (inst *Board) Instance() (key uint64) {
	if inst == nil {
		return
	}
	return inst.instance
}

// Set replaces everything source published before with ps (ADR-0413 §SD2).
// A call with no problems clears the source. Publishing the same view again
// changes nothing, so a source may re-state it every frame. A record keeps
// its id and its first-seen time across republishes while its code and
// anchor stay; each record new to the source is logged once.
func (inst *Board) Set(source string, ps ...Problem) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	prev := inst.conditions[source]
	if len(prev) == len(ps) {
		// The common case: a source re-stating an unchanged view, perhaps
		// every frame. Compared in place, nothing is copied.
		same := true
		for i := range ps {
			if !unchanged(prev[i], source, ps[i]) {
				same = false
				break
			}
		}
		if same {
			inst.mu.Unlock()
			return
		}
	}
	now := inst.now()
	next := make([]Entry, 0, len(ps))
	var fresh []Entry
	for _, p := range ps {
		p = normalize(source, p)
		e := Entry{Problem: p, Source: source, Life: LifeCondition, First: now, Last: now, Count: 1, CauseText: causeText(p.Cause)}
		if i := slices.IndexFunc(prev, func(x Entry) bool { return x.Code == p.Code && x.Anchor == p.Anchor }); i >= 0 {
			old := prev[i]
			if same(old, e) {
				next = append(next, old)
				continue
			}
			e.Id, e.First = old.Id, old.First
		} else {
			inst.nextId++
			e.Id = inst.nextId
			fresh = append(fresh, e)
		}
		next = append(next, e)
	}
	changed := len(next) != len(prev)
	if !changed {
		for i := range next {
			if next[i].Id != prev[i].Id || !same(next[i], prev[i]) {
				changed = true
				break
			}
		}
	}
	if changed {
		if len(next) == 0 {
			delete(inst.conditions, source)
			inst.order = slices.DeleteFunc(inst.order, func(s string) bool { return s == source })
		} else {
			if _, had := inst.conditions[source]; !had {
				inst.order = append(inst.order, source)
			}
			inst.conditions[source] = next
		}
		inst.version++
	}
	inst.mu.Unlock()
	for _, e := range fresh {
		inst.logOnset(e)
	}
}

// Clear says source has nothing wrong; Set with no problems.
func (inst *Board) Clear(source string) { inst.Set(source) }

// Check is the usual condition: a nil err clears source, any other sets p
// with err as its cause. p's message should be the plain sentence; an empty
// one takes err's text.
func (inst *Board) Check(source string, err error, p Problem) {
	if inst == nil {
		return
	}
	if err == nil {
		inst.Set(source)
		return
	}
	p.Cause = err
	inst.Set(source, p)
}

// Report records an event of source (ADR-0413 §SD2). A repeat with the same
// code, anchor and message raises the earlier record's count and moves its
// last-seen time instead of adding one; a new record is logged once. The
// board keeps MaxEvents, dropping the oldest. id is the record's, for a
// later Dismiss; zero on a nil board.
func (inst *Board) Report(source string, p Problem) (id uint64) {
	if inst == nil {
		return
	}
	now := inst.now()
	p = normalize(source, p)
	inst.mu.Lock()
	if i := slices.IndexFunc(inst.events, func(x Entry) bool {
		return x.Source == source && x.Code == p.Code && x.Anchor == p.Anchor && x.Message == p.Message
	}); i >= 0 {
		inst.events[i].Count++
		inst.events[i].Last = now
		inst.events[i].Cause, inst.events[i].CauseText = p.Cause, causeText(p.Cause)
		inst.events[i].Values, inst.events[i].Items, inst.events[i].Action = p.Values, p.Items, p.Action
		id = inst.events[i].Id
		inst.version++
		inst.mu.Unlock()
		return
	}
	inst.nextId++
	e := Entry{Problem: p, Id: inst.nextId, Source: source, Life: LifeEvent, First: now, Last: now, Count: 1, CauseText: causeText(p.Cause)}
	inst.events = append(inst.events, e)
	if len(inst.events) > MaxEvents {
		inst.events = slices.Delete(inst.events, 0, len(inst.events)-MaxEvents)
	}
	inst.version++
	inst.mu.Unlock()
	inst.logOnset(e)
	id = e.Id
	return
}

// Adopt moves every record of prev onto the board, conditions by source
// and events in order, and empties prev: for an app that reports before
// Mount on a board of its own and attaches the instance's there. Ids are
// the board's anew; nothing is logged again.
func (inst *Board) Adopt(prev *Board) {
	if inst == nil || prev == nil || inst == prev {
		return
	}
	prev.mu.Lock()
	conds, order, events := prev.conditions, prev.order, prev.events
	prev.conditions, prev.order, prev.events = make(map[string][]Entry), nil, nil
	prev.version++
	prev.mu.Unlock()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, src := range order {
		es := conds[src]
		for i := range es {
			inst.nextId++
			es[i].Id = inst.nextId
		}
		if _, had := inst.conditions[src]; !had {
			inst.order = append(inst.order, src)
		}
		inst.conditions[src] = es
	}
	for _, e := range events {
		inst.nextId++
		e.Id = inst.nextId
		inst.events = append(inst.events, e)
	}
	if len(inst.events) > MaxEvents {
		inst.events = slices.Delete(inst.events, 0, len(inst.events)-MaxEvents)
	}
	inst.version++
}

// Dismiss drops the event with id. A condition is not dismissed: it goes
// when its source stops publishing it. It reports whether an event went.
func (inst *Board) Dismiss(id uint64) (dismissed bool) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	n := len(inst.events)
	inst.events = slices.DeleteFunc(inst.events, func(x Entry) bool { return x.Id == id })
	dismissed = len(inst.events) != n
	if dismissed {
		inst.version++
	}
	return
}

// DismissEvents drops every event, of source alone when source is not
// empty.
func (inst *Board) DismissEvents(source string) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	n := len(inst.events)
	inst.events = slices.DeleteFunc(inst.events, func(x Entry) bool { return source == "" || x.Source == source })
	if len(inst.events) != n {
		inst.version++
	}
}

// Snapshot is the board as of now. Taking one after no change is a copy of
// a few words.
func (inst *Board) Snapshot() (s Snapshot) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.snapVersion != inst.version {
		entries := make([]Entry, 0, len(inst.events)+len(inst.order))
		for _, src := range inst.order {
			entries = append(entries, inst.conditions[src]...)
		}
		entries = append(entries, inst.events...)
		sortEntries(entries)
		inst.snap = Snapshot{Entries: entries, Version: inst.version}
		inst.snapVersion = inst.version
	}
	s = inst.snap
	return
}

// sortEntries orders worst first; within a severity conditions before
// events, conditions in the order they appeared, events newest first.
func sortEntries(es []Entry) {
	slices.SortStableFunc(es, func(a Entry, b Entry) int {
		if c := cmp.Compare(b.Severity, a.Severity); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Life, b.Life); c != 0 {
			return c
		}
		if a.Life == LifeEvent {
			return b.Last.Compare(a.Last)
		}
		return 0
	})
}

func (inst *Board) logOnset(e Entry) {
	var ev *zerolog.Event
	switch e.Severity {
	case SeverityInfo:
		ev = inst.log.Info()
	case SeverityWarning:
		ev = inst.log.Warn()
	default:
		ev = inst.log.Error()
	}
	ev = ev.Str("problem_code", e.Code).Str("problem_source", e.Source).Str("problem_life", e.Life.String())
	if e.Anchor != "" {
		ev = ev.Str("problem_anchor", e.Anchor)
	}
	if e.Cause != nil {
		ev = ev.Err(e.Cause)
	}
	ev.Msg(e.Message)
}
