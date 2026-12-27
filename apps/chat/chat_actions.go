package chat

// What the person can do with a message (ADR-0265 §SD4): copy it, send a
// failed turn again, answer the last turn again, take the last turn back
// to edit it, and open a code block's SQL — or a failed call's record — in
// play. Copy and open go over the bus off the render thread; their outcome
// is the status line, so a failure says what it was rather than vanishing.

import (
	"context"
	"time"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/playground"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail/trailviews"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// noteFor is how long a status line that reports an outcome stays. A
// failure is a record on the problem board instead (chat_problems.go),
// which stays until dismissed.
const noteFor = 6 * time.Second

// status is the line above the composer: what the last action did.
type status struct {
	text string
	at   time.Time
}

// setNote shows text, an outcome, on the status line.
func (inst *App) setNote(text string) {
	inst.note = status{text: text, at: time.Now()}
}

// noteShown is the status line as of now, "" once it has aged out.
func (inst *App) noteShown() (s status, ok bool) {
	s = inst.note
	if s.text == "" || time.Since(s.at) > noteFor {
		return status{}, false
	}
	return s, true
}

// canAct says a turn can start: a model to ask, none in flight.
func (inst *App) canAct() bool { return inst.cli != nil && inst.pending == nil }

// busyNote is the status line for an action asked for while a turn runs.
func (inst *App) busyNote() {
	inst.report(sourceTurn, "turn_running", "A turn is running: wait for its answer, or Cancel it.", nil)
}

// setDraft puts text in the composer. A draft already there is kept below
// it, so taking a turn back never loses what was being written.
func (inst *App) setDraft(text string) {
	if inst.draft != "" && inst.draft != text {
		text += "\n\n" + inst.draft
	}
	inst.draft = text
	c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&inst.draft)
}

// retry sends the last turn again when it failed.
func (inst *App) retry() {
	if !inst.canAct() {
		inst.busyNote()
		return
	}
	sent := inst.conv.lastSent()
	if text, ok := inst.conv.dropFailed(); ok && !inst.resend(text, sent) {
		inst.setDraft(text)
	}
}

// retryLast starts the last turn again when it failed: the person's message
// is sent again, and a turn finished work had started is asked again. What
// that work came to is in the history still, since a failed turn takes only
// its own entries out.
func (inst *App) retryLast() {
	i := inst.conv.lastUser()
	if i < 0 || !inst.conv.entries[i].woken {
		inst.retry()
		return
	}
	if !inst.canAct() {
		inst.busyNote()
		return
	}
	if inst.coord == nil || !inst.conv.entries[i].failed || inst.conv.stranded || inst.conv.ended != "" || inst.deleting == inst.conv.id {
		return
	}
	req := inst.conv.requestWake()
	if !inst.launchTurn(req, inst.coord) {
		return
	}
	line, _ := inst.conv.dropFailed()
	inst.conv.beginWake(line, time.Now().UnixMilli())
	inst.pending = &pendingTurn{req: req, started: time.Now(), woken: true}
}

// regenerate answers the last turn again: the turn is taken back and its
// message sent anew, from the same parent.
func (inst *App) regenerate() {
	if !inst.canAct() {
		inst.busyNote()
		return
	}
	sent := inst.conv.lastSent()
	text, _, ok := inst.conv.rewind()
	if !ok {
		inst.rewindRefused()
		return
	}
	if !inst.resend(text, sent) {
		inst.setDraft(text)
	}
}

// rewindRefused says why a turn that could be taken back was not: the
// journal refused to drop it, so the model would still see what the
// transcript no longer shows.
func (inst *App) rewindRefused() {
	if inst.conv.canRewind() {
		inst.report(sourceTurn, "rewind_refused", "The turn was not taken back: the journal refused to drop it.", nil)
	}
}

