package attention

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"iter"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// Questions an app asks the person on a model's behalf wait in the queue
// beside the host's own decisions (ADR-0324 §SD1, §SD5): an app posts one on
// the bus, under the capability ClientCaps declares rather than a task
// grant, polls its status and withdraws it once answered elsewhere.

// ServiceAppId is the identity the attention service holds on the bus.
const ServiceAppId app.AppIdT = "runtime.attention"

const (
	SubjectPrefix   = "runtime.attention."
	SubjectAll      = SubjectPrefix + "*"
	SubjectPost     = SubjectPrefix + "post"
	SubjectStatus   = SubjectPrefix + "status"
	SubjectWithdraw = SubjectPrefix + "withdraw"
)

// Bounds on a posted question: what the host accepts at all, and what a card
// answers in place (ADR-0324 §SD5).
const (
	MaxTextRunes   = 600
	MaxLabelRunes  = 80
	MaxOptions     = 6
	MinQuickChoice = 2
	// MaxFormQuestions is how many questions a form holds, as ask_user
	// allows; a card answers them all.
	MaxFormQuestions = 4
)

// ClientCaps is what an app declares in Manifest.Caps to post questions
// and to read and set its conversations' levels.
func ClientCaps(reason string) (caps []app.SubjectFilter) {
	return []app.SubjectFilter{
		{Pattern: SubjectAll, Direction: app.CapDirectionPub, Reason: reason, Sticky: true},
		{Pattern: SubjectChanged, Direction: app.CapDirectionSub, Reason: reason + " (the levels' changes)", Sticky: true},
	}
}

// QuestionOption is one choice of a question, as the model wrote it.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// FormQuestion is one question of a form after the first.
type FormQuestion struct {
	Header  string           `json:"header,omitempty"`
	Text    string           `json:"text"`
	Options []QuestionOption `json:"options,omitempty"`
	Multi   bool             `json:"multi,omitempty"`
}

// Question is what an app posts: a model's form, its first question here
// and the others in Rest. Everything but Kind, Conversation, Title, Note,
// Truncated and Tainted is the model's text.
type Question struct {
	// Kind is KindQuestion or KindExitApproval.
	Kind         string `json:"kind"`
	Conversation string `json:"conversation,omitempty"`
	// Title is the conversation's title, as the app reports it.
	Title   string           `json:"title,omitempty"`
	Header  string           `json:"header,omitempty"`
	Text    string           `json:"text"`
	Options []QuestionOption `json:"options,omitempty"`
	Multi   bool             `json:"multi,omitempty"`
	// Rest are the form's further questions.
	Rest []FormQuestion `json:"rest,omitempty"`
	// Truncated says the host cut the form to its bounds; the card then
	// opens the window, where the whole form is.
	Truncated bool `json:"truncated,omitempty"`
	// Note is whether an answer needs the person's own words, which a card
	// does not take.
	Note bool `json:"note,omitempty"`
	// Tainted is whether the conversation has read untrusted content.
	Tainted bool `json:"tainted,omitempty"`
}

// Form is the form's questions in order, the first included.
func (inst Question) Form() (qs []FormQuestion) {
	qs = make([]FormQuestion, 0, 1+len(inst.Rest))
	qs = append(qs, FormQuestion{Header: inst.Header, Text: inst.Text, Options: inst.Options, Multi: inst.Multi})
	return append(qs, inst.Rest...)
}

// Quick reports whether a card answers q in place (ADR-0324 §SD5, update of
// 2026-10-12): up to MaxFormQuestions questions, each a single or multiple
// choice among two to six options, none needing the person's own words, and
// nothing cut by the host.
func (inst Question) Quick() bool {
	if inst.Note || inst.Truncated || 1+len(inst.Rest) > MaxFormQuestions {
		return false
	}
	for _, fq := range inst.Form() {
		if len(fq.Options) < MinQuickChoice || len(fq.Options) > MaxOptions {
			return false
		}
	}
	return true
}

// ValidChoices reports whether choices answer q: one entry per question,
// each naming distinct options in range, one for a single choice and at
// least one for a multiple.
func (inst Question) ValidChoices(choices [][]int) bool {
	form := inst.Form()
	if len(choices) != len(form) {
		return false
	}
	for i, fq := range form {
		cs := choices[i]
		if len(cs) == 0 || (!fq.Multi && len(cs) != 1) {
			return false
		}
		seen := make(map[int]bool, len(cs))
		for _, c := range cs {
			if c < 0 || c >= len(fq.Options) || seen[c] {
				return false
			}
			seen[c] = true
		}
	}
	return true
}

