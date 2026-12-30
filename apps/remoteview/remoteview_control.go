package remoteview

import (
	"context"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

const (
	areaKey = "input"
	// clipboardKey is the persisted key of the clipboard setting.
	clipboardKey = "clipboard"
	// clipboardSource names the text's origin on the broker's record.
	clipboardSource = string(AppId) + ":remote-screen"
	sourceClipboard = "clipboard"

	tipControl   = "Send the host your keys, pointer and pastes while they are over its screen. If another viewer operates the host, this takes it over. F1, F2, F8, Ctrl+Enter and the desktop's Alt shortcuts stay here."
	tipClipboard = "Which way copied text travels while you have control. To the host: only when you paste there. From the host: whenever something is copied there, which replaces what you copied here. A paste there always takes the text from here, so copying and pasting on the host itself needs both ways."
	tipNoControl = "Available once the window is watching a host."

	noteTooLong = "The text is too long to paste on the host"
	noteKept    = "Nothing was pasted: the Clipboard setting keeps your text here"
)

// clipboardE says which way copied text may travel.
type clipboardE uint8

const (
	clipboardBoth clipboardE = iota
	clipboardToHost
	clipboardFromHost
	clipboardOff
)

var allClipboards = []clipboardE{clipboardBoth, clipboardToHost, clipboardFromHost, clipboardOff}

func (inst clipboardE) toHost() (yes bool) { return inst == clipboardBoth || inst == clipboardToHost }
func (inst clipboardE) fromHost() (yes bool) {
	return inst == clipboardBoth || inst == clipboardFromHost
}

// String is the choice as the window shows it.
func (inst clipboardE) String() (s string) {
	switch inst {
	case clipboardBoth:
		return "Both ways"
	case clipboardToHost:
		return "To the host"
	case clipboardFromHost:
		return "From the host"
	case clipboardOff:
		return "Off"
	}
	return "?"
}

// storedClipboards are the setting's stored forms, which stay when a label
// changes.
var storedClipboards = map[clipboardE]string{
	clipboardBoth: "both", clipboardToHost: "to-host", clipboardFromHost: "from-host", clipboardOff: "off",
}

// decodeClipboard reads a stored setting. One it does not know is off, since
// the person may have chosen to restrict it.
func decodeClipboard(raw []byte) (v clipboardE) {
	for v, s := range storedClipboards {
		if s == string(raw) {
			return v
		}
	}
	return clipboardOff
}

func (inst *App) setClipboard(v clipboardE) {
	inst.clipboard.Store(uint32(v))
	if inst.storage == nil {
		return
	}
	if err := inst.storage.Set(inst.ioCtx, clipboardKey, []byte(storedClipboards[v])); err != nil {
		inst.log.Warn().Err(err).Msg("remoteview: the clipboard setting was not stored")
	}
}

func (inst *App) clipboardSetting() (v clipboardE) { return clipboardE(inst.clipboard.Load()) }

// note is the status row's line about the last thing that happened.
type note struct {
	mu   sync.Mutex
	text string
	at   time.Time
}

func (inst *note) set(text string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.text, inst.at = text, time.Now()
}

func (inst *note) get() (text string, at time.Time) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.text, inst.at
}

// copies hands the newest text copied on the host from the goroutine that
// reads the connection to the one that writes the clipboard. An older one that
// is still waiting is dropped: the clipboard would lose it anyway.
type copies chan string

func (inst copies) put(text string) {
	for {
		select {
		case inst <- text:
			return
		default:
		}
		select {
		case <-inst:
		default:
		}
	}
}

// fromHost is the watcher's OnClipboard.
func (inst *App) fromHost(queue copies, text string) {
	if text != "" && inst.clipboardSetting().fromHost() {
		queue.put(text)
	}
}

// writeCopies puts what arrives on the local clipboard until work ends.
func (inst *App) writeCopies(work context.Context, queue copies) {
	for {
		var text string
		select {
		case <-work.Done():
			return
		case text = <-queue:
		}
		if inst.bus == nil {
			inst.problems.Report(sourceClipboard, problems.Problem{Code: "no_bus",
				Message: "The text copied on the host did not reach the clipboard here: this application gives the window no bus."})
			continue
		}
		rec, err := clipboardbroker.Write(work, inst.bus, clipboardbroker.Payload{Text: text, Source: clipboardSource})
		switch {
		case work.Err() != nil:
			return
		case err != nil && rec.Refused:
			inst.problems.Report(sourceClipboard, problems.Problem{Code: "copy_refused", Severity: problems.SeverityWarning,
				Message: "The clipboard here refused the text copied on the host: " + rec.Reason + "."})
		case err != nil:
			inst.problems.Report(sourceClipboard, problems.Problem{Code: "copy_failed", Cause: err,
				Message: "The text copied on the host did not reach the clipboard here. Copy it again."})
		default:
			inst.note.set("Copied from the host")
		}
	}
}

// host is the part of the watcher that takes input.
type hostI interface {
	Send(events ...*carrierclient.InputEvent) (sent bool)
	Paste(text string) (sent bool)
}

var _ hostI = (*carrierwatch.Watcher)(nil)

// operating says whether the remote screen takes input this frame. The host
// starts a new stream when a viewer comes or goes and when its size changes;
// until that has a picture the last one takes the input, since an area that is
// not drawn loses the keyboard.
func (inst *App) operating() (yes bool) {
	ph := inst.machine.Current()
	return inst.session != nil && inst.status.InControl &&
		(ph == phaseWatching || (ph == phaseWaiting && inst.picture != nil))
}