// edit takes the last turn back and puts its message in the composer; the
// next send is marked edited. An answered turn can be put back with
// Cancel edit until then.
func (inst *App) edit() {
	if !inst.canAct() {
		inst.busyNote()
		return
	}
	// The message comes back with its images chosen again.
	sent := inst.conv.lastSent()
	if text, ok := inst.conv.dropFailed(); ok {
		inst.setDraft(text)
		inst.chooseSent(sent)
		inst.editedNext = true
		return
	}
	text, undo, ok := inst.conv.rewind()
	if !ok {
		inst.rewindRefused()
		return
	}
	inst.setDraft(text)
	inst.chooseSent(sent)
	inst.editing, inst.editedNext = undo, true
}

// cancelEdit puts back the turn edit took, and clears the composer.
func (inst *App) cancelEdit() {
	if inst.conv.restore(inst.editing) {
		inst.draft, inst.sendNames = "", nil
		c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&inst.draft)
	}
	inst.editing, inst.editedNext = nil, false
}

// copyText puts text on the clipboard; what names it on the status line.
func (inst *App) copyText(what string, text string) {
	inst.copyCited(what, text, text)
}

// copyCited copies what the person reads — references marked with their
// verdicts and the citations under them, which the raw text lacks — and
// holds the copy on the raw text's references (ADR-0340 §SD6), whose marks
// the guard would not recognise.
func (inst *App) copyCited(what string, raw string, text string) {
	bus, coord := inst.bus, inst.coord
	if inst.heldByCitations("copy "+what, raw) {
		return
	}
	// What a chat copies is model-touched unless it is the conversation's
	// own id: the run's label with the model's integrity, so the broker
	// can apply the clipboard policy and the journal records the copy
	// (ADR-0317 §SD1, §SD3).
	label := agentrun.Label{Level: agentrun.LevelOwnModel}
	if what == "the conversation's id" {
		label = agentrun.Label{Level: agentrun.LevelSystem}
	}
	if coord != nil {
		if w := coord.journalNow(); w != nil {
			label = label.Join(w.Run().Label)
		}
	}
	inst.runAction("chat-copy", "copy "+what, func(ctx context.Context) (note string, err error) {
		payload := clipboardbroker.Payload{Text: text, Label: label, Source: string(ManifestId) + ":" + what}
		// Journaled before it is made (ADR-0308 §SD2): the record names
		// the copy by its source and label; the broker's handle, when it
		// gives one, is in the broker's own record. A closed run takes no
		// entry; the broker records its copies on the audit trail.
		if coord != nil {
			if payload.ClosedRun, err = coord.copyEntry(ctx, clipboardbroker.CopyRecord{Digest: agentrun.ContentDigest(text), Label: label, Level: uint8(label.Level), Tier: uint8(label.Tier), Source: payload.Source}); err != nil {
				err = eb.Build().Str("what", what).Errorf("copy: %w", err)
				return
			}
		}
		rec, err := clipboardbroker.Write(ctx, bus, payload)
		if err != nil {
			err = eb.Build().Str("what", what).Errorf("copy: %w", err)
			return
		}
		note = "copied " + what
		if rec.Handle != "" {
			note += " by reference (" + rec.Handle + "): paste it inside boxer"
		}
		return note, nil
	}, nil)
}

// openSqlInPlay opens a play window with sql in its editor, not run: the
// SQL is the model's, and the person runs it.
func (inst *App) openSqlInPlay(sql string) {
	inst.openPlay("the SQL", playground.Launch{Sql: sql})
}

// openCallInPlay opens play on a failed call's row in the host's call
// record.
func (inst *App) openCallInPlay(callId string) {
	inst.openPlay("the call record", playground.Launch{Sql: callRecordSql(callId), AutoRun: true, Endpoint: playground.EndpointIntrospection})
}

// callRecordSql reads one call's row.
func callRecordSql(callId string) (sql string) {
	return "SELECT *\nFROM keelson('llm_calls')\nWHERE call_id = " + marshalling.EscapeString(callId)
}

