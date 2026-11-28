// Package problems is the app problem board of ADR-0413: an app instance
// publishes what is wrong inside it as records, from any goroutine, and the
// runtime lists every instance's records as keelson('app_problems').
//
// A record is a condition or an event. A condition belongs to a named source
// of the app — "connection", "query", "file:config.toml" — and the source
// re-states its whole view each time it publishes: [Board.Set] replaces what
// the source said before, so a cause that is fixed clears without code of its
// own. An event happened once: [Board.Report] keeps it, a repeat raises its
// count, and it stays until [Board.Dismiss].
//
// The board is reached through [Attach] in Mount. widgets/problemview draws
// a [Snapshot] of it at three scopes: the status row's chip, a pane's badge
// and the full list.
package problems

import (
	"reflect"
	"slices"
	"strconv"
	"time"
)

// SeverityE is how bad a problem is (ADR-0413 §SD1). There is no success:
// the outcome note of a status row stays the app's own.
type SeverityE uint8

const (
	// SeverityUnspecified is taken as SeverityError by the board.
	SeverityUnspecified SeverityE = iota
	// SeverityInfo is a condition the reader should know of that loses
	// nothing: a read-only mode, a fallback in use.
	SeverityInfo
	// SeverityWarning is something that happened with a loss — rows
	// skipped, a value clamped — or a condition that degrades what comes
	// next.
	SeverityWarning
	// SeverityError is something asked for that did not happen.
	SeverityError
)

func (inst SeverityE) String() (s string) {
	switch inst {
	case SeverityInfo:
		s = "info"
	case SeverityWarning:
		s = "warning"
	case SeverityError:
		s = "error"
	default:
		s = "unspecified"
	}
	return
}

// Word is the severity as the reader reads it, capitalised: the word that
// goes with the icon and the tone, so a severity never rests on colour.
func (inst SeverityE) Word() (s string) {
	switch inst {
	case SeverityInfo:
		s = "Note"
	case SeverityWarning:
		s = "Warning"
	default:
		s = "Error"
	}
	return
}

// LifeE says whether a record is a condition or an event (ADR-0413 §SD2).
type LifeE uint8

const (
	LifeUnspecified LifeE = iota
	// LifeCondition is a state its source owns; it goes when the source
	// stops publishing it. It cannot be dismissed.
	LifeCondition
	// LifeEvent happened once; it stays until dismissed.
	LifeEvent
)

func (inst LifeE) String() (s string) {
	switch inst {
	case LifeCondition:
		s = "condition"
	case LifeEvent:
		s = "event"
	default:
		s = "unspecified"
	}
	return
}

// Value is one structured fact of a problem: the offending value, a count,
// the name of a column. An agent reads it without parsing the message.
type Value struct {
	Key   string
	Value string
}

// Action is the one remedy a problem may offer: a command of the app's
// catalog and its CBOR arguments, applied as the person through
// app.FrameContextI.OperationGesture when the reader clicks it. An agent
// reading the record can call the same command. An app without a catalog
// may name a command it handles itself; the widget only reports the click.
type Action struct {
	// Label is the button's text, verb and object: "Reconnect", "Show
	// the 37 rows".
	Label string
	// Op is the command's name.
	Op string
	// Args is CBOR of the command's argument type; nil for none.
	Args []byte
}

// IsZero reports whether no action is offered.
func (inst Action) IsZero() (zero bool) {
	zero = inst.Op == "" && inst.Label == ""
	return
}

// Problem is what an app publishes (ADR-0413 §SD1).
type Problem struct {
	// Code is lower snake case and stable within the app: readers branch
	// and deduplicate on it. Empty takes the source's name.
	Code string
	// Severity; unspecified is taken as an error.
	Severity SeverityE
	// Message is one plain sentence: what failed, why if known, what to do
	// (keelson-ux N5). Empty takes the cause's text.
	Message string
	// Cause is the verbatim error, drawn under the message.
	Cause error
	// Anchor names the pane, field or resource the problem is about, as
	// the app names it to a pane's badge; empty means the window.
	Anchor string
	// Values are the problem's structured facts, in order: a count, the
	// offending value. At most MaxValues; a list of affected things goes in
	// Items.
	Values []Value
	// Items lists the things a partial success left out or a check found —
	// tables moved, rows skipped — one line each, drawn in a bounded
	// scrolled list under the message. At most MaxItems.
	Items []string
	// Action is the remedy, if any.
	Action Action
}

