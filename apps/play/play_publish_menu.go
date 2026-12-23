package play

// The person's own publish (ADR-0288 §SD4): Query ▸ Publish the
// result… opens the form publish_result takes — the bundle's name and
// the panes it opens on. It runs as a gesture through play's catalog, the
// handler an agent's call runs, so the person's publish is logged and
// audited as theirs.

import (
	"errors"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// publishMenu is the publish form's state. The launcher sets last;
// without it the item is greyed, as in an embedded play, which serves no
// publish_result.
type publishMenu struct {
	last    func() (last LastPublish)
	bundle  string
	panes   string
	shown   bool
	refusal string
}

const (
	tipPublish    = "Publish the main result as a bundle, which another window opens by name."
	whyNoPublish  = "Publishing needs a host."
	tipPublishTab = "The result panes the bundle opens on, by name; the table when empty."
)

// renderPublishPanel draws the form under the top bar while it is open.
func (inst *PlayApp) renderPublishPanel() {
	if !inst.publish.shown || inst.publish.last == nil {
		return
	}
	ids := inst.ids
	for range c.HorizontalWrapped().KeepIter() {
		for rt := range c.RichTextLabel("Publish the result as a bundle") {
			rt.Strong()
		}
		c.Label("Name").Send()
		c.TextEdit(ids.PrepareStr("publishBundle"), inst.publish.bundle, false).
			DesiredWidth(160).HintText("bundle name").AccessibleName("Bundle name").
			SendRespVal(&inst.publish.bundle)
		c.Label("Panes").Send()
		c.TextEdit(ids.PrepareStr("publishPanes"), inst.publish.panes, false).
			DesiredWidth(200).HintText("table").AccessibleName("Panes").
			SendRespVal(&inst.publish.panes)
		if c.Button(ids.PrepareStr("publishGo"), c.Atoms().Text("Publish").Keep()).HoverText(tipPublishTab).
			SendResp().HasPrimaryClicked() {
			inst.personPublish()
		}
		if c.Button(ids.PrepareStr("publishClose"), c.Atoms().Text("Close").Keep()).Kind(c.ButtonKindGhost).
			SendResp().HasPrimaryClicked() {
			inst.publish.shown = false
		}
	}
	if line := inst.publishStatusLine(); line != "" {
		menuWeak(line)
	}
	c.Separator().Send()
}

// personPublish is the person's Publish: publish_result through the
// gesture path, its refusal kept for the form to show.
func (inst *PlayApp) personPublish() {
	in := PublishResultArgs{Bundle: strings.TrimSpace(inst.publish.bundle), Tabs: splitPanes(inst.publish.panes)}
	_, err := appops.Gesture[PublishResultArgs, PublishResultOutcome](inst.gestureCtx, opPublishResult, in)
	inst.publish.refusal = ""
	if err != nil {
		inst.publish.refusal = err.Error()
		var refusal *app.OperationRefusal
		if errors.As(err, &refusal) {
			inst.publish.refusal = refusal.Reason
		}
	}
}

// publishStatusLine says why the last Publish was refused, or how the
// window's last publish stands. A publish that failed is the problem
// board's, drawn on the status row.
func (inst *PlayApp) publishStatusLine() (line string) {
	if inst.publish.refusal != "" {
		return "Not published: " + inst.publish.refusal
	}
	last := inst.publish.last()
	switch {
	case last.Bundle == "":
		return ""
	case last.Pending:
		return "Publishing " + last.Bundle + "…"
	case last.Error != "":
		return ""
	}
	return "Published " + last.Bundle + " (revision " + strconv.FormatUint(last.Revision, 10) + ", " + strconv.FormatInt(last.Rows, 10) + " rows)"
}

// splitPanes reads a comma- or space-separated pane list.
func splitPanes(s string) (panes []string) {
	for p := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		panes = append(panes, p)
	}
	return
}
