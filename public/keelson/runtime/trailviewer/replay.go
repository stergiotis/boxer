package trailviewer

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
)

// Replay steps the selection through the rows the table holds, in time
// order (ADR-0350 §SD13). The band's own transport is hidden: its steps
// are buckets, and a bucket of three rows would play as one. Each row
// visited lands through select_row, so the band's playhead follows and the
// trail logs the replay as the person's. No read is made for it: the rows
// the table holds are the rows replay visits.
type replay struct {
	playing bool
	// next is when playback moves on to the row after the selected one.
	next time.Time
}

// bandMiss is a place on the band the person went to where the table holds no
// row. The time row says so until a moment later, or until another row is
// selected.
type bandMiss struct {
	at, until time.Time
	selected  uint64
}

const bandMissFor = 4 * time.Second

// replayDwell is how long playback shows each row.
const replayDwell = 1500 * time.Millisecond

// replayKeys are the keys the replay row answers while it has focus: Space
// plays and pauses, Left and Right step.
var replayKeys = keycodes.MaskOf(keycodes.Space, keycodes.ArrowLeft, keycodes.ArrowRight)

// neighbourRow is the held row after (dir > 0) or before (dir < 0) the
// selected one in time order; without a selection, or with one the table
// does not hold, the oldest held row (dir > 0) or the newest (dir < 0).
// rows are newest first, so later in time is earlier in the slice.
func neighbourRow(rows []Row, selected uint64, has bool, dir int) (id uint64, ok bool) {
	n := len(rows)
	if n == 0 || dir == 0 {
		return
	}
	at := -1
	if has {
		for i := range rows {
			if rows[i].Id == selected {
				at = i
				break
			}
		}
	}
	switch {
	case at < 0 && dir > 0:
		at = n
	case at < 0:
		at = -1
	}
	at -= dir
	if at < 0 || at >= n {
		return
	}
	return rows[at].Id, true
}

// rowPlace is the selected row's place among the held rows in time order,
// one-based, and how many there are; zero when it is not held.
func rowPlace(rows []Row, selected uint64, has bool) (place, of int) {
	of = len(rows)
	if !has {
		return
	}
	for i := range rows {
		if rows[i].Id == selected {
			return of - i, of
		}
	}
	return
}

// stepRow selects the row after or before the selected one, in time.
func (inst *App) stepRow(dir int) {
	if id, ok := neighbourRow(inst.cache.rows, inst.selectionId(), inst.hasSelected, dir); ok {
		inst.selectGesture(id)
	}
}

// toggleReplay starts or stops playback. Starting with no row selected, or
// at the newest row, begins at the oldest; starting elsewhere shows the
// selected row for one dwell and moves on.
func (inst *App) toggleReplay(now time.Time) {
	if inst.replay.playing {
		inst.replay.playing = false
		return
	}
	if len(inst.cache.rows) == 0 {
		return
	}
	if _, ok := neighbourRow(inst.cache.rows, inst.selectionId(), inst.hasSelected, 1); !ok || !inst.hasSelected {
		inst.selectGesture(inst.cache.rows[len(inst.cache.rows)-1].Id)
	}
	inst.replay.playing, inst.replay.next = true, now.Add(replayDwell)
}

// tickReplay moves playback on when its dwell is over, and stops it at the
// newest row. A selected row a refill no longer holds is no selection, so
// replay goes on from the oldest held row.
func (inst *App) tickReplay(now time.Time) {
	if !inst.replay.playing || now.Before(inst.replay.next) {
		return
	}
	id, ok := neighbourRow(inst.cache.rows, inst.selectionId(), inst.hasSelected, 1)
	if !ok || !inst.hasSelected {
		inst.replay.playing = false
		return
	}
	inst.selectGesture(id)
	inst.replay.next = now.Add(replayDwell)
}

const (
	labelPrevRow = icons.PhCaretLeft + " Prev row"
	labelNextRow = "Next row " + icons.PhCaretRight
	labelPlay    = icons.PhPlay + " Play"
	labelPause   = icons.PhPause + " Pause"
)

// renderReplay is the replay's part of the time row: Prev row, Play or Pause,
// Next row and the selected row's place among the held rows. Its keys land
// while the buttons have focus, which Play gives them.
func (inst *App) renderReplay(now time.Time) {
	prev, play, next := inst.replayControls()
	kf := c.Frame(inst.ids.PrepareStr("replay-keys")).CaptureKeys(uint64(replayKeys))
	frameID := kf.Id()
	for range kf.KeepIter() {
		if cmdwidget.Button(inst.ids.PrepareStr("replay-prev"), prev.label).Kind(c.ButtonKindGhost).Tip(prev.tip).Why(prev.why).SendResp() {
			inst.stepRow(-1)
		}
		if cmdwidget.Button(inst.ids.PrepareStr("replay-play"), play.label).Kind(c.ButtonKindGhost).Tip(play.tip).Why(play.why).SendResp() {
			inst.toggleReplay(now)
			c.RequestFocus(frameID)
		}
		if cmdwidget.Button(inst.ids.PrepareStr("replay-next"), next.label).Kind(c.ButtonKindGhost).Tip(next.tip).Why(next.why).SendResp() {
			inst.stepRow(1)
		}
		place, of := rowPlace(inst.cache.rows, inst.selectionId(), inst.hasSelected)
		text, tip := fmt.Sprintf("none of %d", of), "The selected row's place among the rows the table holds, oldest first"
		if place > 0 {
			text = fmt.Sprintf("row %d of %d", place, of)
		}
		if m := &inst.bandMiss; now.Before(m.until) && m.selected == inst.selectionId() {
			text = "none held at " + inst.picker.format(m.at, "15:04")
			tip = "The table holds no row at " + inst.picker.format(m.at, "2006-01-02 15:04 MST") + ". The band also counts the rows around the window."
		}
		for range c.HoverText(tip).KeepIter() {
			c.Label(text).Send()
		}
	}
	for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(frameID)) {
		switch k.Code {
		case keycodes.Space:
			inst.toggleReplay(now)
		case keycodes.ArrowLeft:
			inst.stepRow(-1)
		case keycodes.ArrowRight:
			inst.stepRow(1)
		}
	}
}
