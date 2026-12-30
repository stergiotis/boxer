package tally

import (
	"context"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// The Compare tab holds the first pane's snapshot against another one. The
// other one is the second pane's place, on screen or not: until somebody
// chooses it, it is the snapshot before the one shown, of the same mount, so
// that the tab opens on what changed last.

// diffRowCap is the most differences the tab lists.
const diffRowCap = 5000

// Changes as the table words them. A file whose content is the same and whose
// modification time is not is told from one that was edited.
const (
	changeAdded    = "added"
	changeRemoved  = "removed"
	changeModified = "modified"
	changeTouched  = "time only"
)

// diffResult is a comparison as the tab shows it.
type diffResult struct {
	tableResult
	tone                              []color.Color
	added, removed, modified, touched int
}

// newDiffResult counts and colours the differences. With content given, the
// differences without regard to times, an entry it does not have differs in
// its time only.
func newDiffResult(res tableResult, content *tableResult) (out diffResult) {
	out.tableResult = res
	change, file := columnIndex(res.headers, "change"), columnIndex(res.headers, "path")
	var differs map[string]struct{}
	if content != nil {
		differs = make(map[string]struct{}, len(content.rows))
		for _, row := range content.rows {
			differs[cell(row, columnIndex(content.headers, "path"))] = struct{}{}
		}
	}
	out.tone = make([]color.Color, len(res.rows))
	for i, row := range res.rows {
		if _, ok := differs[cell(row, file)]; !ok && content != nil && cell(row, change) == changeModified {
			row[change] = changeTouched
		}
		out.tone[i] = color.Transparent
		switch cell(row, change) {
		case changeAdded:
			out.added++
			out.tone[i] = color.Hex(styletokens.SuccessDefault.AsHex())
		case changeRemoved:
			out.removed++
			out.tone[i] = color.Hex(styletokens.ErrorDefault.AsHex())
		case changeModified:
			out.modified++
			out.tone[i] = color.Hex(styletokens.WarningDefault.AsHex())
		case changeTouched:
			out.touched++
		}
	}
	return
}

// summary counts the differences, leaving out the kinds there are none of.
func (d diffResult) summary() string {
	parts := make([]string, 0, 4)
	add := func(n int, word string) {
		if n > 0 {
			parts = append(parts, grouped(uint64(n))+" "+word)
		}
	}
	add(d.added, "added")
	add(d.removed, "removed")
	add(d.modified, "modified")
	add(d.touched, "with only a new time")
	return strings.Join(parts, " · ")
}

// neighbourSnapshot is the snapshot before the one the pane shows, or the one
// after it when that is the oldest.
func (inst *App) neighbourSnapshot(p *pane) (snap time.Time, ok bool) {
	at, has := inst.paneSnapshot(p)
	if !has {
		return
	}
	for _, m := range inst.mountRows {
		if m.id != p.mount {
			continue
		}
		for i, s := range m.snapshots { // newest first
			if !s.Snap.Equal(at) {
				continue
			}
			switch {
			case i+1 < len(m.snapshots):
				return m.snapshots[i+1].Snap, true
			case i > 0:
				return m.snapshots[i-1].Snap, true
			}
		}
	}
	return
}

// followOther keeps the second pane's place on the snapshot before the first
// pane's while nobody has chosen another and the pane is not on screen.
func (inst *App) followOther() {
	if inst.otherChosen || inst.paneBOpen || !inst.mountsSeen {
		return
	}
	a, b := &inst.panes[paneIDA], &inst.panes[paneIDB]
	snap, ok := inst.neighbourSnapshot(a)
	switch {
	case !ok && b.mount == 0:
		return
	case !ok:
		b.mount, b.snap, b.followLatest = 0, time.Time{}, true
	case b.mount == a.mount && !b.followLatest && b.snap.Equal(snap):
		return
	default:
		b.mount, b.snap, b.followLatest = a.mount, snap, false
	}
	b.selected = ""
	if inst.focus == paneIDB {
		inst.focus = paneIDA
	}
}

// compareOrder says which of the two places is the older side: of one mount
// the earlier snapshot, of two mounts the first pane's.
func compareOrder(a, b location) (older, newer location) {
	if a.mount == b.mount && b.snap.Before(a.snap) {
		return b, a
	}
	return a, b
}

const previousSnapshot = "Previous snapshot"

// renderOther is the row that says what the first pane is compared with, and
// changes it.
func (inst *App) renderOther() {
	a, b := &inst.panes[paneIDA], &inst.panes[paneIDB]
	shownA, _ := inst.paneSnapshot(a)
	for range c.HorizontalWrapped().KeepIter() {
		c.Label("Compare with").Selectable(false).Send()
		current := "a mount"
		if b.mount != 0 {
			current = inst.mountLabel(b.mount)
		}
		for range c.ComboBox(inst.ids.PrepareStr("other-mount"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(current).Keep()).KeepIter() {
			for range c.IdScope(inst.ids.PrepareStr("other-mounts")) {
				for _, m := range inst.mountRows {
					if len(m.snapshots) == 0 || (m.id == a.mount && len(m.snapshots) < 2) {
						continue
					}
					if c.Button(inst.ids.PrepareStr(hexID(m.id)), c.Atoms().Text(m.label()).Keep()).Selected(m.id == b.mount).SendResp().HasPrimaryClicked() && m.id != b.mount {
						inst.chooseOther(m)
					}
				}
			}
		}
		if b.mount == 0 {
			continue
		}
		inst.renderOtherSnapshot(a, b, shownA)
	}
}

func (inst *App) renderOtherSnapshot(a, b *pane, shownA time.Time) {
	shownB, _ := inst.paneSnapshot(b)
	for range c.ComboBox(inst.ids.PrepareStr("other-snap"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(snapLabel(shownB)+" UTC").Keep()).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("other-snaps")) {
			if _, ok := inst.neighbourSnapshot(a); ok && !inst.paneBOpen {
				if c.Button(inst.ids.PrepareStr("previous"), c.Atoms().Text(previousSnapshot).Keep()).Selected(!inst.otherChosen).
					HoverText("Always the snapshot before the one the files are shown of").SendResp().HasPrimaryClicked() {
					inst.otherChosen = false
				}
			}
			for _, m := range inst.mountRows {
				if m.id != b.mount {
					continue
				}
				for _, s := range m.snapshots {
					if m.id == a.mount && s.Snap.Equal(shownA) {
						continue // the first pane's own
					}
					if c.Button(inst.ids.PrepareHighEntropy(uint64(s.Snap.UnixNano())), c.Atoms().Text(snapLabel(s.Snap)).Keep()).
						Selected(s.Snap.Equal(shownB)).SendResp().HasPrimaryClicked() {
						inst.otherChosen = true
						inst.pinSnapshot(b, s.Snap)
						b.selected = ""
					}
				}
			}
		}
	}
}

// chooseOther compares with another mount: its newest snapshot, or of the
// first pane's own mount the one before the pane's.
func (inst *App) chooseOther(m mountRow) {
	a, b := &inst.panes[paneIDA], &inst.panes[paneIDB]
	inst.otherChosen = true
	inst.selectMount(b, m.id)
	if m.id == a.mount {
		if snap, ok := inst.neighbourSnapshot(a); ok {
			inst.pinSnapshot(b, snap)
		}
	}
}

var compareColumns = []tableColumn{
	{field: "change", header: "change", hover: "added and removed are said of the newer side", width: 88},
	{field: "path", header: "file", hover: "click a row to see the file", kind: cellPath, width: 170, share: 1},
	{field: "size_before", header: "size before", kind: cellBytes, width: 120, from: 560},
	{field: "size_after", header: "size after", kind: cellBytes, width: 112, from: 440},
	{field: "mtime_before", header: "modified before", hover: "the older side's modification time, UTC", kind: cellTime, width: widthTime, from: 940},
	{field: "mtime_after", header: "modified after", hover: "the newer side's modification time, UTC", kind: cellTime, width: widthTime, from: 760},
}

// renderCompare lists what differs between the first pane's snapshot and the
// other one (ADR-0198 §7 diff). A row shows its file on the side that has it,
// the newer one first.
func (inst *App) renderCompare(sc *storeConn) {
	w, _ := inst.paneSize("compare")
	a, b := &inst.panes[paneIDA], &inst.panes[paneIDB]
	locA, okA := inst.locationOf(a)
	if !okA {
		c.Label(whyNoPlace).Wrap().Send()
		return
	}
	inst.renderOther()
	locB, okB := inst.locationOf(b)
	if !okB {
		c.Label(inst.mountLabel(a.mount) + " has one snapshot, so there is none before it to compare with. Choose another mount above, or come back after the next snapshot.").Wrap().Send()
		return
	}
	if normalizeLocation(locA) == normalizeLocation(locB) {
		c.Label("Both sides are the same snapshot. Choose another one above.").Wrap().Send()
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		inst.renderCompareScope(a)
		for range c.HoverText("Also list files and folders whose modification time is all that differs").KeepIter() {
			c.Checkbox(inst.ids.PrepareStr("compare-times"), inst.compareTimes, "Also time only").SendRespVal(&inst.compareTimes)
		}
	}
	older, newer := compareOrder(locA, locB)
	under, times := inst.compareUnder, inst.compareTimes
	laneKey := newer.key() + "|" + older.key() + "|" + strconv.FormatBool(times) + "|" + under
	res, done, derr, busy := inst.diff.Demand(laneKey, func(ctx context.Context) (out diffResult, err error) {
		rows, err := runTable(ctx, sc.exec, sc.sql, diffSQL(newer, older, under, false))
		if err != nil || !times {
			return newDiffResult(rows, nil), err
		}
		all, err := runTable(ctx, sc.exec, sc.sql, diffSQL(newer, older, under, true))
		return newDiffResult(all, &rows), err
	})
	if busy {
		inst.waiting(&inst.diff, "diff", "Comparing…")
		return
	}
	if !done {
		return
	}
	if derr != nil {
		inst.laneFailed(&inst.diff, "diff", "Comparing", derr)
		return
	}
	from, to := snapLabel(older.snap), snapLabel(newer.snap)
	if older.mount != newer.mount {
		from, to = inst.mountLabel(older.mount)+" of "+from, inst.mountLabel(newer.mount)+" of "+to
	}
	if len(res.rows) == 0 {
		what := "Nothing but times differs from "
		if times {
			what = "Nothing differs from "
		}
		c.Label(what + from + " to " + to + " UTC" + underNote(under) + ".").Wrap().Send()
		return
	}
	note := "From " + from + " to " + to + " UTC" + underNote(under) + ": " + res.summary()
	if len(res.rows) >= diffRowCap {
		note += " · only the first " + grouped(diffRowCap) + " are listed; compare one folder to see the rest"
	}
	c.Label(note).Selectable(false).Wrap().Send()
	t := &inst.diffTable
	t.show(laneKey, res.tableResult)
	t.tone, t.toned, t.columns, t.paneW = res.tone, "change", compareColumns, w
	if clicked := t.render(inst.ids); clicked >= 0 {
		row := res.rows[clicked]
		has := newer
		if cell(row, columnIndex(res.headers, "change")) == changeRemoved {
			has = older
		}
		id := paneIDB
		if has == locA {
			id = paneIDA
		}
		inst.travelTo(&inst.panes[id], cell(row, columnIndex(res.headers, "path")))
		inst.focus = id
	}
}

// renderCompareScope narrows the comparison to the folder the files stand in
// when it is switched on; it stays that folder while a row opens another.
func (inst *App) renderCompareScope(a *pane) {
	dir := inst.compareUnder
	on := dir != "."
	if !on {
		dir = a.st.Dir()
	}
	label, tip, why := "Only one folder", "Leave out what differs elsewhere", ""
	if dir == "." {
		why = "Go to a folder in Files first"
		tip = why
	} else {
		label = "Only " + dir + "/"
	}
	box := on
	clicked := false
	draw := func() {
		for range c.HoverText(tip).KeepIter() {
			clicked = c.Checkbox(inst.ids.PrepareStr("compare-folder"), on, label).SendRespVal(&box).HasPrimaryClicked()
		}
	}
	if why != "" {
		for range c.EnabledUi(false).KeepIter() {
			draw()
		}
		return
	}
	draw()
	switch {
	case !clicked:
	case on:
		inst.compareUnder = "."
	default:
		inst.compareUnder = path.Clean(dir)
	}
}

// underNote is " under dir/", or nothing for the whole snapshot.
func underNote(dir string) string {
	if dir == "" || dir == "." {
		return ""
	}
	return " under " + dir + "/"
}
