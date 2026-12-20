package chat

import (
	"context"
	"encoding/json/v2"
	"strconv"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
)

// Questions: with the toggle on, the model may ask the person structured
// questions through ask_user, a tool of the app's own. It reaches no other
// window, so it needs no grant: the call waits inside the turn for the form
// drawn in the transcript, and the person's answer is the call's result.
// Nothing here touches the UI; chat_ask_render.go draws the form.

// QuestionsSeed turns Questions on in a new window (ADR-0009 seed
// variable).
var QuestionsSeed = env.NewBool(env.Spec{
	Name:        "BOXER_CHAT_QUESTIONS",
	Default:     "false",
	Description: "turn on Questions in a new chat window: the model may ask the person structured questions as an inline form (ask_user); for scenes and demos",
	Category:    env.CategoryE("boxer-chat"),
})

const (
	maxAskQuestions = 4
	minAskOptions   = 2
	maxAskOptions   = 6
	// maxHeaderRunes bounds a question's header as shown.
	maxHeaderRunes = 16
)

type askOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type askQuestion struct {
	Question    string      `json:"question"`
	Header      string      `json:"header,omitempty"`
	MultiSelect bool        `json:"multi_select,omitempty"`
	Options     []askOption `json:"options"`
	// Buttons draws a single choice as one button per option, answered on
	// the click: for the harness's own yes-or-no questions, which need no
	// note and no answer of the person's own. Never the model's to set.
	Buttons bool `json:"-"`
	// RequiredNoteFor names an option label that requires a non-empty note
	// (or Other text) before the form can be submitted; NoteHint customises
	// the note placeholder for that question. Never the model's to set.
	RequiredNoteFor string `json:"-"`
	NoteHint        string `json:"-"`
}

// parseQuestions reads ask_user's arguments; reason, when not empty, says
// what is wrong with them, for the model to fix.
func parseQuestions(args map[string]any) (qs []askQuestion, reason string) {
	raw, has := args["questions"]
	if !has {
		return nil, "ask_user takes questions, a list of 1 to " + strconv.Itoa(maxAskQuestions)
	}
	b, err := json.Marshal(raw)
	if err == nil {
		err = json.Unmarshal(b, &qs)
	}
	if err != nil {
		return nil, "questions do not fit the schema: " + err.Error()
	}
	if len(qs) < 1 || len(qs) > maxAskQuestions {
		return nil, "ask 1 to " + strconv.Itoa(maxAskQuestions) + " questions in one call, not " + strconv.Itoa(len(qs))
	}
	for i := range qs {
		q := &qs[i]
		where := "question " + strconv.Itoa(i+1)
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" {
			return nil, where + " has no text"
		}
		q.Header = cleanHeader(q.Header)
		if len(q.Options) < minAskOptions || len(q.Options) > maxAskOptions {
			return nil, where + " needs " + strconv.Itoa(minAskOptions) + " to " + strconv.Itoa(maxAskOptions) + " options, not " + strconv.Itoa(len(q.Options))
		}
		seen := make(map[string]bool, len(q.Options))
		for j := range q.Options {
			o := &q.Options[j]
			o.Label, o.Description = strings.TrimSpace(o.Label), strings.TrimSpace(o.Description)
			switch {
			case o.Label == "":
				return nil, where + ", option " + strconv.Itoa(j+1) + " has no label"
			case seen[o.Label]:
				return nil, where + " has the option " + strconv.Quote(o.Label) + " twice"
			}
			seen[o.Label] = true
		}
	}
	return
}

// cleanHeader is a header as shown: one line, at most maxHeaderRunes.
func cleanHeader(s string) (h string) {
	h = strings.Join(strings.Fields(s), " ")
	if r := []rune(h); len(r) > maxHeaderRunes {
		h = string(r[:maxHeaderRunes-1]) + "…"
	}
	return
}

// askChoice is one chosen option and the person's note on it.
type askChoice struct {
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
}

type askAnswer struct {
	Question string      `json:"question"`
	Chosen   []askChoice `json:"chosen"`
	// Other is an answer the person wrote instead of, or beside, the options.
	Other string `json:"other,omitempty"`
}

// askReply is what the model reads of ask_user.
type askReply struct {
	Answers []askAnswer `json:"answers,omitempty"`
	Skipped bool        `json:"skipped,omitempty"`
	Then    string      `json:"then,omitempty"`
}

const skippedThen = "the person skipped these questions: go on with your best judgement and say what you assumed"

// openAsk is a question waiting for the person. questions and reply are
// fixed when it is made; form is the render goroutine's alone.
type openAsk struct {
	seq       uint64
	questions []askQuestion
	reply     chan askReply
	form      askForm
}

// asker hands a question from the turn's goroutine to the render goroutine
// and the answer back. One turn runs at a time and its tool calls run in
// order, so at most one question is open.
type asker struct {
	mu   sync.Mutex
	open *openAsk
	seq  uint64
	// host is the host's queue the question also waits in (ADR-0324,
	// proposed); nil asks in the window alone.
	host hostQueueI
	// clock, when set, counts the time a question waited as time the turn
	// did not work (chat_stops_turn.go).
	clock *heldClock
	// focused says the chat's window has the person's focus; while it does
	// the question is the window's alone, and it goes to the host's queue
	// once the person looks elsewhere. nil posts at once.
	focused func() bool
}

