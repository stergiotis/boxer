package tally

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timeline/layout"
)

// versionField is the column History adds to the store's answer: whether the
// file's content changed from the snapshot before.
const versionField = "version"

// withVersions says of each row, oldest first as the store lists them,
// whether its content is what the row before had, and turns them round so
// that the newest is on top.
func withVersions(res tableResult) (out tableResult) {
	hash, size, kind := columnIndex(res.headers, "content_hash"), columnIndex(res.headers, "size"), columnIndex(res.headers, "node_kind")
	out.headers = append(slices.Clone(res.headers), versionField)
	out.rows = make([][]string, len(res.rows))
	for i, row := range res.rows {
		word := ""
		switch {
		case i == 0:
			word = "first seen"
		case cell(row, hash) != "" && cell(row, hash) == cell(res.rows[i-1], hash):
			word = "unchanged"
		case cell(row, hash) != cell(res.rows[i-1], hash) || cell(row, kind) != cell(res.rows[i-1], kind) ||
			(cell(row, kind) == "file" && cell(row, size) != cell(res.rows[i-1], size)):
			word = "changed"
		}
		out.rows[len(res.rows)-1-i] = append(slices.Clone(row), word)
	}
	return
}

var historyColumns = []tableColumn{
	{field: "snap", header: "snapshot", hover: "when the snapshot was taken, UTC; click a row to see the file as it was", kind: cellTime, width: widthTime},
	{field: versionField, header: "content", hover: "against the snapshot before", width: 96},
	{field: "size", header: "size", kind: cellBytes, width: 80, from: 330},
	{field: "mtime", header: "modified", hover: "the file's own modification time, UTC", kind: cellTime, width: widthTime, from: 490},
	{field: "expires_at", header: "kept until", hover: "when the snapshot leaves the store, UTC", kind: cellTime, width: widthTime, from: 640},
}

// renderHistory is the selected file, or the folder when none is selected,
// in every complete snapshot of its mount (ADR-0198 §7 history). A click on
// a row shows it as it was then.
func (inst *App) renderHistory(sc *storeConn) {
	w, _ := inst.paneSize("history")
	p := inst.focusPane()
	if p.mount == 0 {
		c.Label(whyNoPlace).Wrap().Send()
		return
	}
	target := p.selected
	if target == "" {
		target = p.st.Dir()
	}
	mount := p.mount
	laneKey := fmt.Sprintf("%x:%s", mount.Value(), target)
	res, done, herr, busy := inst.history.Demand(laneKey, func(ctx context.Context) (tableResult, error) {
		rows, err := runTable(ctx, sc.exec, sc.sql, historySQL(mount, target))
		return withVersions(rows), err
	})
	if busy {
		inst.waiting(&inst.history, "history", "Reading the history of "+target+"…")
		return
	}
	if !done {
		return
	}
	if herr != nil {
		inst.laneFailed(&inst.history, "history", "Reading the history", herr)
		return
	}
	name := target
	if target == "." {
		name = "The whole of " + inst.mountLabel(mount)
	}
	inst.renderSubject(name, "in "+counted(len(res.rows), "snapshot", "snapshots")+" of "+inst.mountLabel(mount))
	if len(res.rows) == 0 {
		c.Label("No snapshot of this mount has it.").Wrap().Send()
		return
	}
	if len(res.rows) > 1 {
		inst.renderHistoryTimeline(laneKey, res)
	}
	t := &inst.historyTable
	t.show(laneKey, res)
	t.columns, t.paneW = historyColumns, w
	// The row of the snapshot on screen is the selected one.
	t.selected = -1
	if shown, ok := inst.paneSnapshot(p); ok {
		t.selected = slices.IndexFunc(res.rows, func(row []string) bool {
			at, parsed := parseSnapText(cell(row, columnIndex(res.headers, "snap")))
			return parsed && at.Equal(shown)
		})
	}
	if clicked := t.render(inst.ids); clicked >= 0 {
		if snap, ok := snapOfRow(res, clicked); ok {
			inst.showVersion(p, target, snap)
		}
	}
}

// showVersion puts the pane on another snapshot of the file it shows. The
// Results pane's place is its row's, so the first pane goes there for it.
func (inst *App) showVersion(p *pane, target string, snap time.Time) {
	if p != &inst.panes[paneIDR] {
		if p == &inst.panes[paneIDB] {
			inst.otherChosen = true
		}
		inst.pinSnapshot(p, snap)
		return
	}
	a := &inst.panes[paneIDA]
	inst.selectMount(a, p.mount)
	inst.pinSnapshot(a, snap)
	inst.travelTo(a, target)
	inst.focus, inst.target = paneIDA, paneIDA
}

// renderHistoryTimeline paints one flag per snapshot that has the path.
func (inst *App) renderHistoryTimeline(key string, res tableResult) {
	if inst.historyTL == nil {
		inst.historyTL = timeline.New(inst.ids, "tally-history-timeline", nil, timeline.Options{NotInteractive: true})
	}
	if inst.historyTLKey != key {
		inst.historyTLKey = key
		anns := make([]*layout.Annotation, 0, len(res.rows))
		lo, hi := time.Time{}, time.Time{}
		sizeCol := columnIndex(res.headers, "size")
		for i := range slices.Backward(res.rows) { // oldest first
			snap, ok := snapOfRow(res, i)
			if !ok {
				continue
			}
			label := minuteText(snap)
			if v, err := strconv.ParseUint(cell(res.rows[i], sizeCol), 10, 64); err == nil {
				label += " · " + humanfmt.Bytes(v)
			}
			anns = append(anns, &layout.Annotation{TMS: snap.UnixMilli(), Number: int32(len(anns) + 1), Label: label})
			if lo.IsZero() || snap.Before(lo) {
				lo = snap
			}
			if hi.IsZero() || snap.After(hi) {
				hi = snap
			}
		}
		inst.historyTL.SetAnnotations(anns)
		if !lo.IsZero() {
			span := max(hi.Sub(lo), 24*time.Hour)
			margin := span / 10
			inst.historyTL.SetRange(lo.Add(-margin), hi.Add(margin))
		}
	}
	inst.historyTL.Render()
}

// snapOfRow parses the `snap` column of a history row.
func snapOfRow(res tableResult, row int) (snap time.Time, ok bool) {
	if row < 0 || row >= len(res.rows) {
		return
	}
	return parseSnapText(cell(res.rows[row], columnIndex(res.headers, "snap")))
}

// parseSnapText reads the formats gloss renders a DateTime64 in.
func parseSnapText(s string) (t time.Time, ok bool) {
	for _, f := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02 15:04:05"} {
		if v, err := time.Parse(f, s); err == nil {
			return v, true
		}
	}
	return
}
