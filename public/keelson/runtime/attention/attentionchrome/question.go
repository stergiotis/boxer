package attentionchrome

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
)

// questionCards draws the cards of questions apps post (ADR-0324 §SD5). The
// model wrote the question and its options, so the card is the one host
// surface whose choices the model wrote: it heads itself with host-written
// text, draws the model's words as the model's, uses none of a grant card's
// vocabulary and offers Answer and Skip only.
type questionCards struct {
	q       *attention.Questions
	display func(app.AppIdT) string
	// picked are the options picked in each open card, per question.
	picked map[string][][]bool
	// shown are the questions the open cards drew, for one that no longer
	// waits.
	shown map[string]shownQuestion
}

type shownQuestion struct {
	q    attention.Question
	from app.AppIdT
}

var _ CardSourceI = (*questionCards)(nil)

func (inst *questionCards) OwnsCard(key string) bool { return attention.OwnsItem(key) }

func (inst *questionCards) ForgetCard(key string) {
	delete(inst.picked, key)
	delete(inst.shown, key)
}

func (inst *questionCards) RenderCard(key string, ids *c.WidgetIdStack) (decided bool) {
	q, from, _, ok := inst.q.Lookup(key)
	if ok {
		if inst.shown == nil {
			inst.shown = make(map[string]shownQuestion, 4)
		}
		inst.shown[key] = shownQuestion{q: q, from: from}
	} else {
		s, was := inst.shown[key]
		if !was {
			c.Label("This question is no longer waiting.").Send()
			return true
		}
		q, from = s.q, s.from
	}
	who := string(from)
	if inst.display != nil {
		who = inst.display(from)
	}
	head := who
	if q.Title != "" {
		head += " · " + q.Title
	}
	switch {
	case attention.IsHostQuestion(from):
		// The host's own question: no model wrote it.
		head = "This application asks"
		if q.Title != "" {
			head = q.Title + " — this application asks"
		}
	case q.Kind == attention.KindExitApproval:
		head += " asks you to approve an exit — the model's words follow"
	default:
		head += " asks — the model's words follow"
	}
	const taintedText = "This conversation has read untrusted content: what the model writes may have been steered by it."
	form := q.Form()
	quick := q.Quick()
	picked := inst.pickedOf(key, form)
	drawForm := func() {
		for qi, fq := range form {
			for range c.Frame(ids.PrepareStr("attention-q-frame-" + key + "-" + strconv.Itoa(qi))).KeepIter() {
				if fq.Header != "" {
					for rt := range c.RichTextLabel(fq.Header) {
						rt.Weak().Italics()
					}
				}
				for rt := range c.RichTextLabel(fq.Text) {
					rt.Italics()
				}
				if !quick {
					continue
				}
				for i, o := range fq.Options {
					text := o.Label
					if o.Description != "" {
						text += " — " + o.Description
					}
					id := ids.PrepareStr("attention-q-opt-" + key + "-" + strconv.Itoa(qi) + "-" + strconv.Itoa(i))
					if fq.Multi {
						// Bound to the pick itself: the value comes back at the
						// next sync, into the variable given here, so it must
						// outlive the frame.
						c.Checkbox(id, picked[qi][i], text).SendRespVal(&picked[qi][i])
						continue
					}
					clicked := picked[qi][i]
					if c.RadioButton(id, c.Atoms().Text(text).Keep(), picked[qi][i]).SendRespVal(&clicked).HasPrimaryClicked() {
						for j := range picked[qi] {
							picked[qi][j] = j == i
						}
					}
				}
			}
		}
	}
	if !quick {
		// No answer is given on the card, so there is no decision to draw:
		// the card says where the form is answered.
		c.Label(head).Wrap().Send()
		if q.Tainted {
			c.Label(taintedText).Wrap().Send()
		}
		drawForm()
		c.Label("This form is answered in its window: Open window shows it.").Wrap().Send()
		return false
	}
	// Answer leads, as the affirmative does in every decision (ADR-0404
	// SD4). Whether Answer is enabled is read before
	// the form draws, so it follows a pick one frame late; the click is
	// checked against the picks after the form has drawn.
	in := decision.Input{
		Ids:      ids,
		ScopeKey: "attention-q-" + key,
		Origin:   decision.OriginRequest,
		Title:    head,
		Form:     drawForm,
		Unframed: true,
		Options: []decision.Option{
			{Key: "answer", Label: "Answer", Role: decision.RoleAffirm,
				Disabled: !q.ValidChoices(choicesOf(picked)),
				Why:      "Answer is off until each question above has a choice."},
			{Key: "skip", Label: "Skip", Role: decision.RoleDecline},
		},
	}
	if q.Tainted {
		in.Notes = []decision.Note{{Text: taintedText, Tone: styletokens.ToneWarning}}
	}
	switch decision.Render(in).Chosen {
	case "answer":
		if choices := choicesOf(picked); q.ValidChoices(choices) {
			decided = inst.q.Decide(key, false, choices)
		}
	case "skip":
		decided = inst.q.Decide(key, true, nil)
	}
	return
}

// pickedOf is the card's picks, shaped to its form.
func (inst *questionCards) pickedOf(key string, form []attention.FormQuestion) (picked [][]bool) {
	if inst.picked == nil {
		inst.picked = make(map[string][][]bool, 4)
	}
	picked = inst.picked[key]
	if len(picked) != len(form) {
		picked = make([][]bool, len(form))
		for i, fq := range form {
			picked[i] = make([]bool, len(fq.Options))
		}
		inst.picked[key] = picked
	}
	return
}

// choicesOf is the picks as the indices Decide takes.
func choicesOf(picked [][]bool) (choices [][]int) {
	choices = make([][]int, len(picked))
	for qi, row := range picked {
		for i, on := range row {
			if on {
				choices[qi] = append(choices[qi], i)
			}
		}
	}
	return
}