// PhaseE is where a posted question stands.
type PhaseE uint8

const (
	PhaseUnspecified PhaseE = iota
	PhaseWaiting
	PhaseAnswered
	PhaseSkipped
	PhaseWithdrawn
	// PhaseGone is a key the service does not know, or not from this sender.
	PhaseGone
)

func (inst PhaseE) String() (s string) {
	switch inst {
	case PhaseWaiting:
		s = "waiting"
	case PhaseAnswered:
		s = "answered"
	case PhaseSkipped:
		s = "skipped"
	case PhaseWithdrawn:
		s = "withdrawn"
	case PhaseGone:
		s = "gone"
	default:
		s = "unspecified"
	}
	return
}

// Answer is a question's state as its app polls it. Choices are, when
// answered, the chosen options' indices per question of the form.
type Answer struct {
	Phase   PhaseE  `json:"phase"`
	Choices [][]int `json:"choices,omitempty"`
}

type posted struct {
	q        Question
	app      app.AppIdT
	instance uint64
	created  time.Time
	answer   Answer
}

// Questions holds the posted questions: a source of the queue. Create it with
// NewQuestions.
type Questions struct {
	mu    sync.Mutex
	items map[string]*posted
	order []string
	flood *Flood
	// presence says which window is in front of the person; nil for none.
	presence *Presence
}

// SetPresence tells the questions what is in front of the person, so one
// asked there does not count as an interruption (ADR-0431 §SD4).
func (inst *Questions) SetPresence(p *Presence) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.presence = p
}

func NewQuestions(flood *Flood) (q *Questions) {
	return &Questions{items: make(map[string]*posted, 8), flood: flood}
}

const questionKeyPrefix = "question/"

var _ SourceI = (*Questions)(nil)

// WaitingItems lists the questions not yet answered.
func (inst *Questions) WaitingItems() iter.Seq[Item] {
	return func(yield func(Item) bool) {
		inst.mu.Lock()
		items := make([]Item, 0, len(inst.order))
		for _, k := range inst.order {
			p := inst.items[k]
			if p.answer.Phase != PhaseWaiting {
				continue
			}
			summary := "a question"
			if p.q.Kind == KindExitApproval {
				summary = "an exit approval"
			}
			if p.q.Title != "" {
				summary += " in " + clip(p.q.Title, 60)
			}
			items = append(items, Item{Key: questionKeyPrefix + k, Kind: p.q.Kind, App: p.app, Instance: p.instance,
				Conversation: p.q.Conversation, Summary: summary, Created: p.created, HasForm: p.instance != 0})
		}
		inst.mu.Unlock()
		for _, it := range items {
			if !yield(it) {
				return
			}
		}
	}
}

// Post admits q from sender through the flood limit, which does not count a
// question asked in the window in front of the person (ADR-0431 §SD4); reason
// is the refusal the model reads.
func (inst *Questions) Post(sender app.AppIdT, instance uint64, q Question, now time.Time) (key string, reason string) {
	if q.Kind != KindQuestion && q.Kind != KindExitApproval {
		return "", "a question's kind is " + KindQuestion + " or " + KindExitApproval
	}
	if q.Text == "" {
		return "", "a question needs its text"
	}
	q.Title = clip(q.Title, MaxLabelRunes)
	q.Text, q.Header, q.Options = clipQuestion(q.Text, q.Header, q.Options, &q.Truncated)
	if len(q.Rest) > MaxFormQuestions-1 {
		q.Rest, q.Truncated = q.Rest[:MaxFormQuestions-1], true
	}
	q.Rest = append([]FormQuestion(nil), q.Rest...)
	for i := range q.Rest {
		fq := &q.Rest[i]
		fq.Text, fq.Header, fq.Options = clipQuestion(fq.Text, fq.Header, fq.Options, &q.Truncated)
	}
	stream := q.Conversation
	if stream == "" {
		stream = string(sender) + "#" + itoa(instance)
	}
	inst.mu.Lock()
	presence := inst.presence
	inst.mu.Unlock()
	if presence.InFront(instance) {
		// Nothing interrupts them: the form is where they are.
	} else if ok, why := inst.flood.Admit(stream, now); !ok {
		return "", "the person is not taking questions now (" + why + "); go on and say what you assumed"
	}
	key = randomKey()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.items[key] = &posted{q: q, app: sender, instance: instance, created: now, answer: Answer{Phase: PhaseWaiting}}
	inst.order = append(inst.order, key)
	return key, ""
}

