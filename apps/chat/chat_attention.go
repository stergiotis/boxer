package chat

import (
	"context"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
)

// A question the model asks also waits in the host's queue (ADR-0324 §SD1,
// §SD5), so the person sees it from any window and answers a form of
// choices in its card. The form in the window stays; the first answer wins.

// hostQueueI is the host's queue as the asker uses it.
type hostQueueI interface {
	post(q attention.Question) (key string, refused string, err error)
	status(key string) (a attention.Answer, err error)
	withdraw(key string)
}

// busQueue asks over the bus under ctx, the app's (app.ContextOf).
type busQueue struct {
	ctx context.Context
	bus app.BusI
}

func (inst busQueue) post(q attention.Question) (key string, refused string, err error) {
	return attention.Post(inst.ctx, inst.bus, q)
}

func (inst busQueue) status(key string) (a attention.Answer, err error) {
	return attention.Status(inst.ctx, inst.bus, key)
}

func (inst busQueue) withdraw(key string) {
	base := inst.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), 5*time.Second)
	defer cancel()
	_ = attention.Withdraw(ctx, inst.bus, key)
}

// hostAsk is what the host's card shows of a question beyond its text.
type hostAsk struct {
	kind         string
	conversation string
	title        string
	tainted      bool
	// note is whether an answer needs the person's words; its card only
	// opens the window.
	note bool
}

// hostPollInterval is how often the asker reads the host's answer.
const hostPollInterval = 250 * time.Millisecond

// questionOf is qs as the host's card shows it: the whole form, its first
// question in the Question's own fields.
func questionOf(qs []askQuestion, via hostAsk) (q attention.Question) {
	q = attention.Question{Kind: via.kind, Conversation: via.conversation, Title: via.title, Tainted: via.tainted, Note: via.note}
	for i, aq := range qs {
		fq := attention.FormQuestion{Header: aq.Header, Text: aq.Question, Multi: aq.MultiSelect}
		for _, o := range aq.Options {
			fq.Options = append(fq.Options, attention.QuestionOption{Label: o.Label, Description: o.Description})
		}
		if i == 0 {
			q.Header, q.Text, q.Options, q.Multi = fq.Header, fq.Text, fq.Options, fq.Multi
			continue
		}
		q.Rest = append(q.Rest, fq)
	}
	return
}

// replyOf is the host's answer as the model reads it; ok is false while the
// question waits.
func replyOf(qs []askQuestion, a attention.Answer) (r askReply, ok bool) {
	switch a.Phase {
	case attention.PhaseSkipped:
		return askReply{Skipped: true, Then: skippedThen}, true
	case attention.PhaseAnswered:
		if len(qs) == 0 || len(a.Choices) != len(qs) {
			return
		}
		for i, q := range qs {
			ans := askAnswer{Question: q.Question}
			for _, c := range a.Choices[i] {
				if c < 0 || c >= len(q.Options) {
					return askReply{}, false
				}
				ans.Chosen = append(ans.Chosen, askChoice{Label: q.Options[c].Label})
			}
			r.Answers = append(r.Answers, ans)
		}
		return r, true
	}
	return
}

// watchHost posts qs to the host's queue and hands its answer to reply,
// until ctx ends; it withdraws the question when it returns. It posts at once,
// wherever the person is: the host knows whether the window is in front of
// them, and opens no card beside the form then (ADR-0431 §SD1, §SD2). The
// host's refusal is an answer of its own: the model reads why and goes on. A
// host without the queue leaves the question to the window.
func watchHost(ctx context.Context, host hostQueueI, qs []askQuestion, via hostAsk, reply chan<- askReply) {
	send := func(r askReply) {
		select {
		case reply <- r:
		default:
		}
	}
	t := time.NewTicker(hostPollInterval)
	defer t.Stop()
	key, refused, err := host.post(questionOf(qs, via))
	switch {
	case err != nil:
		return
	case refused != "":
		send(askReply{Skipped: true, Then: refused})
		return
	}
	defer host.withdraw(key)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a, serr := host.status(key)
		if serr != nil || a.Phase == attention.PhaseGone || a.Phase == attention.PhaseWithdrawn {
			return
		}
		if r, ok := replyOf(qs, a); ok {
			send(r)
			return
		}
	}
}

// watchHostNotice posts a decision only the window can take to the host's
// queue, whose card raises this window. It withdraws the item when ctx ends:
// the person decided in the window, or the turn was cancelled.
func watchHostNotice(ctx context.Context, host hostQueueI, header string, text string, via hostAsk) {
	if host == nil || via.kind == "" || ctx.Err() != nil {
		return
	}
	via.note = true
	q := questionOf([]askQuestion{{Header: header, Question: text}}, via)
	key, refused, err := host.post(q)
	if err != nil || refused != "" || key == "" {
		return
	}
	defer host.withdraw(key)
	<-ctx.Done()
}

// noticeHost spawns watchHostNotice when a host attention queue is wired,
// returning a cancel function the caller defers once the person decides.
func (inst *coordinator) noticeHost(ctx context.Context, header string, text string) (stop func()) {
	if inst == nil || inst.ask.host == nil {
		return func() {}
	}
	nctx, cancel := context.WithCancel(ctx)
	via := inst.hostAsk(attention.KindQuestion)
	go watchHostNotice(nctx, inst.ask.host, header, text, via)
	return cancel
}

// nameToHost tells the host the conversation's title, so its queue names the
// conversation on what the window did not post itself, such as a request for a
// task (ADR-0431 §SD10).
func (inst *App) nameToHost(conversation string, title string) {
	if inst.bus == nil {
		return
	}
	bus := inst.bus
	inst.offFrame(func(context.Context) {
		if err := attention.Name(inst.ioCtx, bus, conversation, title); err != nil {
			inst.log.Debug().Err(err).Msg("chat: tell the host the conversation's title")
		}
	})
}
