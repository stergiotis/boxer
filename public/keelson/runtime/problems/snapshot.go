package problems

import "time"

// Snapshot is an immutable view of a board: its records worst first, then
// conditions before events, conditions in the order they appeared and events
// newest first. The slice is shared between readers of one version and must
// not be modified.
type Snapshot struct {
	Entries []Entry
	// Version moves with every change of the board; a reader that caches
	// something derived from the entries keys it on Version.
	Version uint64
}

// Empty reports whether the board holds nothing.
func (inst Snapshot) Empty() (empty bool) {
	empty = len(inst.Entries) == 0
	return
}

// Worst is the record a one-line summary shows: the first of the order.
func (inst Snapshot) Worst() (e Entry, ok bool) {
	if len(inst.Entries) == 0 {
		return
	}
	e, ok = inst.Entries[0], true
	return
}

// Counts are the records per severity.
func (inst Snapshot) Counts() (errors int, warnings int, infos int) {
	for _, e := range inst.Entries {
		switch e.Severity {
		case SeverityError:
			errors++
		case SeverityWarning:
			warnings++
		default:
			infos++
		}
	}
	return
}

// Anchored is the snapshot narrowed to the records about anchor, in the
// same order. An empty anchor narrows to the window's own records.
func (inst Snapshot) Anchored(anchor string) (out Snapshot) {
	out.Version = inst.Version
	for _, e := range inst.Entries {
		if e.Anchor == anchor {
			out.Entries = append(out.Entries, e)
		}
	}
	return
}

// Lookup is the record with id.
func (inst Snapshot) Lookup(id uint64) (e Entry, ok bool) {
	for _, x := range inst.Entries {
		if x.Id == id {
			return x, true
		}
	}
	return
}

// Source is the snapshot narrowed to source's records.
func (inst Snapshot) Source(source string) (out Snapshot) {
	out.Version = inst.Version
	for _, e := range inst.Entries {
		if e.Source == source {
			out.Entries = append(out.Entries, e)
		}
	}
	return
}

// WorstMessage is the message of the most severe record at least as severe
// as min, or empty: what a catalog field that predates the board ("Error",
// "LastError") reports.
func (inst Snapshot) WorstMessage(min SeverityE) (msg string) {
	if e, ok := inst.Worst(); ok && e.Severity >= min {
		msg = e.Message
	}
	return
}

// WorstLine is WorstMessage with the cause's text after it in parentheses
// when the message does not already say it: the one line a catalog field
// that used to carry the raw error reports.
func (inst Snapshot) WorstLine(min SeverityE) (line string) {
	e, ok := inst.Worst()
	if !ok || e.Severity < min {
		return
	}
	line = e.Message
	if e.CauseText != "" && e.CauseText != e.Message {
		line += " (" + e.CauseText + ")"
	}
	return
}

// Newest is when the board last changed a record: the latest Last of its
// records, zero when it holds none.
func (inst Snapshot) Newest() (t time.Time) {
	for _, e := range inst.Entries {
		if e.Last.After(t) {
			t = e.Last
		}
	}
	return
}