// Entry is a record on the board: the problem and what the board keeps
// about it.
type Entry struct {
	Problem
	// Id is the board's id for the record, unique per board; a condition
	// republished with the same code and anchor keeps its id.
	Id     uint64
	Source string
	Life   LifeE
	// First is when the record appeared, Last when it last changed (a
	// condition) or recurred (an event).
	First time.Time
	Last  time.Time
	// Count is how many times an event recurred; 1 for a condition.
	Count uint32
	// CauseText is Cause's one line, kept so a reader off the app's
	// goroutines need not call Error on a value it does not own.
	CauseText string
}

// MaxEvents bounds the events a board keeps; the oldest goes first.
const MaxEvents = 64

// MaxMessageRunes bounds a message and a cause's line as the board keeps
// them.
const MaxMessageRunes = 1000

// MaxValues bounds the values a problem carries.
const MaxValues = 16

// MaxItems bounds the item lines a problem carries; past it the last line
// says how many more there were.
const MaxItems = 1000

func normalize(source string, p Problem) (out Problem) {
	out = p
	if out.Code == "" {
		out.Code = source
	}
	if out.Severity == SeverityUnspecified || out.Severity > SeverityError {
		out.Severity = SeverityError
	}
	if out.Message == "" && out.Cause != nil {
		out.Message = out.Cause.Error()
	}
	out.Message = clip(out.Message)
	if len(out.Values) > MaxValues {
		out.Values = out.Values[:MaxValues]
	}
	out.Values = slices.Clone(out.Values)
	if len(out.Items) > MaxItems {
		more := len(out.Items) - (MaxItems - 1)
		out.Items = append(slices.Clone(out.Items[:MaxItems-1]), "… and "+strconv.Itoa(more)+" more")
	} else {
		out.Items = slices.Clone(out.Items)
	}
	out.Action.Args = slices.Clone(out.Action.Args)
	return
}

func causeText(err error) (s string) {
	if err != nil {
		s = clip(err.Error())
	}
	return
}

func clip(s string) string {
	n := 0
	for i := range s {
		if n == MaxMessageRunes {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

// same reports whether two entries would draw and read alike: what a
// republish compares so that publishing an unchanged view every frame
// changes nothing.
func same(a Entry, b Entry) (eq bool) {
	eq = a.Code == b.Code && a.Severity == b.Severity && a.Message == b.Message &&
		a.Anchor == b.Anchor && a.CauseText == b.CauseText &&
		slices.Equal(a.Values, b.Values) && slices.Equal(a.Items, b.Items) &&
		a.Action.Label == b.Action.Label && a.Action.Op == b.Action.Op && slices.Equal(a.Action.Args, b.Action.Args)
	return
}

// unchanged reports whether publishing p from source would keep e as it
// is, without normalizing (and so copying) p: what lets a source re-state
// its view every frame without allocating.
func unchanged(e Entry, source string, p Problem) (eq bool) {
	code := p.Code
	if code == "" {
		code = source
	}
	sev := p.Severity
	if sev == SeverityUnspecified || sev > SeverityError {
		sev = SeverityError
	}
	if code != e.Code || sev != e.Severity || p.Anchor != e.Anchor {
		return false
	}
	ct := ""
	if p.Cause != nil {
		// Error() may allocate; the same pointer is the cheap case.
		if samePointer(p.Cause, e.Cause) {
			ct = e.CauseText
		} else {
			ct = causeText(p.Cause)
		}
	}
	if ct != e.CauseText {
		return false
	}
	msg := p.Message
	if msg == "" && p.Cause != nil {
		msg = ct
	}
	if len(msg) > MaxMessageRunes || len(p.Values) > MaxValues || len(p.Items) > MaxItems {
		// Clipped on the way in: compare the normalized form.
		n := normalize(source, p)
		return n.Message == e.Message && slices.Equal(n.Values, e.Values) && slices.Equal(n.Items, e.Items) &&
			n.Action.Label == e.Action.Label && n.Action.Op == e.Action.Op && slices.Equal(n.Action.Args, e.Action.Args)
	}
	eq = msg == e.Message && slices.Equal(p.Values, e.Values) && slices.Equal(p.Items, e.Items) &&
		p.Action.Label == e.Action.Label && p.Action.Op == e.Action.Op && slices.Equal(p.Action.Args, e.Action.Args)
	return
}

// samePointer reports whether a and b are the same pointer-typed error.
// Interface equality is not used on other kinds: an error whose dynamic
// type is not comparable (a struct holding a slice) panics under ==.
func samePointer(a error, b error) (same bool) {
	if a == nil || b == nil {
		return false
	}
	ta := reflect.TypeOf(a)
	if ta.Kind() != reflect.Pointer || ta != reflect.TypeOf(b) {
		return false
	}
	same = reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
	return
}
