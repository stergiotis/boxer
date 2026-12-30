package imztop

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The verbs of the top row and the Time menu, and their hovers.
const (
	labelFreeze    = "Freeze"
	labelGoLive    = "Go live"
	labelReplay    = "Replay"
	tipFreeze      = "Hold the last sample on screen, in every window of this monitor"
	tipGoLive      = "Show new samples again, in every window of this monitor"
	tipReplay      = "Show the last ten minutes of stored history in place of live data; other times are picked from there"
	tipLeaveReplay = "End the replay and show live data again"
	tipCadence     = "How often samples arrive. The program that reads the machine sets it, not this window."
)

// renderTopBar draws the two commands over time, what is not live, and the
// vital figures, which hold on every tab. snap is nil before the first sample
// of any source and for the whole of a replay with nothing stored; the row
// draws all the same.
func (inst *App) renderTopBar(snap *PublishedSnapshot, s SamplerI) {
	for range c.HorizontalWrapped().KeepIter() {
		// During a replay the transport row below pauses and leaves.
		if inst.frameReplay.State != ReplayOn {
			inst.renderFreezeButton(s)
		}
		if inst.frameReplay.State == ReplayOff {
			inst.renderReplayEntry()
		}
		// A stale view must not pass for a live one (ADR-0020, ADR-0197 §SD8).
		if s.IsPaused() && inst.frameReplay.State != ReplayOn {
			badge.New(inst.ids.PrepareStr("topbar-frozen"), frozenText(snap)).Tone(badge.ToneWarning).Send()
		}
		if text, tone := replayBanner(inst.frameReplay); text != "" {
			badge.New(inst.ids.PrepareStr("topbar-replaybanner"), text).Tone(tone).Send()
		}
		for _, v := range vitals(snap) {
			for range c.HoverText(v.hover).KeepIter() {
				c.LabelAtoms(c.Atoms().BeginRichText(v.name + " ").Weak().End().
					BeginRichText(v.value).Strong().End().Keep()).Send()
			}
		}
	}
}

// renderFreezeButton stops and restarts live data. Restarting is the one
// thing a frozen window is for, so it is the primary then.
func (inst *App) renderFreezeButton(s SamplerI) {
	frozen := s.IsPaused()
	label, tip, kind := labelFreeze, tipFreeze, c.ButtonKindSecondary
	if frozen {
		label, tip, kind = labelGoLive, tipGoLive, c.ButtonKindPrimary
	}
	if c.Button(inst.ids.PrepareStr("topbar-freeze"), c.Atoms().Text(label).Keep()).
		Kind(kind).HoverText(tip).
		SendResp().HasPrimaryClicked() {
		inst.freezeGesture(s, !frozen)
	}
}

// freezeGesture stops or restarts live data as the person's act.
func (inst *App) freezeGesture(s SamplerI, frozen bool) {
	gestureOrShared(inst, opSetFrozen, SetFrozenArgs{Frozen: frozen}, func() { s.Pause(frozen) })
}

func frozenText(snap *PublishedSnapshot) string {
	if snap == nil {
		return "Frozen"
	}
	return "Frozen at " + sampleClock(snap)
}

func sampleClock(snap *PublishedSnapshot) string {
	return time.UnixMilli(snap.SampledAtUnixMs).Format("15:04:05")
}

// vital is one figure of the top row: what it is, its value now, and what
// the value is made of.
type vital struct {
	name, value, hover string
}

