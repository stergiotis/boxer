package tally

import (
	"context"
	"errors"
	"fmt"

	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// problemsSQL lists the entries the walker could not read (ADR-0198 §7).
func problemsSQL(loc location) string {
	return fmt.Sprintf(`SELECT path, node_kind, content, err FROM fs(%d, %d) WHERE err != '' ORDER BY path LIMIT %d`,
		loc.mount.Value(), loc.snap.UnixNano(), problemsRowCap)
}

// problemsRowCap is the most unread entries the tab lists.
const problemsRowCap = 1000

// auditHeaders name auditResult.rows.
var auditHeaders = []string{"path", "check", "detail"}

// auditTableHeight bounds the findings where unreadable entries are listed
// below them.
const auditTableHeight float32 = 160

// auditResult is a verification and its findings as the table shows them,
// which the table holds on to between frames.
type auditResult struct {
	ladingverify.Report
	rows [][]string
}

// audit verifies the snapshot at loc. Off the render thread.
func audit(ctx context.Context, sc *storeConn, loc location) (out auditResult, err error) {
	out.Report, err = ladingverify.Store(ctx, sc.exec, sc.layout, loc.scope(), ladingverify.Options{})
	for _, f := range out.Findings {
		out.rows = append(out.rows, []string{f.Path, f.Check.String(), f.Detail})
	}
	return
}

// auditNote says how a verification came out, and how many of its findings the
// table below leaves out.
func auditNote(rep ladingverify.Report) string {
	read := counted(int(rep.Entries), "entry", "entries") + " and " + counted(int(rep.Blocks), "stored block", "stored blocks")
	if rep.IsClean() {
		return "Verified: " + read + " are as they were written."
	}
	note := "Damaged: " + counted(int(rep.Total()), "finding", "findings") + " over " + read
	if listed := len(rep.Findings); uint64(listed) < rep.Total() {
		note += ", " + grouped(uint64(listed)) + " of them listed"
	}
	return note + "."
}

var auditColumns = []tableColumn{
	{field: "path", header: "file", hover: "click a row to see the file", kind: cellPath, width: 170, share: 1},
	{field: "check", header: "check", hover: "which check does not hold", width: 96},
	{field: "detail", header: "what is wrong", width: 170, share: 1},
}

var problemsColumns = []tableColumn{
	{field: "path", header: "file or folder", hover: "click a row to go there", kind: cellPath, width: 170, share: 1},
	{field: "node_kind", header: "kind", width: 80, from: 520},
	{field: "err", header: "why it was not read", width: 170, share: 1},
}

// renderProblems is the Integrity tab: what the walk that took the snapshot
// could not read, and a check of the stored data the reader runs on purpose,
// because it costs what the snapshot weighs.
func (inst *App) renderProblems(sc *storeConn) {
	w, _ := inst.paneSize("problems")
	p := inst.activePane()
	loc, ok := inst.locationOf(p)
	if !ok {
		c.Label(whyNoPlace).Wrap().Send()
		return
	}
	res, done, perr, busy := inst.problemsLane.Demand(loc.key(), func(ctx context.Context) (tableResult, error) {
		return runTable(ctx, sc.exec, sc.sql, problemsSQL(loc))
	})
	if busy {
		inst.waiting(&inst.problemsLane, "problemsLane", "Reading…")
		return
	}
	if !done {
		return
	}
	if perr != nil {
		inst.laneFailed(&inst.problemsLane, "problemsLane", "Reading what the walk could not read", perr)
		return
	}
	sectionhead.New("Stored data").Tip("Whether what the store holds is what the walk wrote").Send()
	verified := inst.renderAudit(sc, loc)
	if len(verified.rows) > 0 {
		t := &inst.auditTable
		t.show(loc.key(), tableResult{headers: auditHeaders, rows: verified.rows})
		t.columns, t.paneW = auditColumns, w
		// Two tables share the tab: the findings leave room for the entries
		// below them.
		t.maxHeight = 0
		if len(res.rows) > 0 {
			t.maxHeight = auditTableHeight
		}
		if clicked := t.render(inst.ids); clicked >= 0 {
			inst.travelTo(p, verified.Findings[clicked].Path)
			inst.focus = inst.target
		}
	}
	sectionhead.New("Read when the snapshot was taken").Tip("Files and folders the walk was refused; the snapshot has their names and not their content").Send()
	if len(res.rows) == 0 {
		c.Label("Every file and folder could be read.").Wrap().Send()
		return
	}
	note := counted(len(res.rows), "file or folder", "files and folders") + " could not be read."
	if len(res.rows) >= problemsRowCap {
		note = "More than " + grouped(problemsRowCap) + " files and folders could not be read; these are the first."
	}
	c.Label(note).Selectable(false).Wrap().Send()
	t := &inst.problemsTable
	t.show(loc.key(), res)
	t.columns, t.paneW = problemsColumns, w
	if clicked := t.render(inst.ids); clicked >= 0 {
		inst.travelToRow(p, res, clicked)
		inst.focus = inst.target
	}
}

// renderAudit is the check of the stored data: the button that orders it, its
// progress, and how it came out.
func (inst *App) renderAudit(sc *storeConn, loc location) (verified auditResult) {
	if inst.auditArmed != loc.key() {
		c.Label("Check every entry and every stored block against what the walk recorded. It reads the whole snapshot" + inst.weightNote(loc) + ".").Selectable(false).Wrap().Send()
		if c.Button(inst.ids.PrepareStr("audit-go"), c.Atoms().Text("Verify this snapshot").Keep()).SendResp().HasPrimaryClicked() {
			inst.auditArmed = loc.key()
		}
		return
	}
	res, done, err, busy := inst.auditLane.Demand(loc.key(), func(ctx context.Context) (auditResult, error) {
		return audit(ctx, sc, loc)
	})
	switch {
	case busy:
		inst.waiting(&inst.auditLane, "auditLane", "Checking every entry and every stored block…")
	case done && errors.Is(err, bgjob.ErrCancelled):
		// The button is the way back.
		inst.auditArmed = ""
		inst.auditLane.Invalidate()
	case done && err != nil:
		inst.laneFailed(&inst.auditLane, "auditLane", "The check", err)
	case done:
		verified = res
		c.Label(auditNote(res.Report)).Wrap().Send()
	}
	return
}

// weightNote is ", 1.2 GiB" for a snapshot whose size the list says.
func (inst *App) weightNote(loc location) string {
	for _, m := range inst.mountRows {
		if m.id != loc.mount {
			continue
		}
		for _, s := range m.snapshots {
			if s.Snap.Equal(loc.snap) {
				return ", " + humanfmt.Bytes(s.Bytes)
			}
		}
	}
	return ""
}
