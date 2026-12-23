package play

import (
	"github.com/stergiotis/boxer/apps/play/launchcfg"
	"github.com/stergiotis/boxer/apps/sqlappletcreator/appletcreatecfg"
	tallylaunch "github.com/stergiotis/boxer/apps/tally/launchcfg"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/playground"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// play_delivery.go is the editor-delivery seam (ADR-0097 slice-6 D5 Update,
// 2026-07-17): the exported ops a tab body uses to push SQL into the editor and
// focus a dock tab. Before this, the built-in Snippets tab reached the editor
// through private pending state, so a snippet-class pane (a saved-query library,
// a query generator, a rewrite affordance) could not be built by an embedder —
// the tab registry failed its own dogfood test. These ops are that capability,
// made public; renderSnippetsTab is their in-tree consumer.
//
// All three are render-thread state, exactly like the tab registry: call them
// from a tab body during Render, not from another goroutine. The SQL ops are
// applied at the next editor render (one-frame latency); a same-frame ReplaceSql
// supersedes an InsertSqlAtCaret (the editor's existing consume-order, D5).

// InsertSqlAtCaret hands text to the SQL editor to splice at its caret on the
// next editor render (TextEditFluid.InsertAtCursor, ADR-0063) and focuses the
// Editor tab. The activation is a correctness step, not cosmetic: a hidden tab's
// body buffer is discarded uninterpreted, so an insert into an unfocused editor
// is silently lost — bundling it here keeps the visibility invariant the API's
// to hold, not each caller's to remember.
func (inst *PlayApp) InsertSqlAtCaret(text string) {
	inst.pendingSnippetInsert = text
	inst.raiseDockTab(dockTabEditor)
}

// ReplaceSql swaps the whole SQL editor buffer with text on the next editor
// render and focuses the Editor tab. A same-frame ReplaceSql supersedes an
// InsertSqlAtCaret. See InsertSqlAtCaret for the activation rationale.
func (inst *PlayApp) ReplaceSql(text string) {
	inst.pendingSnippetReplace = text
	inst.raiseDockTab(dockTabEditor)
}

// BufferSql is the SQL editor's buffer as it stands: what Run would send,
// before any rewrite. Render goroutine only. An embedder that gave the
// instance its buffer reads back here what the person made of it.
func (inst *PlayApp) BufferSql() string { return inst.sql }

// ActivateTab focuses the dock tab with the given registry slug ("editor",
// "table", … — the ids from Tabs().Specs()) on the next dock send. An unknown
// slug is an error, matching the registry's validation style. The SQL delivery
// ops focus the editor for you; reach for this to raise a different pane.
func (inst *PlayApp) ActivateTab(id string) (err error) {
	dockID, ok := inst.tabs.dockIDForSlug(id)
	if !ok {
		err = eb.Build().Str("id", id).Errorf("play: ActivateTab: unknown tab")
		return
	}
	inst.raiseDockTab(dockID)
	return
}

// raiseDockTab queues the dock activation and remembers which tab was
// raised. The remembered id is what ComposeLaunch reports as the active
// tab (ADR-0148 §SD8) — the dock's own tab state lives on the Rust side
// and is not readable from here, so a tab the user raised by clicking the
// dock strip directly is invisible to the record. What play itself
// raises — the view list, a snippet delivering into the editor, a launch
// config's Tab tier — is what it can honestly report.
func (inst *PlayApp) raiseDockTab(dockID uint64) {
	if id, ok := inst.tabs.slugForDockID(dockID); ok {
		inst.openView(id)
	}
	inst.pendingDockActivate = dockID
	inst.raisedTab = dockID
}

// SetTimelineBandsSql seeds the Timeline panel's bands editor (the
// panel-local SQL of ADR-0097 slice 5d). An embedder whose own definition
// carries bands SQL — e.g. a sqlapplet aux fence (ADR-0132 §SD1) — applies
// it between construction and mount; empty is a valid value (no bands).
func (inst *PlayApp) SetTimelineBandsSql(sql string) {
	inst.timelineBandsSql = sql
}

// SetLiveMain presets the `main` lane's Live toggle (ADR-0097 slice 5e, D2).
// The toggle stays user-reachable in the top bar; presetting it on lets an
// embedder open with signal-driven re-runs active (e.g. a sqlapplet whose
// buffer reads `{selection_id:UInt64}`, ADR-0132 §SD3).
func (inst *PlayApp) SetLiveMain(on bool) {
	inst.liveMain = on
}

// SetToolbarMinimal attenuates the top bar to the applet surface (ADR-0132
// §SD3): the endpoint switcher and the window's menus disappear; Run/Cancel, the Live toggle, and the unfilled-inputs
// hint stay; the "Open in Playground" escape hatch (ADR-0135 §SD7) appears
// when a bus is wired. Call it between construction and mount, like the tab
// registry. The other escape hatch, "Definition", rides
// [PlayApp.SetDefinitionMarkdown] rather than this flag — it is offered
// wherever a document exists to show.
func (inst *PlayApp) SetToolbarMinimal(on bool) {
	inst.toolbarMinimal = on
}

// SetBufferHosted says the buffer belongs to a document the host keeps,
// as a notebook's records do: the Query menu leaves out Open…, Save as applet…
// and Copy as notebook, which would open another buffer in its place or
// keep this one apart from its document. The editor, the endpoint and the
// panes stay, unlike under [PlayApp.SetToolbarMinimal]. Call it between
// construction and mount.
func (inst *PlayApp) SetBufferHosted(on bool) {
	inst.bufferHosted = on
}

// SetOpenPlaygroundBundle makes "Open in Playground" open the ad-hoc
// bundle under alias rather than this instance's buffer (ADR-0288
// §SD7): a bundle view's buffer reads its datasets by local
// names that mean nothing in another window, and the bundle carries the
// document and the datasets together. Empty restores the buffer.
func (inst *PlayApp) SetOpenPlaygroundBundle(alias string) {
	inst.openPlaygroundBundle = alias
}

// requestOpenPlayground asks the window host for a full play window
// seeded with cfg over `runtime.windowhost.open` (ADR-0135 §SD7 — the ADR-0132
// §SD3 escape-hatch upgrade rendered as the minimal toolbar's "Open in
// play" button). Blocks on the bus round-trip, so call it from a goroutine
// off the frame loop — the clipboard rule. The outcome lands after the
// reply (W8): a refusal as an event on the problem board, a success on the
// status line, which says what opened; a re-click while a request is in
// flight is dropped.
func (inst *PlayApp) requestOpenPlayground(cfg launchcfg.PlayLaunch) {
	inst.openPlayMu.Lock()
	if inst.openPlayBusy {
		inst.openPlayMu.Unlock()
		return
	}
	inst.openPlayBusy = true
	inst.openPlayMu.Unlock()
	err := inst.openPlayground(cfg)
	inst.openPlayMu.Lock()
	inst.openPlayBusy = false
	inst.openPlayMu.Unlock()
	if err != nil {
		inst.reportProblem(problemSourceOpen, problems.Problem{Code: "open_play_failed", Cause: err,
			Message: "No play window opened for this buffer; the host refused or did not answer."})
		return
	}
	inst.setActionNote(openedInPlayNote(cfg))
}

// openedInPlayNote is the status line's word on what a handover opened: the
// bundle under its alias, or this buffer, and whether the new window runs
// it. play hands over a statement, not a published record, so there is no
// row count to report.
func openedInPlayNote(cfg launchcfg.PlayLaunch) (note string) {
	note = "opened in play — "
	if cfg.Bundle != "" {
		note += "bundle " + cfg.Bundle
	} else {
		note += "this buffer"
	}
	if cfg.AutoRun {
		return note + ", run"
	}
	return note + ", not run"
}

// openPlayground is the blocking body of requestOpenPlayground: open the
// playground on cfg by kind (ADR-0361 §SD8), through the leaf's helper, so
// an embed's "Open in play" reaches whichever app takes the kind in this
// host. The caller identity is attributed by the bus (Msg.Sender) — nothing
// to add here.
func (inst *PlayApp) openPlayground(cfg launchcfg.PlayLaunch) (err error) {
	if inst.bus == nil {
		err = eh.Errorf("play: open playground: no bus wired")
		return
	}
	// Resolve ad-hoc dataset aliases into the launched buffer (ADR-0134
	// §SD4). The alias→handle binding is this instance's client state and
	// the authored buffer keeps naming the alias — the rewrite normally
	// happens per query in buildResidual. The opened window inherits no
	// binding, so it must carry the handle form, which is what the
	// endpoint actually knows. Unbound instances rewrite nothing.
	if inst.client != nil {
		if cfg.Sql != "" {
			cfg.Sql = inst.client.rewriteDatasetAliases(cfg.Sql)
		}
		if cfg.BandsSql != "" {
			cfg.BandsSql = inst.client.rewriteDatasetAliases(cfg.BandsSql)
		}
	}
	// The person's data session goes with the buffer (ADR-0406): the
	// opened window claims the token at mount and reads the same data
	// sets. A window working for a task reads the task's data session,
	// which is not handed to a person's window, so it hands nothing over.
	if inst.client != nil && !cfg.SessionHandOver.Has && inst.client.agentMark.Load() == nil {
		token, hErr := inst.client.handOverToken(inst.ioCtx)
		switch {
		case hErr != nil:
			inst.logger.Warn().Err(hErr).Msg("play: open playground: the data session is not handed over")
		case token != "":
			cfg.SessionHandOver = option.Some(token)
		}
	}
	if _, err = playground.Open(inst.ioCtx, inst.bus, cfg); err != nil {
		err = eh.Errorf("play: open playground: %w", err)
		return
	}
	return
}

// requestSaveApplet opens the standalone applet creator (apps/sqlappletcreator)
// seeded with cfg over `runtime.windowhost.open` (ADR-0135 §SD7 — the ADR-0132 "O4"
// authoring surface, now a launched window instead of an inline menu). Blocks
// on the bus round-trip, so call it from a goroutine off the frame loop — the
// requestOpenPlayground rule. A refusal lands on the problem board as an
// event; a re-click while a request is in flight is dropped.
func (inst *PlayApp) requestSaveApplet(cfg appletcreatecfg.AppletCreate) {
	inst.saveAppletMu.Lock()
	if inst.saveAppletBusy {
		inst.saveAppletMu.Unlock()
		return
	}
	inst.saveAppletBusy = true
	inst.saveAppletMu.Unlock()
	err := inst.openCreator(cfg)
	inst.saveAppletMu.Lock()
	inst.saveAppletBusy = false
	inst.saveAppletMu.Unlock()
	if err != nil {
		inst.reportProblem(problemSourceOpen, problems.Problem{Code: "open_creator_failed", Cause: err,
			Message: "The applet creator did not open; the host refused or did not answer."})
	}
}

// openCreator is the blocking body of requestSaveApplet: encode the config,
// wrap it in a LaunchRequest naming the creator, run the audited request, and
// turn a refusal reply into an error. The caller identity is attributed by the
// bus (Msg.Sender) — nothing to add here.
func (inst *PlayApp) openCreator(cfg appletcreatecfg.AppletCreate) (err error) {
	if inst.bus == nil {
		err = eh.Errorf("play: save as applet: no bus wired")
		return
	}
	cfgBytes, err := buscodec.Encode(cfg)
	if err != nil {
		err = eh.Errorf("play: encode applet-create config: %w", err)
		return
	}
	if _, err = windowopen.RequestOpen(inst.ioCtx, inst.bus, appletcreatecfg.AppId, appletcreatecfg.Kind, cfgBytes); err != nil {
		err = eh.Errorf("play: save as applet: %w", err)
		return
	}
	return
}

// BindTab points a panel tab at a split node by CTE name (ADR-0097 slice 6c).
// An unknown tab id is an error, matching ActivateTab's validation style; an
// unknown node name is deliberately NOT one — bindings key on CTE names, sit
// inert while a split lacks the name, and revive when it returns.
func (inst *PlayApp) BindTab(tabID string, cteName string) (err error) {
	if _, ok := inst.tabs.dockIDForSlug(tabID); !ok {
		err = eb.Build().Str("tabID", tabID).Errorf("play: BindTab: unknown tab")
		return
	}
	inst.bindTab(tabID, NodeID(cteName))
	return
}

// requestOpenTally asks the window host for a tally window on the buffer's
// rows (ADR-0222 §SD6) — tally's "Open in play" mirrored. Blocks on the bus
// round-trip, so call it from a goroutine off the frame loop, the
// requestOpenPlayground rule. A refusal lands on the problem board as an
// event; a re-click while a request is in flight is dropped.
func (inst *PlayApp) requestOpenTally(cfg tallylaunch.TallyLaunch) {
	inst.openTallyMu.Lock()
	if inst.openTallyBusy {
		inst.openTallyMu.Unlock()
		return
	}
	inst.openTallyBusy = true
	inst.openTallyMu.Unlock()
	err := inst.openTally(cfg)
	inst.openTallyMu.Lock()
	inst.openTallyBusy = false
	inst.openTallyMu.Unlock()
	if err != nil {
		inst.reportProblem(problemSourceOpen, problems.Problem{Code: "open_tally_failed", Cause: err,
			Message: "No tally window opened on these rows; the host refused or did not answer."})
	}
}

// openTally is the blocking body of requestOpenTally. Ad-hoc dataset aliases
// are NOT rewritten into the buffer here, unlike the playground hand-off: a
// dataset lives on this process's introspection plane and tally reads the
// ClickHouse server, so a buffer naming one has no endpoint that could answer
// it — which is why offerOpenInTally gates on the statement naming a lading
// macro in the first place.
func (inst *PlayApp) openTally(cfg tallylaunch.TallyLaunch) (err error) {
	if inst.bus == nil {
		err = eh.Errorf("play: open in tally: no bus wired")
		return
	}
	cfgBytes, err := buscodec.Encode(cfg)
	if err != nil {
		err = eh.Errorf("play: encode tally launch config: %w", err)
		return
	}
	if _, err = windowopen.RequestOpen(inst.ioCtx, inst.bus, tallylaunch.AppId, tallylaunch.Kind, cfgBytes); err != nil {
		err = eh.Errorf("play: open in tally: %w", err)
		return
	}
	return
}

// offerOpenInTally reports whether the buffer is one tally could browse: a
// statement naming a lading macro, whose rows therefore describe files in a
// snapshot. Memoised on the buffer, because it parses and the toolbar asks
// once a frame.
func (inst *PlayApp) offerOpenInTally(sql string) (offer bool) {
	if inst.bus == nil {
		return false
	}
	if inst.tallyOfferSql != sql || !inst.tallyOfferSeen {
		inst.tallyOfferSql, inst.tallyOfferSeen = sql, true
		inst.tallyOfferOK = len(ladingsql.References(sql)) > 0
	}
	return inst.tallyOfferOK
}