// openTrailInPlay opens play on the conversation's rows of the audit
// trail's timeline, run: what the host recorded this chat doing.
func (inst *App) openTrailInPlay(convId string) {
	inst.openPlay("the conversation's trail", playground.Launch{Sql: trailSql(convId), AutoRun: true, Endpoint: playground.EndpointDefault})
}

// trailSql reads one conversation's rows of the trail timeline, oldest
// first; a call's messages share its timestamp and seq is their ordinal.
func trailSql(convId string) (sql string) {
	return "-- What this conversation did, from the host's audit trail: one row per\n" +
		"-- event of any kind. `opaque:text` holds the longer text where the kind\n" +
		"-- has one; `opaque:*` lists every column.\n" +
		"SELECT `timestamp:ts`, `opaque:kind`, `opaque:status`, `opaque:headline`, `opaque:app`, `opaque:turn`, `opaque:ref`\n" +
		"FROM " + factsschema.DatabaseName + "." + trailviews.ViewTimeline + "\n" +
		"WHERE `opaque:conversation` = " + marshalling.EscapeString(convId) + "\n" +
		"ORDER BY `timestamp:ts`, `opaque:seq`"
}

func (inst *App) openPlay(what string, l playground.Launch) {
	bus := inst.bus
	inst.runAction("chat-open-play", "open "+what+" in play", func(ctx context.Context) (note string, err error) {
		if err = requestPlay(ctx, bus, l); err != nil {
			return
		}
		return "opened " + what + " in play", nil
	}, nil)
}

// requestPlay asks the host for a play window on l and waits for its reply.
// It blocks on the bus: call it off the frame.
func requestPlay(ctx context.Context, bus app.BusI, l playground.Launch) (err error) {
	if _, err = playground.Open(ctx, bus, l); err != nil {
		err = eh.Errorf("open play: %w", err)
	}
	return
}

// requestPlayOnDatasets is a play window that runs sql on the host's
// introspection endpoint over the ad-hoc datasets scoped, shown under names
// (ADR-0240): the Analytics handover's shape. This file is the one that
// names the playground's launch config.
func requestPlayOnDatasets(ctx context.Context, bus app.BusI, sql string, scoped []string, names []string) (err error) {
	return requestPlay(ctx, bus, playground.Launch{Sql: sql, AutoRun: true, Endpoint: playground.EndpointIntrospection,
		Datasets: scoped, DatasetNames: names})
}

// runAction runs one copy, open or delete off the render thread;
// drainAction lands its outcome on the status line, and runs after, when
// given, once the action landed well. It reports whether the action
// started: a refused one installs nothing.
func (inst *App) runAction(kind string, title string, f func(ctx context.Context) (string, error), after func()) (started bool) {
	if inst.bus == nil {
		inst.report(sourceAction, actionCode(kind), "Could not "+title+": this host gives the app no bus.", nil)
		return false
	}
	ok := inst.action.Start(inst.tasks, bgjob.Spec{Kind: kind, Title: title}, func(ctx context.Context) (note *string, err error) {
		n, err := f(ctx)
		if err != nil {
			return
		}
		note = &n
		return
	})
	if !ok {
		inst.report(sourceAction, "action_busy", "Could not "+title+": the previous copy or open is still running.", nil)
		return false
	}
	inst.afterAction, inst.actionKind, inst.actionTitle = after, kind, title
	return true
}

func (inst *App) drainAction() {
	if note, _, ok := inst.action.TakeResult(); ok {
		inst.setNote(*note)
		inst.deleting = ""
		if after := inst.afterAction; after != nil {
			inst.afterAction = nil
			after()
		}
	} else if snap := inst.action.Snapshot(); snap.State == bgjob.StateFailed {
		inst.action.Invalidate()
		// What was to follow a success does not follow a failure.
		inst.afterAction, inst.deleting = nil, ""
		inst.report(sourceAction, actionCode(inst.actionKind), "Could not "+inst.actionTitle+".", snap.Err)
	}
}
