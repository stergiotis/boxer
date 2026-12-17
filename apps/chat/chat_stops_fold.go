package chat

import (
	"encoding/json/v2"
	"time"

	chatstops "github.com/stergiotis/boxer/apps/chat/internal/stops"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
)

const (
	stopEntryName    = chatstops.EntryName
	stopsEntryName   = chatstops.SetEntryName
	stopsFormSet     = chatstops.FormSet
	stopFormFired    = chatstops.FormFired
	stopFormNoted    = chatstops.FormNoted
	stopFormContinue = chatstops.FormContinue
	stopFormDeclined = chatstops.FormDeclined

	stopPointRequest = chatstops.PointRequest
	stopPointReply   = chatstops.PointReply
)

type stopFiring = chatstops.Firing
type stopsRecord = chatstops.Record

func isStopEntry(e agentrun.Entry, forms ...string) bool { return chatstops.IsEntry(e, forms...) }

func stopAcks(entries []agentrun.Entry) map[string]map[string]struct{} {
	return chatstops.Acks(entries)
}

type stopEvent struct {
	at     time.Time
	turn   string
	key    string
	firing stopFiring
	noted  bool
	answer string
}

func stopEventsOf(entries []agentrun.Entry) (events []stopEvent) {
	src := chatstops.EventsOf(entries)
	events = make([]stopEvent, len(src))
	for i, e := range src {
		events[i] = stopEvent{at: e.At, turn: e.Turn, key: e.Key, firing: e.Firing, noted: e.Noted, answer: e.Answer}
	}
	return
}

func lastStopsRecord(entries []agentrun.Entry) (rec stopsRecord, body string, ok bool) {
	return chatstops.LastRecord(entries)
}

func (inst stopSet) record() (body string) {
	rec := stopsRecord{Stops: inst.specs()}
	if rec.Stops == nil {
		rec.Stops = []Stop{}
	}
	for _, s := range inst {
		if s.origin == stopOriginPreset {
			rec.Preset = append(rec.Preset, s.spec.Name)
		}
	}
	b, _ := json.Marshal(rec)
	return string(b)
}
