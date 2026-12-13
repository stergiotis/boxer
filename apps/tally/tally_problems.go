package tally

import (
	"context"
	"errors"
	"fmt"

	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
)

// problemsSQL lists the entries the walker could not read (ADR-0198 §7).
func problemsSQL(loc location) string {
	return fmt.Sprintf(`SELECT path, node_kind, content, err FROM fs(%d, %d) WHERE err != '' ORDER BY path LIMIT 1000`,
		loc.mount.Value(), loc.snap.UnixNano())
}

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
	read := fmt.Sprintf("%d entries and %d stored blocks", rep.Entries, rep.Blocks)
	if rep.IsClean() {
		return "Verified: " + read + " are as the walk wrote them"
	}
	note := fmt.Sprintf("Damaged: %d finding(s) over %s", rep.Total(), read)
	if listed := uint64(len(rep.Findings)); listed < rep.Total() {
		note += fmt.Sprintf(", %d of them listed", listed)
	}
	return note
}

// renderProblems is the Problems tab: the unreadable entries of the target
// pane's snapshot, and a verification of it the reader runs on purpose,
// because it costs what the snapshot weighs.
func (inst *App) renderProblems(sc *storeConn) {
	p := inst.focusPane()
	loc, ok := inst.locationOf(p)
	if !ok {
		c.Label("Pick a mount on the left.").Send()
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
		inst.laneFailed(&inst.problemsLane, "problemsLane", "Reading the problems", perr)
		return
	}
	var verified auditResult
	for range c.HorizontalTop().KeepIter() {
		c.LabelAtoms(c.Atoms().BeginRichText(fmt.Sprintf("%d unreadable entries in %s", len(res.rows), inst.mountLabel(loc.mount))).Strong().End().Keep()).Selectable(false).Send()
		c.AddSpace(styletokens.GapInline(inst.density) * 3)
		if c.Button(inst.ids.PrepareStr("audit-go"), c.Atoms().Text("Verify this snapshot").Keep()).SendResp().HasPrimaryClicked() {
			inst.auditArmed = loc.key()
		}
		if inst.auditArmed == loc.key() {
			res, adone, aerr, abusy := inst.auditLane.Demand(loc.key(), func(ctx context.Context) (auditResult, error) {
				return audit(ctx, sc, loc)
			})
			switch {
			case abusy:
				bgjobrow.Render(bgjobrow.Input{
					Job:      &inst.auditLane,
					Ids:      inst.ids,
					ScopeKey: "auditLane",
					Cancel:   true,
					Note:     "Checking every entry and every stored block…",
					Inline:   true,
				})
			case adone && errors.Is(aerr, bgjob.ErrCancelled):
				// Arming again is the way back; the button is right here.
				inst.auditArmed = ""
				inst.auditLane.Invalidate()
			case adone && aerr != nil:
				c.Label("The verification failed: " + aerr.Error()).Send()
			case adone:
				verified = res
				c.Label(auditNote(res.Report)).Send()
			}
		}
	}
	if len(verified.rows) > 0 {
		inst.auditTable.resetFor(loc.key())
		inst.auditTable.headers = []string{"path", "check", "detail"}
		inst.auditTable.rows = verified.rows
		inst.auditTable.widths = []float32{420, 110, 570}
		// Two tables share the tab: the findings leave room for the entries
		// below them.
		inst.auditTable.maxHeight = 0
		if len(res.rows) > 0 {
			inst.auditTable.maxHeight = auditTableHeight
		}
		if clicked := inst.auditTable.render(inst.ids); clicked >= 0 {
			inst.travelTo(p, verified.Findings[clicked].Path)
		}
	}
	if len(res.rows) == 0 {
		c.Label("The walk that took this snapshot read every entry.").Send()
		return
	}
	inst.problemsTable.scopeKey = "problems-table"
	inst.problemsTable.resetFor(loc.key())
	inst.problemsTable.headers = res.headers
	inst.problemsTable.rows = res.rows
	inst.problemsTable.widths = []float32{420, 90, 90, 500}
	if clicked := inst.problemsTable.render(inst.ids); clicked >= 0 {
		inst.travelToRow(p, res, clicked)
	}
}
