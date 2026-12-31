package chatview

import (
	"time"

	"github.com/stergiotis/boxer/public/hashing/splitmix64"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// FlagsE is a message's bitset of markers.
type FlagsE uint8

const (
	// FlagSystem marks a system line — a join, a leave, an encryption notice
	// — drawn centred without a bubble. Its Sender is ignored.
	FlagSystem FlagsE = 1 << iota
	// FlagDeleted marks a retracted message: the bubble shows a placeholder
	// and the body is not drawn.
	FlagDeleted
	// FlagEdited marks an edited message; [Model.EditedMS] carries when.
	FlagEdited
	// FlagMarker marks a row that is not a message — a read marker the host
	// places between messages. It is drawn as its other flags say and left
	// out of the header's count.
	FlagMarker
)

// StatusE is a message's delivery status, shown on the viewer's own bubbles.
type StatusE uint8

const (
	StatusNone StatusE = iota
	StatusSent
	StatusDelivered
	StatusRead
	StatusFailed
)

// LayoutE selects the transcript's arrangement.
type LayoutE uint8

const (
	// LayoutAuto derives the layout from the data: a dialogue when exactly
	// two participants speak and the viewer is one of them, a group
	// otherwise.
	LayoutAuto LayoutE = iota
	// LayoutDialogue: no names, no avatars; the viewer right, the other left.
	LayoutDialogue
	// LayoutGroup: names in the participant's colour and an initials disc on
	// every cluster; the viewer's own bubbles on the right when a viewer is
	// set.
	LayoutGroup
	// LayoutThread: every message a full-width block from the left edge,
	// the viewer's tinted, under a line with the sender's name on a
	// cluster's first message and the time. Nothing is right-aligned, so a
	// host body is laid out at the pane's width and never measured — the
	// arrangement for long bodies: documents, code, a tool trail.
	LayoutThread
)

// Participant is one party to the conversation.
type Participant struct {
	Name string
	// Color is the participant's colour for the name and the avatar disc. A
	// zero Color takes the design system's qualitative cycle by index.
	Color color.Color
}

// Model is the transcript, one slice per attribute over message ordinals in
// display order (ascending time). Every per-message slice has the same length;
// EditedMS may be nil when no message is edited, and the reaction slices may
// all be nil when there are none. [Model.Validate] checks the invariants.
type Model struct {
	// TimeMS is the send time, UTC epoch milliseconds, ascending.
	TimeMS []int64
	// Sender indexes Participants; -1 for a system line.
	Sender []int32
	// Body is the plain text. A message the host draws through [Input.Block]
	// still carries it: the quote strip and the reply preview read it.
	Body []string
	// ReplyTo is the ordinal of the quoted message, -1 for none.
	ReplyTo []int32
	Flags   []FlagsE
	Status  []StatusE
	// EditedMS is when an edited message was edited; read only where
	// FlagEdited is set. May be nil.
	EditedMS []int64
	// Key names each message for as long as it exists — a message id, a
	// record id — so the height a message measured and its node in the
	// accessibility tree stay with it when messages are inserted before it.
	// Keys must be distinct. May be nil: the key is then derived from the
	// message's place among the rows that are not markers, which holds while
	// a marker comes and goes before it but not when messages are inserted
	// before it.
	Key []uint64

	Participants []Participant

	// The reactions of message i are ReactionKey[ReactionOff[i]:ReactionOff[i+1]]
	// with their ReactionCount and ReactionWho — a ragged co-array, the
	// leeway values-plus-offsets idiom. len(ReactionOff) is len(TimeMS)+1, or
	// 0 when the model carries no reactions at all.
	ReactionOff   []int32
	ReactionKey   []string
	ReactionCount []int32
	// ReactionWho lists who reacted, already joined for the hover; "" when
	// unknown.
	ReactionWho []string
}

// Len is the number of messages.
func (inst *Model) Len() int { return len(inst.TimeMS) }

// Validate checks the slice lengths and index ranges. A model that fails it
// is not drawn; Render shows the reason instead.
func (inst *Model) Validate() error {
	n := len(inst.TimeMS)
	if len(inst.Sender) != n || len(inst.Body) != n || len(inst.ReplyTo) != n ||
		len(inst.Flags) != n || len(inst.Status) != n {
		return eb.Build().
			Int("timeMS", n).Int("sender", len(inst.Sender)).Int("body", len(inst.Body)).
			Int("replyTo", len(inst.ReplyTo)).Int("flags", len(inst.Flags)).Int("status", len(inst.Status)).
			Errorf("chatview: per-message slices disagree on length")
	}
	if inst.EditedMS != nil && len(inst.EditedMS) != n {
		return eb.Build().Int("editedMS", len(inst.EditedMS)).Int("messages", n).
			Errorf("chatview: EditedMS length does not match messages")
	}
	if inst.Key != nil && len(inst.Key) != n {
		return eb.Build().Int("key", len(inst.Key)).Int("messages", n).
			Errorf("chatview: Key length does not match messages")
	}
	np := int32(len(inst.Participants))
	for i := range n {
		if s := inst.Sender[i]; s < -1 || s >= np {
			return eb.Build().Int("message", i).Int32("participant", s).Int32("participants", np).
				Errorf("chatview: message participant index out of range")
		}
		if r := inst.ReplyTo[i]; r < -1 || int(r) >= n {
			return eb.Build().Int("message", i).Int32("replyTo", r).Int("messages", n).
				Errorf("chatview: message reply target out of range")
		}
		if i > 0 && inst.TimeMS[i] < inst.TimeMS[i-1] {
			return eb.Build().Int("message", i).Int("prev", i-1).
				Errorf("chatview: message timestamp is earlier than previous message")
		}
	}
	if len(inst.ReactionOff) == 0 {
		if len(inst.ReactionKey) != 0 {
			return eb.Build().Int("reactionKeys", len(inst.ReactionKey)).
				Errorf("chatview: reaction keys present without offsets")
		}
		return nil
	}
	if len(inst.ReactionOff) != n+1 {
		return eb.Build().Int("reactionOff", len(inst.ReactionOff)).Int("messages", n).
			Errorf("chatview: ReactionOff length does not match messages+1")
	}
	nr := len(inst.ReactionKey)
	if len(inst.ReactionCount) != nr || len(inst.ReactionWho) != nr {
		return eb.Build().Int("key", nr).Int("count", len(inst.ReactionCount)).Int("who", len(inst.ReactionWho)).
			Errorf("chatview: reaction slices disagree on length")
	}
	if inst.ReactionOff[0] != 0 || int(inst.ReactionOff[n]) != nr {
		return eb.Build().Int32("first", inst.ReactionOff[0]).Int32("last", inst.ReactionOff[n]).Int("reactions", nr).
			Errorf("chatview: ReactionOff span does not match reactions length")
	}
	for i := range n {
		if inst.ReactionOff[i] > inst.ReactionOff[i+1] {
			return eb.Build().Int("message", i).
				Errorf("chatview: ReactionOff is not monotone")
		}
	}
	return nil
}

// key is message i's key: Key's, else one derived from its place among the
// rows that are not markers (see keyCounter).
func (inst *Model) key(i int) uint64 {
	if inst.Key != nil {
		return inst.Key[i]
	}
	var kc keyCounter
	for j := range i {
		kc.next(inst, j)
	}
	return kc.next(inst, i)
}

// keyCounter derives message keys in ordinal order when the model carries
// none. A message is keyed by how many messages that are not markers come
// before it, a marker by the same count and its place in a run of markers.
// The key so holds while a marker is inserted or moved before a message and
// while a message's time or body changes — a host's pending reply carries
// the current time — and changes when messages are inserted before it.
type keyCounter struct {
	messages, markers uint64
}

// markerKeySalt separates a marker's key from a message's.
const markerKeySalt uint64 = 0x6d61726b65720000

func (inst *keyCounter) next(m *Model, i int) (k uint64) {
	if m.Flags[i]&FlagMarker != 0 {
		k = splitmix64.Forward(splitmix64.Forward(inst.messages^markerKeySalt) ^ inst.markers)
		inst.markers++
		return
	}
	k = splitmix64.Forward(inst.messages)
	inst.messages++
	inst.markers = 0
	return
}

// Reactions returns the reaction slices of message i (all empty when the
// model has none).
func (inst *Model) Reactions(i int) (keys []string, counts []int32, who []string) {
	if len(inst.ReactionOff) == 0 || i < 0 || i+1 >= len(inst.ReactionOff) {
		return
	}
	lo, hi := inst.ReactionOff[i], inst.ReactionOff[i+1]
	return inst.ReactionKey[lo:hi], inst.ReactionCount[lo:hi], inst.ReactionWho[lo:hi]
}

// State is what survives frames. The zero value is usable: nothing selected,
// following the tail, the default window.
type State struct {
	sel      int32 // ordinal+1; 0 none
	unfollow bool
	window   int
	jump     int32 // ordinal+1; 0 none
	// jumpTop brings the jump's message to the top of the view rather
	// than its middle (ScrollToStart).
	jumpTop bool
	paneW   float32
	shown   bool
	// fits holds the measured width of the viewer's host-drawn bubbles, by
	// ordinal (see blockFit).
	fits map[int]blockFit
	// seek is the jump under way (ordinal+1; 0 none): its target is laid
	// out and the scroll asked for it every frame until the target sits
	// where the jump put it, since the units between it and the viewport
	// may still be measured on the way. seekAlign is its ScrollToCursor
	// alignment, seekLeft the shown frames it may still take, seekErr the
	// distance left at the last readback (0 before the first).
	seek      int32
	seekAlign uint8
	seekLeft  int
	seekErr   float32
	// seenKey is the newest message's key when the view last followed the
	// tail, and unseen how many messages have come after it since, as of the
	// last frame.
	seenKey uint64
	unseen  int
	// virt is the height cache and the viewport readback (virt.go); its
	// zero value has measured nothing.
	virt virt
}

// blockFit is one viewer's bubble's host-drawn body, measured: its natural
// width under a bubble limit, for the message body it was measured on. A
// changed body or limit measures again.
type blockFit struct {
	body      string
	bubbleW   float32
	w         float32
	measuring bool
}

// Selected is the selected message's ordinal, -1 for none.
func (inst *State) Selected() int32 { return inst.sel - 1 }

// SetSelected selects a message by ordinal; a negative ordinal clears.
func (inst *State) SetSelected(ordinal int32) {
	if ordinal < 0 {
		inst.sel = 0
		return
	}
	inst.sel = ordinal + 1
}

// Follow reports whether the view is pinned to the tail.
func (inst *State) Follow() bool { return !inst.unfollow }

// SetFollow pins the view to the tail (true) or releases it.
func (inst *State) SetFollow(on bool) { inst.unfollow = !on }

// Window is how many of the newest messages the transcript holds; of
// those, only the ones near the viewport are laid out (see the package doc).
func (inst *State) Window() int {
	if inst.window <= 0 {
		return defaultWindow
	}
	return inst.window
}

// SetWindow sets how many of the newest messages the transcript holds; 0
// restores the default.
func (inst *State) SetWindow(n int) { inst.window = n }

// JumpTo asks the next Render to bring a message into view, widening the
// window when the message is older than it, and releases the tail.
func (inst *State) JumpTo(ordinal int32) {
	if ordinal < 0 {
		inst.jump = 0
		return
	}
	inst.jump = ordinal + 1
	inst.jumpTop = false
	inst.unfollow = true
}

// ScrollToStart asks the next Render to scroll so that a message's first line
// is at the top of the view — where a reader starts a long answer that
// just arrived — and releases the tail. A message shorter than what is
// below it in the view ends up where following would have put it.
func (inst *State) ScrollToStart(ordinal int32) {
	inst.JumpTo(ordinal)
	inst.jumpTop = ordinal >= 0
}

// Block is a host-drawn message body: Render runs at draw time inside the
// bubble and must scope its own widget ids. The bubble is already inside
// its row's IdScope(PrepareSeq(ordinal)), so the ids a body draws are the
// message's own; a host scope must not repeat that push — the id stack
// combines by XOR, and the same id pushed twice on one path cancels,
// giving every message's widgets the same ids. The body is laid out
// left-aligned on either side, and a viewer's bubble is fitted to it. Height is the height the host
// expects the body to take, advisory in this cut — the scroll area lays the
// body out itself — and the contract the etable path would read.
type Block struct {
	Height float32
	Render func()
}

// Input is the per-frame render request.
type Input struct {
	// Ids is the host's widget id stack; Render opens IdScope(ScopeKey)
	// around the whole transcript, so two instances under one parent need
	// distinct keys.
	Ids      *c.WidgetIdStack
	ScopeKey string
	Model    *Model
	State    *State
	// Viewer is the participant whose messages sit on the right; -1 for
	// nobody.
	Viewer int32
	Layout LayoutE
	// Location formats the day separators and the hover times; nil is UTC.
	Location *time.Location
	// Block draws a message's body in the host's own way; nil, or a false
	// second result, draws Model.Body wrapped.
	Block func(ordinal int) (Block, bool)
	// SystemBlocks asks Block for system lines too. Its Render then draws
	// the whole line, in place of the centred weak text, under the row's
	// IdScope(PrepareSeq(ordinal)) as a bubble's body is.
	SystemBlocks bool
	// FillHost tells Render its host already bounds its height, so the
	// transcript fills that rect rather than flooring to a minimum. Dock-tab
	// leaves set it; an unbounded gallery scroll host leaves it false.
	FillHost bool
	// BubbleFraction is the bubble's maximum width as a fraction of the
	// pane's; 0 is the default.
	BubbleFraction float32
	// InteractiveBlocks gives a Block's own widgets the pointer: the
	// bubbles sense no click, so nothing is selected and Result.Clicked
	// stays -1, and a button, a code block's action row or selectable
	// text drawn by a Block takes its clicks. A click-sensed frame wins
	// the pointer over everything inside it.
	InteractiveBlocks bool
}

// Result is what the frame's input did.
type Result struct {
	// Clicked is the ordinal of the bubble clicked this frame, -1 for none.
	// The selection has already moved to it.
	Clicked int32
	// JumpTo is the ordinal of a quote strip clicked this frame, -1 for none.
	// The state's jump has already been requested.
	JumpTo int32
	// OlderWanted reports the "older" affordance was pressed; the window
	// has already widened.
	OlderWanted bool
}