// forwardInput sends last frame's events over the remote screen. It runs in
// every frame, because an area that was not drawn still reports that it lost
// the keyboard.
func (inst *App) forwardInput() {
	handle := widgethandle.Make(inst.ids.PrepareStr(areaKey).Derive())
	rows := c.CurrentApplicationState.StateManager.GetInputAreaRows(handle)
	if len(rows) == 0 || inst.session == nil || inst.perAreaX <= 0 || inst.perAreaY <= 0 {
		return
	}
	if left := forward(inst.session.watcher, rows, inst.perAreaX, inst.perAreaY, inst.clipboardSetting().toHost()); left != "" && inst.status.InControl {
		inst.note.set(left)
	}
}

// Modifier bits of the carrier's messages.
const modCommand = 2 | 16 // ctrl and the platform's command key

// forward translates events over the area into the host's input. perX and perY
// are the host's points per point of the area. left is why a paste was left out,
// for the person; what else is refused, for want of control, is meant to be.
func forward(to hostI, rows []c.InputAreaRow, perX, perY float32, paste bool) (left string) {
	events := make([]*carrierclient.InputEvent, 0, len(rows))
	key := func(name string, row c.InputAreaRow, mods uint32) {
		events = append(events, &carrierclient.InputEvent{Event: &carrierclient.InputEvent_Key{Key: &carrierclient.KeyEvent{
			Key: name, Pressed: row.Pressed, Repeat: row.Repeat, Modifiers: mods,
		}}})
	}
	for _, row := range rows {
		mods := uint32(row.Modifiers)
		ev := &carrierclient.InputEvent{}
		switch row.Kind {
		case c.InputAreaKindKey:
			key(row.Key, row, mods)
			continue
		case c.InputAreaKindModifiers:
			// The host takes the modifiers from any key event, and this name
			// stands for no key of its own there.
			key("Shift", row, mods)
			continue
		case c.InputAreaKindCopy, c.InputAreaKindCut:
			// The host makes a copy or a cut of the shortcut again.
			row.Pressed = true
			name := "C"
			if row.Kind == c.InputAreaKindCut {
				name = "X"
			}
			key(name, row, modCommand)
			continue
		case c.InputAreaKindPaste:
			if !paste {
				left = noteKept
				continue
			}
			if len(row.Text) > carrierwatch.MaxPaste {
				left = noteTooLong
				continue
			}
			to.Send(events...)
			events = events[len(events):]
			to.Paste(row.Text)
			continue
		case c.InputAreaKindText:
			ev.Event = &carrierclient.InputEvent_Text{Text: &carrierclient.TextInput{Text: row.Text}}
		case c.InputAreaKindMove:
			ev.Event = &carrierclient.InputEvent_MouseMove{MouseMove: &carrierclient.MouseMove{X: row.X * perX, Y: row.Y * perY}}
		case c.InputAreaKindButton:
			ev.Event = &carrierclient.InputEvent_MouseButton{MouseButton: &carrierclient.MouseButton{
				X: row.X * perX, Y: row.Y * perY, Button: uint32(row.Button), Pressed: row.Pressed, Modifiers: mods,
			}}
		case c.InputAreaKindGone:
			ev.Event = &carrierclient.InputEvent_PointerGone{PointerGone: &carrierclient.PointerGone{}}
		case c.InputAreaKindWheel:
			ev.Event = &carrierclient.InputEvent_MouseWheel{MouseWheel: &carrierclient.MouseWheel{
				Dx: row.X, Dy: row.Y, Unit: uint32(row.Unit), Modifiers: mods,
			}}
		case c.InputAreaKindZoom:
			ev.Event = &carrierclient.InputEvent_PinchZoom{PinchZoom: &carrierclient.PinchZoom{Factor: row.X}}
		case c.InputAreaKindFocus:
			ev.Event = &carrierclient.InputEvent_Focus{Focus: &carrierclient.Focus{Focused: row.Pressed}}
		default:
			continue
		}
		events = append(events, ev)
	}
	if len(events) > 0 {
		to.Send(events...)
	}
	return left
}

// renderControl draws the switch and the clipboard setting.
func (inst *App) renderControl() {
	// Control can be given up in any state that has it.
	ready, tip := inst.machine.Current() == phaseWatching || inst.status.Control, tipControl
	if !ready {
		tip = tipNoControl
	}
	for range c.HoverText(tip).KeepIter() {
		for range c.EnabledUi(ready).KeepIter() {
			changed := c.Checkbox(inst.ids.PrepareStr("control"), inst.control, "Control").SendRespVal(&inst.control).HasChanged()
			switch {
			case changed && inst.session != nil:
				inst.session.watcher.SetControl(inst.control)
			case inst.control != inst.status.Control:
				// It ended without a click here.
				inst.control = inst.status.Control
				c.CurrentApplicationState.StateManager.OverrideDatabindingBPtr(&inst.control)
			}
		}
	}
	c.Label("Clipboard").Selectable(false).Send()
	current := inst.clipboardSetting()
	for range c.HoverText(tipClipboard).KeepIter() {
		for range c.ComboBox(inst.ids.PrepareStr("clipboard"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(current.String()).Keep()).KeepIter() {
			for _, v := range allClipboards {
				if c.Button(inst.ids.PrepareSeq(uint64(v)), c.Atoms().Text(v.String()).Keep()).Selected(v == current).
					SendResp().HasPrimaryClicked() && v != current {
					inst.setClipboard(v)
				}
			}
		}
	}
}
