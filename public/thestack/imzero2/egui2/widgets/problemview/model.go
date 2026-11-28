package problemview

import (
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/errorview"
)

// Input is one frame's board. Every zero value is the documented default.
type Input struct {
	// Ids is the host's widget id stack; each entry point opens one scope
	// under it, so two parts in one frame differ in ScopeKey alone.
	Ids *c.WidgetIdStack
	// ScopeKey names this part within the host's id space; empty uses
	// "problems".
	ScopeKey string
	// Problems is the board as of this frame: Board.Snapshot().
	Problems problems.Snapshot
	// State is the host's, kept at one address; nil draws without a
	// floating window and walks causes every frame.
	State *State
	// Anchor narrows RenderBadge, and Render when not empty, to the records
	// about one pane, field or resource: a pane lists its own with Render,
	// Anchor and HideEmpty. RenderChip ignores it.
	Anchor string
	// Title names the floating window; empty is "Problems".
	Title string
	// MaxHeight bounds Render's list, scrolled within it; zero does not.
	MaxHeight float32
	// HideEmpty draws nothing from Render when the board is empty, instead
	// of saying so.
	HideEmpty bool
	// Note is the window's outcome note (keelson-app L7, W8) and NoteAt when
	// it was set. RenderChip draws it on an empty board, and after the chip
	// when it is newer than every record, so an event nobody dismissed does
	// not hide what the person did since. Empty draws no note.
	Note   string
	NoteAt time.Time
}

// State is what survives the frame: whether the floating window is open,
// and each record's walked cause, keyed by the record's id. One State per
// part: a chip and each badge keep their own, since a part over an empty
// board closes its window and two parts sharing a State would open and close
// each other's.
type State struct {
	// Open is whether the floating window shows; the window's own close
	// control clears it.
	Open bool

	causes  map[uint64]cachedCause
	version uint64
}

type cachedCause struct {
	text     string
	captured errorview.Captured
}

// Result is what one entry point reports.
type Result struct {
	// Drawn is whether anything was: false for RenderChip and RenderBadge
	// over an empty board, unless RenderChip drew Input.Note.
	Drawn bool
	// Dismiss is the id of the event the reader dismissed this frame; zero
	// when none. Call Board.Dismiss with it.
	Dismiss uint64
	// Invoked is set when the reader clicked a record's remedy this frame;
	// Action is that remedy and ActionId the record's id.
	Invoked  bool
	Action   problems.Action
	ActionId uint64
}

const defaultScopeKey = "problems"

func (in Input) scopeKey() string {
	if in.ScopeKey == "" {
		return defaultScopeKey
	}
	return in.ScopeKey
}

func (in Input) title() string {
	if in.Title == "" {
		return "Problems"
	}
	return in.Title
}

// ToneOf is the tone a severity is drawn in.
func ToneOf(s problems.SeverityE) (t styletokens.Tone) {
	switch s {
	case problems.SeverityInfo:
		t = styletokens.ToneInfo
	case problems.SeverityWarning:
		t = styletokens.ToneWarning
	default:
		t = styletokens.ToneError
	}
	return
}

// IconOf is the glyph a severity is drawn with.
func IconOf(s problems.SeverityE) (glyph string) {
	switch s {
	case problems.SeverityInfo:
		glyph = icons.IconInfo
	case problems.SeverityWarning:
		glyph = icons.IconWarning
	default:
		glyph = icons.IconError
	}
	return
}

// captured is the walked cause of e, walked once per record and cause
// rather than once per frame.
func (inst *State) captured(e problems.Entry, version uint64) (out errorview.Captured) {
	if e.Cause == nil {
		return
	}
	if inst == nil {
		return errorview.Capture(e.Cause)
	}
	if inst.causes == nil {
		inst.causes = make(map[uint64]cachedCause)
	}
	if inst.version != version {
		inst.version = version
		// Causes of records the board no longer holds go once the cache
		// outgrows what one board keeps.
		if len(inst.causes) > 2*problems.MaxEvents {
			clear(inst.causes)
		}
	}
	if cc, ok := inst.causes[e.Id]; ok && cc.text == e.CauseText {
		return cc.captured
	}
	out = errorview.Capture(e.Cause)
	inst.causes[e.Id] = cachedCause{text: e.CauseText, captured: out}
	return
}
