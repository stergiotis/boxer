package attentionchrome

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
)

// urgencyCards draw a window's request to make a conversation urgent, or to
// stop (ADR-0323 §SD4, update of 2026-10-12). Everything on the card is the
// host's: the request carries no model text, only the conversation's title
// as the app reported it. Only Make urgent here changes the levels.
type urgencyCards struct {
	u       *attention.Urgencies
	display func(app.AppIdT) string
	// shown are the requests the open cards drew, for one that no longer
	// waits.
	shown map[string]shownUrgency
}

type shownUrgency struct {
	title string
	on    bool
	from  app.AppIdT
}

var _ CardSourceI = (*urgencyCards)(nil)

func (inst *urgencyCards) OwnsCard(key string) bool { return attention.OwnsUrgency(key) }

func (inst *urgencyCards) ForgetCard(key string) { delete(inst.shown, key) }

func (inst *urgencyCards) RenderCard(key string, ids *c.WidgetIdStack) (decided bool) {
	_, title, on, from, _, ok := inst.u.Lookup(key)
	if ok {
		if inst.shown == nil {
			inst.shown = make(map[string]shownUrgency, 2)
		}
		inst.shown[key] = shownUrgency{title: title, on: on, from: from}
	} else {
		s, was := inst.shown[key]
		if !was {
			c.Label("This request is no longer waiting.").Send()
			return true
		}
		title, on, from = s.title, s.on, s.from
	}
	who := string(from)
	if inst.display != nil {
		who = inst.display(from)
	}
	name := title
	if name == "" {
		name = "an untitled conversation"
	}
	// A request from the window, not the person's own act: no option is
	// primary (ADR-0404 SD4).
	in := decision.Input{
		Ids:      ids,
		ScopeKey: "attention-u-" + key,
		Origin:   decision.OriginRequest,
		Unframed: true,
	}
	if on {
		in.Title = who + " asks to make " + name + " urgent."
		in.Follows = []string{"What it asks of you would open at once, as critical — also while you are Busy — until you stop it. " +
			"Nothing changes unless you choose Make urgent here."}
		in.Options = []decision.Option{
			{Key: "accept", Label: "Make urgent", Role: decision.RoleAffirm},
			{Key: "decline", Label: "Decline", Role: decision.RoleDecline},
		}
	} else {
		in.Title = who + " asks to stop treating " + name + " as urgent."
		in.Follows = []string{"What it asks of you would wait in the queue again, at its usual level."}
		in.Options = []decision.Option{
			{Key: "accept", Label: "Stop urgency", Role: decision.RoleAffirm},
			{Key: "decline", Label: "Keep urgent", Role: decision.RoleDecline},
		}
	}
	if d := decision.Render(in); d.Has {
		if ok, _ := inst.u.Decide(key, d.Chosen == "accept"); ok {
			decided = true
		}
	}
	return
}
