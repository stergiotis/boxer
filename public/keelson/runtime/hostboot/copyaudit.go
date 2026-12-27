package hostboot

import (
	"context"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// copyAuditOf records on rec the copies the clipboard broker makes from
// closed runs, whose journals take no entry (ADR-0317, update of
// 2026-12-27). The row is written ahead of the copy: where it does not land,
// BOXER_TRAIL_REQUIRED decides whether the copy is made, as it does for a
// model call.
func copyAuditOf(rec *trail.Recorder) (audit clipboardbroker.CopyAuditFunc) {
	return func(ctx context.Context, cr clipboardbroker.CopyRecord) (err error) {
		c := trail.Context{Origin: rec.OriginOf(cr.From, cr.FromInstance)}
		_, err = rec.EventWriteAhead(ctx, cr.At.UTC(), c, copyRow(cr))
		return
	}
}

// copyRow is a copy's audit event: the run and the window it came from, and
// the broker's record. The handle is left out, as it is from
// keelson('clipboard_copies'): it resolves to the text.
func copyRow(cr clipboardbroker.CopyRecord) (row trail.AuditEvent) {
	row = trail.AuditEvent{Domain: "clipboard", Action: "copy", Outcome: trail.OutcomeOk, Retention: trail.RetentionTrail,
		RefTypes: []string{"run", "window"}, RefValues: []string{strconv.FormatUint(cr.ClosedRun, 10), strconv.FormatUint(cr.FromInstance, 10)},
		AttrKeys: []string{"verdict", "digest", "level", "tier", "source", "bytes", "recorded"},
		AttrValues: []string{cr.Verdict(), trail.Bounded(cr.Digest), agentrun.LevelE(cr.Level).String(), agentrun.TierE(cr.Tier).String(),
			trail.Bounded(cr.Source), strconv.Itoa(cr.Bytes), strconv.FormatBool(cr.Recorded)}}
	if cr.Refused {
		row.Outcome = trail.OutcomeDenied
		row.AttrKeys, row.AttrValues = append(row.AttrKeys, "reason"), append(row.AttrValues, trail.Bounded(cr.Reason))
	}
	return
}
