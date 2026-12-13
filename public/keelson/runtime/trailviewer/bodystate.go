package trailviewer

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/trail/trailviews"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/audit"
)

// Why a message row has no text (ADR-0350 §SD9, proposed). The timeline's
// headline reads "text not kept" whenever the content is empty, which is
// also how a row reads whose text was kept and then ditched. The message's
// size, its call's retention verdict and the trail's ditch events tell the
// two apart.

// kindLlmMessage is the timeline's kind label of a model message.
const kindLlmMessage = "llmMessage"

// The retention verdicts a model-call row carries, as the llm service
// writes them (ADR-0264 §SD4).
const (
	callRetentionNotAsked = "not-asked"
	callRetentionKept     = "kept"
	callRetentionNotKept  = "not-kept"
)

// attrDitchApp is the attribute a ditch event names its app filter under;
// an event without it emptied every app's messages.
const attrDitchApp = "app"

// BodyStateE is why a message row has no text.
type BodyStateE uint8

const (
	// BodyUnknown is a row whose call was not found, or whose call states
	// no verdict this build knows.
	BodyUnknown BodyStateE = iota
	// BodyNone is a message that had no text, as one that only calls tools.
	BodyNone
	// BodyNotKept is text that never reached the trail.
	BodyNotKept
	// BodyDitched is text that was kept and removed by a ditch the trail
	// records.
	BodyDitched
	// BodyGone is text that was kept and is no longer there, with no ditch
	// event to say when.
	BodyGone
)

var bodyStateNames = [...]string{"unknown", "no-text", "not-kept", "ditched", "gone"}

func (inst BodyStateE) String() (s string) {
	if int(inst) < len(bodyStateNames) {
		return bodyStateNames[inst]
	}
	return "unknown"
}

// BodyState is why one message row has no text.
type BodyState struct {
	State BodyStateE
	Bytes uint64
	// Retention is the call's verdict as its row spells it, empty when the
	// call was not found.
	Retention string
	// DitchId and DitchTs are the event that removed the text, for
	// BodyDitched.
	DitchId  uint64
	DitchTs  time.Time
	Lookback time.Duration
}

// Line is the state in words; format renders the ditch's time.
func (inst *BodyState) Line(format func(time.Time) string) (s string) {
	size := strconv.FormatUint(inst.Bytes, 10) + " bytes"
	switch inst.State {
	case BodyNone:
		s = "The message had no text."
	case BodyNotKept:
		s = "Text not kept (" + size + "): "
		if inst.Retention == callRetentionNotAsked {
			s += "the call did not ask for its text to be kept."
		} else {
			s += "the call asked for it, and the host did not keep it."
		}
	case BodyDitched:
		s = "Text ditched (" + size + "): it was kept, and removed on " + format(inst.DitchTs) + " (event id " + strconv.FormatUint(inst.DitchId, 10) + ")."
	case BodyGone:
		s = fmt.Sprintf("Text gone (%s): it was kept and is no longer on the row. The trail records no ditch within %s after it.", size, inst.Lookback)
	default:
		s = "No text on the row (" + size + "). Whether it was kept is not known: "
		if inst.Retention == "" {
			s += "its model call was not found."
		} else {
			s += "its model call's retention reads " + strconv.Quote(inst.Retention) + "."
		}
	}
	return
}

// messageBytes, callRetention and ditchEvent are the rows of the state's
// three reads.
type messageBytes struct {
	Bytes uint64 `ch:"bytes"`
}

type callRetention struct {
	Retention string `ch:"retention"`
}

type ditchEvent struct {
	Id   uint64 `ch:"id"`
	TsNs int64  `ch:"ts_ns"`
}