// vitals reads the figures that say which resource is busy off one sample. A
// resource whose collector gave nothing is left out.
func vitals(snap *PublishedSnapshot) (vs []vital) {
	if snap == nil {
		return
	}
	if p := snap.LatestCPU; p != nil {
		vs = append(vs, vital{"CPU", fmt.Sprintf("%d%%", p.TotalPercent),
			fmt.Sprintf("All %d logical CPUs together. Load average %.2f, %.2f and %.2f over 1, 5 and 15 minutes.",
				p.LogicalCores, p.LoadAvg1, p.LoadAvg5, p.LoadAvg15)})
	}
	if m := snap.LatestMem; m != nil && m.TotalBytes > 0 {
		vs = append(vs, vital{"Memory", percentOf(m.UsedBytes, m.TotalBytes),
			humanBytes(m.UsedBytes) + " of " + humanBytes(m.TotalBytes) + " in use"})
		if m.SwapUsedBytes > 0 && m.SwapTotalBytes > 0 {
			vs = append(vs, vital{"Swap", percentOf(m.SwapUsedBytes, m.SwapTotalBytes),
				humanBytes(m.SwapUsedBytes) + " of " + humanBytes(m.SwapTotalBytes) + " in use"})
		}
	}
	if g := snap.LatestGPU; g != nil && len(g.Devices) > 0 {
		busiest := g.Devices[0]
		for _, d := range g.Devices[1:] {
			if d.BusyPercent > busiest.BusyPercent {
				busiest = d
			}
		}
		hover := busiest.Name
		if n := len(g.Devices); n > 1 {
			hover = fmt.Sprintf("The busiest of %d: %s", n, busiest.Name)
		}
		vs = append(vs, vital{"GPU", fmt.Sprintf("%d%%", busiest.BusyPercent), hover})
	}
	if d := snap.LatestDisk; d != nil {
		rf, wf := sumDiskIO(d)
		r, w := uint64(rf), uint64(wf)
		vs = append(vs, vital{"Disk", humanBytes(r+w) + "/s",
			"The devices of the mounted file systems together: " + humanBytes(r) + "/s read, " + humanBytes(w) + "/s written"})
	}
	if n := snap.LatestNet; n != nil {
		var in, out uint64
		for _, i := range n.Interfaces {
			in += i.RxBytesPerSec
			out += i.TxBytesPerSec
		}
		vs = append(vs, vital{"Network", humanBytes(in+out) + "/s",
			"All interfaces together: " + humanBytes(in) + "/s received, " + humanBytes(out) + "/s sent"})
	}
	return
}

func percentOf(part, whole uint64) string {
	return fmt.Sprintf("%.0f%%", 100*float64(part)/float64(whole))
}

// renderStatusRow is the foot of the window: what is wrong, the replay phase,
// and where and how often the samples come from.
func (inst *App) renderStatusRow(snap *PublishedSnapshot, s SamplerI) {
	for range c.HorizontalWrapped().KeepIter() {
		// What is wrong (ADR-0413): the board's chip, drawn only while it
		// holds a record.
		inst.applyProblemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
			Problems: inst.problems.Snapshot(), State: &inst.problemsChip}))
		// The replay phase as a chip (keelson-app T2), with the graph and the
		// history behind it.
		for rt := range c.RichTextLabel("Replay") {
			rt.Small().Weak()
		}
		for range c.IdScope(inst.ids.PrepareStr("topbar-replaychip")) {
			inst.renderReplayChip(inst.frameReplay)
		}
		for range c.HoverText(tipCadence).KeepIter() {
			for rt := range c.RichTextLabel(inst.statusText(snap, s)) {
				rt.Small().Weak()
			}
		}
	}
}

// statusText is when the shown sample was taken, how often they come, and
// what kind of host they are from.
func (inst *App) statusText(snap *PublishedSnapshot, s SamplerI) (text string) {
	if snap == nil {
		return "no sample yet"
	}
	text = "sampled " + sampleClock(snap) + " · every " + s.Interval().Round(100*time.Millisecond).String()
	switch {
	case snap.LatestContainer != nil:
		text += " · " + containerText(snap.LatestContainer)
	case inst.frameReplay.State == ReplayOn:
		// Never stored (ADR-0197 §SD8), which is not "no container".
		text += " · container not recorded"
	default:
		text += " · not in a container"
	}
	return
}

// containerText says what kind of container the samples were read in.
func containerText(info *sysmsnap.ContainerInfo) (out string) {
	if info.Engine == sysmsnap.EngineNone {
		return "not in a container"
	}
	out = "in a container: " + info.Engine.String()
	if info.Detail != "" {
		out += " (" + trimTo(info.Detail, 24) + ")"
	}
	return
}

// labelReplayIcon is the Replay button's text with its icon.
const labelReplayIcon = icons.PhClockCounterClockwise + " " + labelReplay
