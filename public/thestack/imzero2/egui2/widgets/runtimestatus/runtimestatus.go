// Package runtimestatus is an immediate-mode widget (ADR-0267) that says how
// the runtime's services stand, for the host chrome (ADR-0435 (proposed)):
// [Render] draws one menu item per service, in words, and [RenderWarnings]
// draws the states a person should not miss, which the host keeps in sight.
// Values are captured at boot but for the trail and the unattended mode; the
// render is a pure read.
package runtimestatus

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// CapId values used to identify items to a click callback. Match
// the capinspector.Cap* constants exactly — runtimestatus stays a
// downstream-free widget by re-declaring the strings rather than
// importing capinspector.
const (
	CapRun     = "run"
	CapFacts   = "facts"
	CapBus     = "bus"
	CapFs      = "fs"
	CapPersist = "persist"
	CapAdhoc   = "adhoc"
)

// Input places the items. Clickable items need Ids; without them they are
// plain labels.
type Input struct {
	// Ids is the host's widget id stack; Render opens one IdScope under it.
	// nil draws the items as plain, unclickable labels.
	Ids *c.WidgetIdStack
	// ScopeKey names the items within the host's id space; empty uses
	// "runtimestatus".
	ScopeKey string
	// Snapshot is what to show; nil draws nothing.
	Snapshot *Snapshot
	// Clickable draws each service as a button whose click Result.Clicked
	// reports. Needs Ids.
	Clickable bool
}

// Result is what one Render reports.
type Result struct {
	// Clicked is the Cap* id of the item clicked this frame, "" for none.
	Clicked string
}

// Snapshot describes the active runtime services. Constructed by the
// carousel after all subsystems boot; passed by pointer into
// Render so adding a field is cheap. All fields are
// process-static so the snapshot is built once.
type Snapshot struct {
	// RunIdShort is the first 8 chars of the inherited run_id, or
	// "standalone" when running without runinfo. Truncating keeps
	// the bar one-liner-friendly; full id is in BOXER_RUN_ID and
	// every log line.
	RunIdShort string
	// FactsBackend is "ch" when chstore.NewWithFallback returned a
	// live ClickHouse-backed store, "mem" when it fell back to
	// InMemoryFactsStore.
	FactsBackend string
	// BusActive reports whether the carousel constructed inprocbus
	// (Phase A); false leaves MountCtx.Bus() as NoopBus.
	BusActive bool
	// FsBrokerActive reports whether fsbroker.NewService succeeded
	// (Phase B); false leaves fs.* unbound.
	FsBrokerActive bool
	// AdhocActive reports whether the ad-hoc dataset capability started
	// (ADR-0240 §SD3); false leaves runtime.adhoc.* unbound.
	AdhocActive bool
	// PersistBackend names the persist.NewService backend: "store"
	// when app state is written to boxer.persiststate through the
	// generated record store (ADR-0105 D3a, durable in ClickHouse),
	// "mem" when it lives in process memory only.
	// Empty means the service didn't start (Phase C wiring skipped).
	//
	// It is reported separately from FactsBackend because the two answer
	// different questions — this one says which code path app state took,
	// FactsBackend says whether that path reaches ClickHouse.
	PersistBackend string
	// Unattended is the state of the agent service's unattended mode
	// (ADR-0298). It is the one segment that is not process-static: the
	// host sets it once the service has started.
	Unattended UnattendedE
	// TrailNotDurable is why the audit trail's rows do not land on
	// boxer.facts — no ClickHouse, no run id — and "" when they do
	// (ADR-0330's Update of 2026-10-30). Set, it leads the row in the
	// warning tone.
	TrailNotDurable string
	// TrailWhy, when set, is read each frame in place of TrailNotDurable:
	// for a host whose trail is held at boot and becomes durable while it
	// runs (ADR-0408 §SD6). It is called on the render goroutine and must
	// be cheap and safe for concurrent use.
	TrailWhy func() (why string)
}

// trailNotDurable is the reason the row leads with, "" for none.
func (inst *Snapshot) trailNotDurable() (why string) {
	if inst.TrailWhy != nil {
		return inst.TrailWhy()
	}
	return inst.TrailNotDurable
}