// messageBytesSQL reads the size of r's content.
func (inst *marts) messageBytesSQL(r *Row) (sql string) {
	mm := trailviews.ViewModelMessages
	return "SELECT " + inst.selectList(mm, []string{"bytes"}) + " FROM " + inst.table(mm) +
		" WHERE " + inst.col(mm, "ts") + " = " + sqlTime(time.Unix(0, r.TsNs)) +
		" AND " + inst.col(mm, "id") + " = " + strconv.FormatUint(r.Id, 10) + " LIMIT 1"
}

// callRetentionSQL reads the retention verdict of the call r belongs to,
// within the look-back either side of it.
func (inst *marts) callRetentionSQL(r *Row, look time.Duration) (sql string) {
	mc := trailviews.ViewModelCalls
	ts, at := inst.col(mc, "ts"), time.Unix(0, r.TsNs)
	return "SELECT " + inst.selectList(mc, []string{"retention"}) + " FROM " + inst.table(mc) +
		" WHERE " + inst.col(mc, "call-id") + " = " + sqlString(r.ParentRef) +
		" AND " + ts + " >= " + sqlTime(at.Add(-look)) + " AND " + ts + " <= " + sqlTime(at.Add(look)) + " LIMIT 1"
}

// ditchSQL reads the first ditch after r that covers its app and
// succeeded, within the look-back after it.
func (inst *marts) ditchSQL(r *Row, look time.Duration) (sql string) {
	ae := trailviews.ViewAuditEvents
	ts, id, at := inst.col(ae, "ts"), inst.col(ae, "id"), time.Unix(0, r.TsNs)
	keys := inst.col(ae, "attr-keys")
	return "SELECT toUnixTimestamp64Nano(" + ts + ") AS ts_ns, " + inst.selectList(ae, []string{"id"}) + " FROM " + inst.table(ae) +
		" WHERE " + inst.col(ae, "domain") + " = " + sqlString(audit.TrailDomain) + " AND " + inst.col(ae, "action") + " = " + sqlString(audit.ActionAuditDitch) +
		" AND " + inst.col(ae, "outcome") + " = " + sqlString(audit.OutcomeOk) +
		" AND " + ts + " > " + sqlTime(at) + " AND " + ts + " <= " + sqlTime(at.Add(look)) +
		" AND (NOT has(" + keys + ", " + sqlString(attrDitchApp) + ") OR " +
		trailviews.FuncAttr + "(" + keys + ", " + inst.col(ae, "attr-values") + ", " + sqlString(attrDitchApp) + ") = " + sqlString(r.App) + ")" +
		" ORDER BY " + ts + ", " + id + " LIMIT 1"
}

// bodyOf says why r has no text; nil for a row that has some or is no
// message.
func (inst *probe) bodyOf(ctx context.Context, r *Row, look time.Duration) (b *BodyState, err error) {
	if r.Kind != kindLlmMessage || r.Text != "" {
		return
	}
	sizes, err := queryRows[messageBytes](ctx, inst, inst.marts.messageBytesSQL(r))
	if err != nil {
		return
	}
	st := BodyState{Lookback: look}
	if len(sizes) > 0 {
		st.Bytes = sizes[0].Bytes
		if st.Bytes == 0 {
			st.State = BodyNone
			return &st, nil
		}
	}
	calls, err := queryRows[callRetention](ctx, inst, inst.marts.callRetentionSQL(r, look))
	if err != nil {
		return
	}
	if len(calls) > 0 {
		st.Retention = calls[0].Retention
	}
	switch st.Retention {
	case callRetentionNotAsked, callRetentionNotKept:
		st.State = BodyNotKept
	case callRetentionKept:
		var ditches []ditchEvent
		if ditches, err = queryRows[ditchEvent](ctx, inst, inst.marts.ditchSQL(r, look)); err != nil {
			return
		}
		st.State = BodyGone
		if len(ditches) > 0 {
			st.State, st.DitchId, st.DitchTs = BodyDitched, ditches[0].Id, time.Unix(0, ditches[0].TsNs).UTC()
		}
	}
	return &st, nil
}
