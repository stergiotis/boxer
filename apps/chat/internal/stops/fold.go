package stops

import (
	"encoding/json/v2"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
)

// Journal entry names, forms, and check points for stops (ADR-0370 §SD3, §SD5, §SD6).
const (
	EntryName    = "stop"
	SetEntryName = "stops"
	FormSet      = "set"
	FormFired    = "fired"
	FormNoted    = "noted"
	FormContinue = "continue"
	FormDeclined = "declined"

	PointRequest = "request"
	PointReply   = "reply"
)

// Firing is one stop firing record stored in the journal.
type Firing struct {
	Stop  string   `json:"stop"`
	Then  string   `json:"then"`
	What  string   `json:"what,omitempty"`
	Rows  []string `json:"rows,omitempty"`
	Shown []string `json:"shown,omitempty"`
	More  int      `json:"more,omitempty"`
	Error string   `json:"error,omitempty"`
	Point string   `json:"point"`
}

// Record is the active stop set as persisted in the journal.
type Record struct {
	Stops  []Spec   `json:"stops"`
	Preset []string `json:"preset,omitempty"`
}

// IsEntry reports whether e is an ignorable stop entry with one of the given forms.
func IsEntry(e agentrun.Entry, forms ...string) bool {
	if e.Kind != agentrun.KindIgnorable || e.Name != EntryName {
		return false
	}
	for _, f := range forms {
		if e.Form == f {
			return true
		}
	}
	return false
}

// Acks returns the acknowledged row IDs per stop name folded from the journal.
func Acks(entries []agentrun.Entry) (acked map[string]map[string]struct{}) {
	acked = make(map[string]map[string]struct{})
	type open struct {
		key string
		f   Firing
	}
	var pending []open
	ack := func(keep func(o open) bool) {
		rest := pending[:0]
		for _, o := range pending {
			if keep(o) {
				rest = append(rest, o)
				continue
			}
			set := acked[o.f.Stop]
			if set == nil {
				set = make(map[string]struct{}, len(o.f.Rows))
				acked[o.f.Stop] = set
			}
			for _, id := range o.f.Rows {
				set[id] = struct{}{}
			}
		}
		pending = rest
	}
	for _, e := range entries {
		switch {
		case e.Kind == agentrun.KindUser:
			ack(func(open) bool { return false })
		case IsEntry(e, FormFired, FormNoted):
			var f Firing
			if json.Unmarshal([]byte(e.Body), &f) == nil && f.Stop != "" {
				pending = append(pending, open{key: e.Key, f: f})
			}
		case IsEntry(e, FormContinue):
			ack(func(o open) bool { return o.key != e.Key })
		}
	}
	return
}

// Event is one firing and its resolution as folded from the journal.
type Event struct {
	At     time.Time
	Turn   string
	Key    string
	Firing Firing
	Noted  bool
	Answer string
}

// EventsOf returns all stop firings recorded in entries, oldest first.
func EventsOf(entries []agentrun.Entry) (events []Event) {
	for _, e := range entries {
		switch {
		case IsEntry(e, FormFired, FormNoted):
			var f Firing
			if json.Unmarshal([]byte(e.Body), &f) != nil || f.Stop == "" {
				continue
			}
			events = append(events, Event{At: e.At, Turn: e.Turn, Key: e.Key, Firing: f, Noted: e.Form == FormNoted})
		case IsEntry(e, FormContinue, FormDeclined):
			for i := range events {
				if events[i].Key == e.Key {
					events[i].Answer = e.Form
				}
			}
		}
	}
	return
}

// LastRecord returns the most recently recorded stop set in entries.
func LastRecord(entries []agentrun.Entry) (rec Record, body string, ok bool) {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == agentrun.KindIgnorable && e.Name == SetEntryName && e.Form == FormSet {
			if json.Unmarshal([]byte(e.Body), &rec) != nil {
				return Record{}, "", false
			}
			return rec, e.Body, true
		}
	}
	return
}

// MarshalRecord serializes the stop set in journal format.
func (inst Set) MarshalRecord() string {
	rec := Record{Stops: inst.Specs()}
	if rec.Stops == nil {
		rec.Stops = []Spec{}
	}
	for _, s := range inst {
		if s.Origin == OriginPreset {
			rec.Preset = append(rec.Preset, s.Spec.Name)
		}
	}
	b, _ := json.Marshal(rec)
	return string(b)
}
