package attentionchrome

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The person's table of levels as a grid (ADR-0323 §SD5): kinds as rows,
// levels as columns, no rule language. Drawn in host chrome, where no app or
// agent draws or clicks, since the waiting scale decides what reaches the
// person first; a change there goes on the trail as the person's. A row
// offers only the levels of its kind's scale (the floor, §SD2): the
// attention scale's three first, the waiting scale's two last.

const tipLevels = "How much each kind of event may interrupt you, for every conversation. " +
	"A row offers the levels of its scale only: what waits on you cannot be set below your turn, and what does not wait cannot be raised into the queue. " +
	"A conversation's own settings, such as Watch in the chat, win over this table."

const levelsMaxHeight float32 = 420

// renderLevels draws the grid's window while it is open.
func (inst *Chrome) renderLevels(ids *c.WidgetIdStack) {
	if !inst.levelsOpen {
		return
	}
	levels := inst.svc.Levels
	wf := c.Window(ids.PrepareStr("attention-levels"), c.WidgetText().Text("Levels").Keep()).
		AlwaysOnTop(true).
		Collapsible(false).
		Resizable(true).
		TitleBar(true).
		DefaultOpen(true).
		DefaultPos(listX, listY).
		OfShell(true)
	// The title bar's own close cross, bound to levelsOpen, as on the list.
	bindId := wf.Id()
	wf = wf.OpenBound(bindId)
	c.CurrentApplicationState.StateManager.AddR10Databinding(bindId, &inst.levelsOpen)
	for range wf.KeepIter() {
		for range c.HoverText(tipLevels).KeepIter() {
			for rt := range c.RichTextLabel("How much each kind of event may interrupt you, for every conversation.") {
				rt.Small().Weak()
			}
		}
		table := levels.Overrides("")
		var waiting, activity []attention.GridRow
		for _, row := range attention.GridRows() {
			if scale, _ := attention.ScaleOf(row.Key.Kind); scale == attention.ScaleWaiting {
				waiting = append(waiting, row)
			} else {
				activity = append(activity, row)
			}
		}
		for range c.IdScope(ids.PrepareStr("attention-levels-scroll")) {
			for range c.ScrollArea().Vscroll(true).MaxHeight(levelsMaxHeight).KeepIter() {
				if len(waiting) > 0 {
					for rt := range c.RichTextLabel("Waiting on you") {
						rt.Strong()
					}
					for range c.Grid(ids.PrepareStr("attention-levels-waiting")).NumColumns(uint32(2 + len(attention.AllLevels))).Striped(true).KeepIter() {
						for _, row := range waiting {
							inst.renderLevelRow(row, table, ids)
							c.EndRow()
						}
					}
				}
				if len(activity) > 0 {
					c.AddSpace(styletokens.GapItems(styletokens.ActiveDensity()))
					for rt := range c.RichTextLabel("Attention & activity") {
						rt.Strong()
					}
					for range c.Grid(ids.PrepareStr("attention-levels-activity")).NumColumns(uint32(2 + len(attention.AllLevels))).Striped(true).KeepIter() {
						for _, row := range activity {
							inst.renderLevelRow(row, table, ids)
							c.EndRow()
						}
					}
				}
			}
		}
	}
}

var levelKindLabels = map[string]string{
	attention.KindGrantRequest:      "Task access request",
	attention.KindWidening:          "Task widening request",
	attention.KindConfirmation:      "Action confirmation",
	attention.KindSuggestion:        "Suggested change",
	attention.KindModeratorQuestion: "Moderator question",
	attention.KindQuestion:          "Question",
	attention.KindExitApproval:      "Sensitive exit approval",
	attention.KindUrgency:           "Urgency request",
	attention.KindJobFailed:         "Background job failed",
	attention.KindJobDiscarded:      "Background job discarded",
	attention.KindJobAbandoned:      "Background job abandoned",
	attention.KindItemExpired:       "Request that expired",
	attention.KindWindowSlow:        "Slow window",
	"user":                          "Your message",
	"request":                       "Request to the model",
	"answered":                      "Your answer",
	"intent":                        "Tool call",
	"outcome":                       "Tool outcome",
	"reply":                         "Model reply",
	"turn":                          "Finished turn",
	"compact":                       "Context compaction",
	"note":                          "Notice",
}

// levelEffectLabels say what a tool call of each effect does.
var levelEffectLabels = map[app.OperationEffectE]string{
	app.OperationEffectNone:          "only reads",
	app.OperationEffectView:          "changes the view",
	app.OperationEffectDocument:      "changes content",
	app.OperationEffectRun:           "runs something",
	app.OperationEffectConsequential: "writes outside the app",
}

// rowName is how the grid names a row's key in plain words.
func rowName(k attention.Key) string {
	label := levelKindLabels[k.Kind]
	if label == "" {
		label = k.Kind
	}
	if k.Effect != 0 {
		effect := levelEffectLabels[k.Effect]
		if effect == "" {
			effect = k.Effect.String()
		}
		return label + " · " + effect
	}
	return label
}

func (inst *Chrome) renderLevelRow(row attention.GridRow, table map[attention.Key]attention.LevelE, ids *c.WidgetIdStack) {
	k := row.Key
	name := row.Label
	if name == "" {
		name = rowName(k)
	}
	scale, _ := attention.ScaleOf(k.Kind)
	keys := append([]attention.Key{k}, row.Also...)
	// The row shows what the queue goes by, its own key; the others follow it
	// at the next click.
	effective, overridden, apart := row.Default, false, false
	if set, has := table[k]; has {
		effective, overridden = set, true
	}
	for _, key := range row.Also {
		set, has := table[key]
		if !has {
			set = row.Default
		}
		overridden = overridden || has
		apart = apart || set != effective
	}
	if row.Note != "" {
		for range c.HoverText(row.Note).KeepIter() {
			c.Label(name + " *").Send()
		}
	} else {
		c.Label(name).Send()
	}
	for _, l := range attention.AllLevels {
		if l.Scale() != scale {
			c.Label("").Send()
			continue
		}
		// The level's name in the cell, not only a column's head: a cell is
		// read, and anchored, on its own.
		mark := "○ " + l.String()
		if l == effective {
			mark = "● " + l.String()
		}
		tip := name + ": " + l.String()
		if l == row.Default {
			tip += " (the default)"
		}
		for range c.HoverText(tip).KeepIter() {
			if c.SelectableLabel(ids.PrepareStr("attention-level-"+name+"-"+l.String()), l == effective, mark).SendResp().HasPrimaryClicked() && (l != effective || apart) {
				for _, key := range keys {
					if l == row.Default {
						_ = inst.svc.Levels.Clear(attention.AuthorPerson, "", "", key)
					} else {
						_ = inst.svc.Levels.Set(attention.AuthorPerson, "", "", key, l)
					}
				}
			}
		}
	}
	if overridden {
		if c.Button(ids.PrepareStr("attention-level-reset-"+name), c.Atoms().Text("Reset").Keep()).Small().SendResp().HasPrimaryClicked() {
			for _, key := range keys {
				_ = inst.svc.Levels.Clear(attention.AuthorPerson, "", "", key)
			}
		}
	} else {
		for rt := range c.RichTextLabel("default") {
			rt.Small().Weak()
		}
	}
}
