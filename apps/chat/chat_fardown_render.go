package chat

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

const (
	tipFarDown = "What this conversation does when the far model stops answering. Ask me: the window says so and offers to migrate to near. " +
		"Migrate to near: it migrates by itself and sends the unanswered message again, if near may receive the content and holds the history. " +
		"Stay: nothing is said or done. No conversation goes to far, or back to far, unless you choose it."
	tipNoticeMigrate = "A panel says first what migrating involves."
	tipNoticeDismiss = "Put this notice away."
	tipNoticeStay    = "Stay on far while it is down; your next message goes there."
)

// renderLaneNotice says the conversation's lane is down, or that the one it
// left answers again, with what the person can do about it.
func (inst *App) renderLaneNotice() (drawn bool) {
	n, show := inst.laneNoticeNow()
	if !show {
		return false
	}
	icon := icons.PhInfo
	if n.warning {
		icon = icons.PhWarning
	}
	for range c.HorizontalWrapped().KeepIter() {
		c.Label(icon + " " + n.text).Wrap().Send()
		if n.act != "" && c.Button(inst.ids.PrepareStr("lane-migrate"), c.Atoms().Text(icons.PhArrowsLeftRight+" "+n.act).Keep()).Small().Extend().HoverText(tipNoticeMigrate).SendResp().HasPrimaryClicked() {
			inst.openMigrate(n.to)
		}
		tip := tipNoticeDismiss
		if n.act == "" {
			tip = tipNoticeStay
		}
		if c.Button(inst.ids.PrepareStr("lane-dismiss"), c.Atoms().Text(n.dismiss).Keep()).Kind(c.ButtonKindGhost).Small().Extend().HoverText(tip).SendResp().HasPrimaryClicked() {
			inst.lanes.dismissed = n.key
		}
	}
	return true
}

// failedOnDownLane is the lane to offer beside a message that was not
// answered: the notice's offer, at the message.
func (inst *App) failedOnDownLane() (to string, ok bool) {
	n, _ := inst.laneNoticeNow()
	return n.to, n.warning && n.act != ""
}

// renderLaneHealth is a badge beside a lane's name while the lane is down or
// degraded; a lane that is well has none.
func (inst *App) renderLaneHealth(key string, lane string) {
	if inst.coord == nil || lane == "" {
		return
	}
	h := inst.coord.laneOf(lane).health
	text, tone := "", badge.ToneWarning
	switch h.State {
	case llm.HealthDown:
		text, tone = lane+" is not answering", badge.ToneError
	case llm.HealthDegraded:
		text = lane + " answers some calls"
	default:
		return
	}
	badge.New(inst.ids.PrepareStr(key), text).Tone(tone).Variant(badge.VariantSoft).Size(badge.SizeSm).Tooltip(capitalised(h.Reason)).Send()
}

// renderFarDownChoice is the setting, on a host with both lanes whose window
// is not fixed to one.
func (inst *App) renderFarDownChoice() {
	for range c.HoverText(tipFarDown).KeepIter() {
		c.Label("When far is down").Selectable(false).Send()
		selector.Segmented(inst.ids, "far-down", &inst.farDown).Style(selector.StyleRadio).
			Option(farDownAsk, "Ask me").Option(farDownMigrate, "Migrate to near").Option(farDownStay, "Stay").Send()
	}
}