// clipQuestion bounds one question's text and options; cutting options sets
// truncated.
func clipQuestion(text string, header string, options []QuestionOption, truncated *bool) (string, string, []QuestionOption) {
	if len(options) > MaxOptions {
		options, *truncated = options[:MaxOptions], true
	}
	options = append([]QuestionOption(nil), options...)
	for i := range options {
		options[i].Label, options[i].Description = clip(options[i].Label, MaxLabelRunes), clip(options[i].Description, MaxLabelRunes)
	}
	return clip(text, MaxTextRunes), clip(header, MaxLabelRunes), options
}

// Status is the question's state for its sender; a status read of a settled
// question forgets it.
func (inst *Questions) Status(sender app.AppIdT, instance uint64, key string) (a Answer) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	p := inst.items[key]
	if p == nil || p.app != sender || p.instance != instance {
		return Answer{Phase: PhaseGone}
	}
	if p.answer.Phase != PhaseWaiting {
		inst.forget(key)
	}
	return p.answer
}

// Withdraw takes a question back, answered in its window or abandoned with
// its turn.
func (inst *Questions) Withdraw(sender app.AppIdT, instance uint64, key string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if p := inst.items[key]; p != nil && p.app == sender && p.instance == instance {
		inst.forget(key)
	}
}

func (inst *Questions) forget(key string) {
	delete(inst.items, key)
	for i, k := range inst.order {
		if k == key {
			inst.order = append(inst.order[:i], inst.order[i+1:]...)
			break
		}
	}
}