// askVia shows qs and waits for the answer, or for the turn to end. When via
// names a kind the question is also in the host's queue, as via describes it. The first answer, from the window or the card,
// wins; the host's flood limit refusing it answers at once (ADR-0324 §SD6).
// The window's form shows first: the host is asked off this goroutine.
func (inst *asker) askVia(ctx context.Context, qs []askQuestion, via hostAsk) (r askReply, err error) {
	// Room for an answer from each surface: the second is never read, and
	// neither sender blocks.
	o := &openAsk{questions: qs, reply: make(chan askReply, 2), form: newAskForm(qs)}
	if inst.clock != nil {
		inst.clock.enter()
		defer inst.clock.leave()
	}
	if inst.host != nil && via.kind != "" {
		hctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go watchHost(hctx, inst.host, qs, via, inst.focused, o.reply)
	}
	inst.mu.Lock()
	inst.seq++
	o.seq = inst.seq
	inst.open = o
	inst.mu.Unlock()
	defer func() {
		inst.mu.Lock()
		if inst.open == o {
			inst.open = nil
		}
		inst.mu.Unlock()
	}()
	select {
	case r = <-o.reply:
	case <-ctx.Done():
		err = ctx.Err()
	}
	return
}

// current is the open question, nil when none is.
func (inst *asker) current() (o *openAsk) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.open
}

// askUser runs one ask_user call.
func (inst *coordinator) askUser(ctx context.Context, args map[string]any) (content string, activity string) {
	qs, reason := parseQuestions(args)
	if reason != "" {
		return "error: " + reason, "ask_user: " + reason
	}
	r, err := inst.ask.askVia(ctx, qs, inst.hostAsk(attention.KindQuestion))
	if err != nil {
		return "error: the question was withdrawn: " + err.Error(), "question withdrawn"
	}
	b, _ := json.Marshal(r)
	return string(b), askActivity(qs, r)
}

// askActivity is the transcript's line for an answered ask_user: each
// question by its header, and what the person chose.
func askActivity(qs []askQuestion, r askReply) (s string) {
	if r.Skipped {
		return "asked " + plural(len(qs), "question") + " · skipped"
	}
	parts := make([]string, 0, len(r.Answers))
	for i, a := range r.Answers {
		name := a.Question
		if i < len(qs) && qs[i].Header != "" {
			name = qs[i].Header
		}
		picks := make([]string, 0, len(a.Chosen)+1)
		for _, c := range a.Chosen {
			p := c.Label
			if c.Note != "" {
				p += " (" + c.Note + ")"
			}
			picks = append(picks, p)
		}
		if a.Other != "" {
			picks = append(picks, "“"+a.Other+"”")
		}
		parts = append(parts, name+": "+strings.Join(picks, ", "))
	}
	return "asked " + plural(len(qs), "question") + " · " + strings.Join(parts, "; ")
}

func plural(n int, noun string) (s string) {
	s = strconv.Itoa(n) + " " + noun
	if n != 1 {
		s += "s"
	}
	return
}

// askForm is the person's side of an open question: per question, which
// options are chosen and the note on each, and the answer of their own.
type askForm struct {
	chosen [][]bool
	notes  [][]string
	other  []string
	// single is the chosen option of a single-choice question, -1 for none;
	// chosen mirrors it.
	single []int
	// incomplete is set by a Submit that left a question unanswered.
	incomplete bool
	sent       bool
}

func newAskForm(qs []askQuestion) (f askForm) {
	f = askForm{chosen: make([][]bool, len(qs)), notes: make([][]string, len(qs)), other: make([]string, len(qs)), single: make([]int, len(qs))}
	for i, q := range qs {
		f.chosen[i], f.notes[i], f.single[i] = make([]bool, len(q.Options)), make([]string, len(q.Options)), -1
	}
	return
}

// reply is the form as the model reads it; ok is false while a question
// has neither a chosen option nor an answer of the person's own.
func (inst *askForm) reply(qs []askQuestion) (r askReply, ok bool) {
	ok = true
	for i, q := range qs {
		a := askAnswer{Question: q.Question, Chosen: []askChoice{}, Other: strings.TrimSpace(inst.other[i])}
		for j, o := range q.Options {
			if inst.chosen[i][j] {
				a.Chosen = append(a.Chosen, askChoice{Label: o.Label, Note: strings.TrimSpace(inst.notes[i][j])})
			}
		}
		if len(a.Chosen) == 0 && a.Other == "" {
			ok = false
		}
		r.Answers = append(r.Answers, a)
	}
	return
}

// missingRequiredNote reports whether a chosen option marked RequiredNoteFor
// lacks a justification note (or Other text) in the UI form.
func (inst *askForm) missingRequiredNote(qs []askQuestion) bool {
	for i, q := range qs {
		if q.RequiredNoteFor == "" || strings.TrimSpace(inst.other[i]) != "" {
			continue
		}
		for j, o := range q.Options {
			if inst.chosen[i][j] && o.Label == q.RequiredNoteFor && strings.TrimSpace(inst.notes[i][j]) == "" {
				return true
			}
		}
	}
	return false
}

// submit sends the form once it answers every question.
// choose answers question i with option j, as a click on its button does.
func (inst *openAsk) choose(i int, j int) {
	if inst.form.sent || i >= len(inst.form.chosen) || j >= len(inst.form.chosen[i]) {
		return
	}
	for k := range inst.form.chosen[i] {
		inst.form.chosen[i][k] = k == j
	}
	inst.form.single[i] = j
	inst.submit()
}

func (inst *openAsk) submit() {
	if inst.form.sent {
		return
	}
	r, ok := inst.form.reply(inst.questions)
	if !ok {
		inst.form.incomplete = true
		return
	}
	inst.form.sent = true
	inst.reply <- r
}

// skip answers that the person chose not to.
func (inst *openAsk) skip() {
	if inst.form.sent {
		return
	}
	inst.form.sent = true
	inst.reply <- askReply{Skipped: true, Then: skippedThen}
}