// trailWarning is the segment a non-durable trail shows.
func trailWarning(why string) (text string) {
	return icons.PhWarning + " audit trail not durable: " + why
}

// UnattendedE is the unattended mode as the bar shows it.
type UnattendedE uint8

const (
	// UnattendedAbsent is a binary built without the mode: no segment.
	UnattendedAbsent UnattendedE = iota
	// UnattendedOff is a binary built with the mode, which is off.
	UnattendedOff
	// UnattendedOn is the host deciding in the person's place.
	UnattendedOn
)

// Render draws the snapshot as the items of a menu, one per part of the
// runtime. It opens no layout container of its own. Under Input.Clickable an
// item with a capability is a button and Result.Clicked names the one
// clicked; the others are labels.
func Render(in Input) (res Result) {
	if in.Snapshot == nil {
		return
	}
	if in.Ids == nil || !in.Clickable {
		in.render(nil, &res)
		return
	}
	if in.ScopeKey == "" {
		in.ScopeKey = "runtimestatus"
	}
	for range c.IdScope(in.Ids.PrepareStr(in.ScopeKey)) {
		in.render(in.Ids, &res)
	}
	return
}

// render draws one menu item per part of the runtime, in words: what it is
// and how it stands.
func (in Input) render(ids *c.WidgetIdStack, res *Result) {
	for _, it := range in.Snapshot.items() {
		if ids == nil || it.capId == "" {
			c.Label(it.text).Send()
			continue
		}
		if c.Button(ids.PrepareStr(it.capId), c.Atoms().Text(it.text).Keep()).
			HoverText(tipItem).SendResp().HasPrimaryClicked() {
			res.Clicked = it.capId
		}
	}
}

const tipItem = "Show what this session may do with it, in the capability inspector."

type item struct {
	text  string
	capId string
}

func (inst *Snapshot) items() (items []item) {
	onOff := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	facts := "ClickHouse"
	if inst.FactsBackend == "mem" {
		facts = "in memory only"
	}
	state := "off"
	switch inst.PersistBackend {
	case "":
	case "mem":
		state = "in memory only"
	default:
		state = "stored"
	}
	items = []item{
		{"Run " + inst.RunIdShort, CapRun},
		{"Facts: " + facts, CapFacts},
		{"App state: " + state, CapPersist},
		{"Message bus: " + onOff(inst.BusActive), CapBus},
		{"File access: " + onOff(inst.FsBrokerActive), CapFs},
		{"Data sets: " + onOff(inst.AdhocActive), CapAdhoc},
	}
	switch inst.Unattended {
	case UnattendedOff:
		items = append(items, item{text: "Unattended mode: off"})
	case UnattendedOn:
		items = append(items, item{text: "Unattended mode: on"})
	}
	return
}

// Warnings are the states the person should not miss, a sentence each; the
// host draws them where they are always seen ([RenderWarnings]).
func (inst *Snapshot) Warnings() (warnings []string) {
	if inst == nil {
		return nil
	}
	if why := inst.trailNotDurable(); why != "" {
		warnings = append(warnings, trailWarning(why))
	}
	if inst.Unattended == UnattendedOn {
		// The words carry the state without the tone (ADR-0031 §SD5).
		warnings = append(warnings, icons.PhWarning+" UNATTENDED — agents act without asking")
	}
	return
}

// RenderWarnings draws warnings in the caller's row, in the warning tone.
func RenderWarnings(warnings []string) {
	for i, text := range warnings {
		if i > 0 {
			c.AddSpace(styletokens.GapSections(styletokens.ActiveDensity()))
		}
		warningLabel(text)
	}
}

// warningLabel emits text in the warning tone, monospace and strong.
func warningLabel(text string) {
	col := color.Hex(styletokens.WarningDefault.AsHex())
	c.LabelAtoms(c.Atoms().
		BeginRichTextColored(col, color.Transparent, text).Monospace().Strong().End().
		Keep()).Send()
}