// Lookup is the question behind an item key, for its card.
func (inst *Questions) Lookup(itemKey string) (q Question, app app.AppIdT, instance uint64, ok bool) {
	key, isQ := cutPrefix(itemKey, questionKeyPrefix)
	if !isQ {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	p := inst.items[key]
	if p == nil || p.answer.Phase != PhaseWaiting {
		return
	}
	return p.q, p.app, p.instance, true
}

// Decide settles a waiting question from its card: an answer with the
// chosen options per question, or a skip. The first answer wins; ok is
// false when the question is no longer waiting or choices do not answer it.
func (inst *Questions) Decide(itemKey string, skip bool, choices [][]int) (ok bool) {
	key, isQ := cutPrefix(itemKey, questionKeyPrefix)
	if !isQ {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	p := inst.items[key]
	if p == nil || p.answer.Phase != PhaseWaiting {
		return
	}
	if skip {
		p.answer = Answer{Phase: PhaseSkipped}
		return true
	}
	if !p.q.Quick() || !p.q.ValidChoices(choices) {
		return
	}
	kept := make([][]int, len(choices))
	for i, cs := range choices {
		kept[i] = append([]int(nil), cs...)
	}
	p.answer = Answer{Phase: PhaseAnswered, Choices: kept}
	return true
}

// OwnsItem reports whether an item key is a posted question's.
func OwnsItem(itemKey string) bool {
	_, ok := cutPrefix(itemKey, questionKeyPrefix)
	return ok
}

// The wire forms.
type wirePost struct {
	V        uint8    `json:"v"`
	Question Question `json:"question"`
}

type wirePostReply struct {
	V      uint8  `json:"v"`
	Ok     bool   `json:"ok"`
	Key    string `json:"key,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type wireKey struct {
	V   uint8  `json:"v"`
	Key string `json:"key"`
}

const wireVersion uint8 = 1

// BusService answers SubjectAll: the questions apps post, the levels they
// read and set, and the notices they report.
type BusService struct {
	q         *Questions
	urgencies *Urgencies
	levels    *Levels
	notices   *Notices
	names     *Names
	client    *inprocbus.Client
	unsub     func()
	log       zerolog.Logger
}

// NewBusService subscribes the service's subjects and announces each change
// of its levels.
func NewBusService(bus *inprocbus.Inst, svc *Service, log zerolog.Logger) (s *BusService, err error) {
	if bus == nil || svc == nil || svc.Questions == nil || svc.Levels == nil {
		err = eh.Errorf("nil bus or service")
		return
	}
	s = &BusService{q: svc.Questions, urgencies: svc.Urgencies, levels: svc.Levels, notices: svc.Notices, names: svc.Names, log: log}
	if s.notices == nil {
		s.notices = NewNotices(svc.Levels)
	}
	s.client = bus.NewClient(ServiceAppId, []app.SubjectFilter{
		{Pattern: SubjectAll, Direction: app.CapDirectionSub, Reason: "attention: serve the person's queue of questions and the levels (ADR-0323, ADR-0324)"},
		{Pattern: SubjectChanged, Direction: app.CapDirectionPub, Reason: "attention: announce a change of the levels (ADR-0323 §SD7)"},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub, Reason: "attention: reply to inboxes"},
	})
	if s.unsub, err = s.client.Subscribe(SubjectAll, s.handle); err != nil {
		_ = s.client.Close()
		err = eh.Errorf("subscribe: %w", err)
		return nil, err
	}
	svc.Levels.SetOnChange(s.announce)
	return
}

func (inst *BusService) Close() {
	if inst.unsub != nil {
		inst.unsub()
	}
	_ = inst.client.Close()
}

func (inst *BusService) handle(msg *app.Msg) {
	if msg.Reply == "" {
		return
	}
	var rep any
	switch msg.Subject {
	case SubjectPost:
		r := wirePostReply{V: wireVersion}
		req, err := buscodec.Decode[wirePost](msg.Payload)
		if err != nil {
			r.Reason = "the question does not decode"
		} else if r.Key, r.Reason = inst.q.Post(msg.Sender, msg.SenderInstance, req.Question, time.Now()); r.Reason == "" {
			r.Ok = true
		}
		rep = r
	case SubjectStatus:
		req, err := buscodec.Decode[wireKey](msg.Payload)
		if err != nil {
			rep = Answer{Phase: PhaseGone}
		} else {
			rep = inst.q.Status(msg.Sender, msg.SenderInstance, req.Key)
		}
	case SubjectWithdraw:
		if req, err := buscodec.Decode[wireKey](msg.Payload); err == nil {
			inst.q.Withdraw(msg.Sender, msg.SenderInstance, req.Key)
		}
		rep = wireKey{V: wireVersion}
	case SubjectLevels:
		rep = inst.levelsReply(msg)
	case SubjectLevelSet:
		rep = inst.levelSet(msg)
	case SubjectName:
		if req, err := buscodec.Decode[wireName](msg.Payload); err == nil {
			inst.names.Set(msg.Sender, req.Conversation, req.Title)
		}
		rep = wireName{V: wireVersion}
	case SubjectNotify, SubjectSeen, SubjectNotices:
		rep = inst.noticesHandle(msg)
	case SubjectUrgent:
		rep = inst.urgentHandle(msg)
	default:
		return
	}
	if err := buscodec.Reply(inst.client.Publish, msg.Reply, rep); err != nil {
		inst.log.Warn().Err(err).Str("subject", msg.Subject).Msg("attention: reply failed")
	}
}

// The client side, for an app holding ClientCaps.

// Post puts q in the person's queue. refused is the host's refusal, in words
// the model can act on.
func Post(ctx context.Context, bus app.BusI, q Question) (key string, refused string, err error) {
	payload, err := buscodec.Encode(wirePost{V: wireVersion, Question: q})
	if err != nil {
		return
	}
	raw, err := bus.Request(ctx, SubjectPost, payload)
	if err != nil {
		err = eh.Errorf("post: %w", err)
		return
	}
	rep, err := buscodec.Decode[wirePostReply](raw)
	if err != nil {
		return
	}
	if !rep.Ok {
		return "", rep.Reason, nil
	}
	return rep.Key, "", nil
}

// Status reads a posted question's state.
func Status(ctx context.Context, bus app.BusI, key string) (a Answer, err error) {
	payload, err := buscodec.Encode(wireKey{V: wireVersion, Key: key})
	if err != nil {
		return
	}
	raw, err := bus.Request(ctx, SubjectStatus, payload)
	if err != nil {
		err = eb.Build().Str("key", key).Errorf("status: %w", err)
		return
	}
	return buscodec.Decode[Answer](raw)
}

// Withdraw takes a posted question back.
func Withdraw(ctx context.Context, bus app.BusI, key string) (err error) {
	payload, err := buscodec.Encode(wireKey{V: wireVersion, Key: key})
	if err != nil {
		return
	}
	if _, err = bus.Request(ctx, SubjectWithdraw, payload); err != nil {
		err = eb.Build().Str("key", key).Errorf("withdraw: %w", err)
	}
	return
}

func randomKey() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
