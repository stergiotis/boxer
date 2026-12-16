package chat

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// What the model's server did for a conversation's calls (ADR-0420
// (proposed) §SD5), kept for the Model server view: one record per answered
// call of the conversation, its sub-runs, its title and its summaries, and
// their sums. The records are the window's own, from the replies it got:
// the view reads no other window's calls.

// servedWhoE is whose call a record is.
type servedWhoE uint8

const (
	servedConversation servedWhoE = iota
	servedSubrun
	servedTitle
	servedSummary
	// servedSummaryPart is a part of a summary, asked under a name used
	// once (summariseInParts).
	servedSummaryPart
)

func (inst servedWhoE) String() string {
	switch inst {
	case servedSubrun:
		return "sub-run"
	case servedTitle:
		return "title"
	case servedSummary:
		return "summary"
	case servedSummaryPart:
		return "summary, in parts"
	}
	return "conversation"
}

// servedCall is one answered call.
type servedCall struct {
	at     time.Time
	who    servedWhoE
	lane   string
	prompt int64
	// reread and changed are the model service's count of what the call
	// read again of its name's previous prompt (llm.Response), absent
	// where it could not be told; account is the server's own word.
	reread  option.Option[int64]
	changed option.Option[int64]
	account openaichat.ServerAccount
}

// again is how many tokens the call read again, and whether the server had
// lost the state (the request continued the previous one) or the chat had
// changed the request.
func (inst *servedCall) again() (n int64, lost bool) {
	if inst.reread.Val > 0 {
		return inst.reread.Val, true
	}
	return inst.changed.Val, false
}

// waited is how long the call waited for a place in the server.
func (inst *servedCall) waited() time.Duration {
	return time.Duration(inst.account.QueueMs.Val) * time.Millisecond
}

// holdsState says the call went out under the conversation's own name: a
// call of the conversation or a summary of it.
func (inst *servedCall) holdsState() bool {
	return inst.who == servedConversation || inst.who == servedSummary
}

// notable says the call is worth a line in the view: it read a prompt's
// worth again, had a state given up for it, or waited for a place.
func (inst *servedCall) notable() bool {
	n, _ := inst.again()
	return n >= accountNoteTokens || inst.account.EvictedTokens.Val > 0 || inst.waited() >= accountNoteWait
}

// servedTotals are the sums over a conversation's calls.
type servedTotals struct {
	calls  int
	prompt int64
	// later counts the calls that were not the first under their name,
	// the title's aside: those a server that keeps state could have
	// continued. told counts the calls of which the model service could
	// tell what they read again: none of a server that reports no cached
	// tokens or is sent no name.
	later int
	told  int
	// reread and rereads are the tokens read again, and the calls that
	// read accountNoteTokens or more, where the server had lost the
	// state; changed and changes the same where the request had changed.
	// small and smalls are the calls that read less than that again,
	// whichever the cause: a prompt's end, not a history.
	reread  int64
	rereads int
	changed int64
	changes int
	small   int64
	smalls  int
	// accounts counts the calls the server gave its own account of;
	// gaveUp the calls another state was given up for, gaveUpTokens that
	// state's size, restored the calls it brought a state back for, and
	// waited the time calls waited for a place.
	accounts     int
	gaveUp       int
	gaveUpTokens int64
	restored     int
	waited       time.Duration
}

// servedKeep bounds the records a conversation keeps; the sums cover every
// call.
const servedKeep = 512

// servedLog is a conversation's records, shared by its coordinator and its
// sub-runs' coordinators. A nil log records nothing.
type servedLog struct {
	mu     sync.Mutex
	calls  []servedCall
	totals servedTotals
	// named are the names calls went out under, to tell a name's first
	// call from its later ones.
	named map[string]struct{}
	ver   uint64
}

// note records an answered call that went out under name: the
// conversation's id, or a sub-run's.
func (inst *servedLog) note(who servedWhoE, name string, lane string, res llm.Response) {
	if inst == nil {
		return
	}
	if lane == "" {
		lane = llm.RouteNear
	}
	call := servedCall{at: time.Now(), who: who, lane: lane, prompt: int64(res.InputTokens),
		reread: res.RereadTokens, changed: res.ChangedTokens, account: res.Account}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if len(inst.calls) >= servedKeep {
		inst.calls = append(inst.calls[:0], inst.calls[1:]...)
	}
	inst.calls = append(inst.calls, call)
	t := &inst.totals
	t.calls++
	t.prompt += call.prompt
	if who != servedTitle && who != servedSummaryPart {
		// The title's call and a part's are made once, under a name of
		// their own.
		if _, seen := inst.named[name]; seen {
			t.later++
		} else {
			if inst.named == nil {
				inst.named = make(map[string]struct{})
			}
			inst.named[name] = struct{}{}
		}
	}
	if call.reread.Has || call.changed.Has {
		t.told++
	}
	switch n, lost := call.again(); {
	case n <= 0:
	case n < accountNoteTokens:
		t.small += n
		t.smalls++
	case lost:
		t.reread += n
		t.rereads++
	default:
		t.changed += n
		t.changes++
	}
	if !call.account.IsZero() {
		t.accounts++
		t.waited += call.waited()
		if ev := call.account.EvictedTokens.Val; ev > 0 {
			t.gaveUp++
			t.gaveUpTokens += int64(ev)
		}
		if call.account.Served.Val == openaichat.ServedRestored {
			t.restored++
		}
	}
	inst.ver++
}

// snapshot is a copy of the records and their sums when they changed since
// seen.
func (inst *servedLog) snapshot(seen uint64) (calls []servedCall, totals servedTotals, ver uint64, changed bool) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.ver == seen {
		return nil, servedTotals{}, seen, false
	}
	return append([]servedCall(nil), inst.calls...), inst.totals, inst.ver, true
}

// servedHeadline is the view's first line: the calls, their prompt tokens,
// and the share read again. resumed says the conversation has messages
// from before the window opened it.
func servedHeadline(t servedTotals, resumed bool) string {
	switch {
	case t.calls == 0 && resumed:
		return "No model call since this window opened the conversation. This fills in as the model answers."
	case t.calls == 0:
		return "No model call yet. This fills in as the model answers."
	}
	line := plural(t.calls, "model call") + " · " + tokens(t.prompt) + " prompt tokens"
	again := t.reread + t.changed + t.small
	switch {
	case t.told == 0:
		return line
	case again == 0:
		return line + " · none read again"
	}
	line += " · " + tokens(again) + " read again"
	if t.prompt > 0 {
		line += " (" + strconv.FormatInt((again*100+t.prompt/2)/t.prompt, 10) + "%)"
	}
	return line
}

// servedUntold says why nothing can be told of what was read again, empty
// when it can.
func servedUntold(t servedTotals, named bool) string {
	switch {
	case t.calls == 0 || t.told > 0:
		return ""
	case !named:
		return "What was read again cannot be told: the lane sends its server no name."
	case t.later == 0:
		return "What was read again shows from a conversation's second call."
	}
	return "What was read again cannot be told: the server reports no cached tokens."
}

const (
	tipServedLost    = "The request continued the previous one, and the server read 2,000 tokens or more of it again: it had given the conversation's state up for another call, or could not continue it. Fewer conversations at once, sub-runs on the other lane, or more states on the server avoid it."
	tipServedChanged = "What the server had read was changed, and it read 2,000 tokens or more again: a compaction, a changed tool list, a turn that failed and was taken back, or a message you edited far back. A compaction does this once, by design; many point at a context that is too small for the work."
	tipServedSmall   = "Calls that read less than 2,000 tokens again, whichever the cause: a prompt's end after an edited message, a state the server brought back from a checkpoint, or a server that always reads a prompt's last tokens."
	tipServedGaveUp  = "What the server says of its own work, where it says anything: the calls it gave a state up for, the calls it brought a state back for from where it had kept it, and how long calls waited for a place."
	tipLaneUse       = "A conversation counts while a call of it runs and for five minutes after its last answer; a sub-run while it runs. Other conversations are other chat windows' on this host."
)

// servedLostLine and servedChangedLine are the two causes, each a line.
func servedLostLine(t servedTotals) string {
	if t.rereads == 0 {
		return "State lost: none"
	}
	return "State lost: " + tokens(t.reread) + " tokens in " + plural(t.rereads, "call")
}

func servedChangedLine(t servedTotals) string {
	if t.changes == 0 {
		return "Request changed: none"
	}
	return "Request changed: " + tokens(t.changed) + " tokens in " + plural(t.changes, "call")
}

// servedSmallLine is the calls that read a prompt's end again, empty when
// there were none.
func servedSmallLine(t servedTotals) string {
	if t.smalls == 0 {
		return ""
	}
	return "Under " + tokens(accountNoteTokens) + " a call: " + tokens(t.small) + " tokens in " + plural(t.smalls, "call")
}

// servedServerLine is what the server said over the calls, empty when it
// said nothing.
func servedServerLine(t servedTotals) string {
	if t.accounts == 0 {
		return ""
	}
	line := "The server gave up no state for these calls"
	if t.gaveUp > 0 {
		line = "The server gave up a state for " + plural(t.gaveUp, "call") + " (" + tokens(t.gaveUpTokens) + " tokens)"
	}
	if t.restored > 0 {
		line += " · brought a state back for " + plural(t.restored, "call")
	}
	if t.waited >= time.Second {
		line += " · calls waited " + duration(t.waited) + " for a place"
	}
	return line
}

// servedCallLine is a notable call's line and what the server said of it.
func servedCallLine(call *servedCall) (line string, server string) {
	line = call.who.String()
	if call.lane != llm.RouteNear {
		line += " (" + call.lane + ")"
	}
	line += " · " + tokens(call.prompt) + " in"
	if n, lost := call.again(); n > 0 {
		line += " · " + tokens(n) + " read again, "
		if lost {
			line += "state lost"
		} else {
			line += "request changed"
		}
	}
	a := call.account
	var parts []string
	if a.Served.Has {
		served := a.Served.Val
		if served == openaichat.ServedRestored && a.Source.Has {
			// Where the state came back from, in the server's word.
			served += " from " + a.Source.Val
		}
		parts = append(parts, served)
	}
	if a.Place.Has {
		parts = append(parts, "place "+a.Place.Val)
	}
	if a.EvictedTokens.Val > 0 {
		parts = append(parts, "gave up "+tokens(int64(a.EvictedTokens.Val)))
	}
	if q := call.waited(); q >= accountNoteWait {
		parts = append(parts, "waited "+duration(q))
	}
	if a.ReadMs.Val > 0 && a.ReadTokens.Val >= accountNoteTokens {
		parts = append(parts, "prompt in after "+duration(time.Duration(a.ReadMs.Val)*time.Millisecond))
	}
	if len(parts) > 0 {
		server = "server: " + strings.Join(parts, " · ")
	}
	return
}

// laneRow is one lane as the view draws it.
type laneRow struct {
	id   string
	info laneInfo
}

// laneNamesLine says whether the lane's server is told names.
func laneNamesLine(info laneInfo) string {
	if info.header != "" {
		return "Names: sent in " + info.header
	}
	return "Names: not sent"
}

const tipLaneUnnamed = "A server is told whose state a call continues only where it is local or listed as trusted, and the lane's header is not set to none. Without a name it cannot keep a state by name, and nothing is counted here."

// laneStreamsLine is the lane's calls at once.
func laneStreamsLine(info laneInfo) string {
	if info.streams <= 0 {
		return "Calls at once: no limit set"
	}
	return "Calls at once: " + strconv.Itoa(int(info.streams))
}

// laneStatesLine is how many states the lane's server keeps, and who said
// so. states and source are the service's live answer where there is one.
func laneStatesLine(states int, source string) string {
	switch {
	case states <= 0:
		return "States: not known, so nothing limits sub-runs here"
	case strings.HasPrefix(source, "BOXER_"):
		return "States: " + strconv.Itoa(states) + ", set by " + source
	case source != "":
		return "States: " + strconv.Itoa(states) + ", as the server reports"
	}
	return "States: " + strconv.Itoa(states)
}

// laneUse is who wants a state on the lane now: this conversation, its
// running sub-runs, and other conversations. n is how many they are, and
// over by how many they exceed the lane's states, 0 when they fit or the
// number is not known.
func laneUse(own bool, subruns int, others int, states int) (line string, n int, over int) {
	var parts []string
	n = subruns + others
	if own {
		parts = append(parts, "this conversation")
		n++
	}
	if subruns > 0 {
		parts = append(parts, plural(subruns, "sub-run"))
	}
	if others > 0 {
		parts = append(parts, plural(others, "other conversation"))
	}
	if n == 0 {
		return "In use now: nothing", 0, 0
	}
	line = "In use now: " + strings.Join(parts, ", ")
	if states > 0 {
		line += " — " + strconv.Itoa(n) + " of " + strconv.Itoa(states)
		over = max(n-states, 0)
	}
	return
}

// servedCallsSql reads the conversation's rows of the host's call record,
// its sub-runs' and side calls' included, oldest first.
func servedCallsSql(conversation string) string {
	conv := marshalling.EscapeString(conversation)
	return "-- Every model call of this conversation and of what runs below it, as the\n" +
		"-- host recorded it. reread_tokens: the server had lost the state;\n" +
		"-- changed_tokens: the chat had changed the request; -1: not known.\n" +
		"SELECT at, conversation, route, input_tokens, cached_input_tokens,\n" +
		"       reread_tokens, changed_tokens, served, place, evicted_tokens,\n" +
		"       server_queue_ms, read_tokens, read_ms, answer_ms\n" +
		"FROM keelson('llm_calls')\n" +
		"WHERE conversation = " + conv + " OR startsWith(conversation, concat(" + conv + ", '/'))\n" +
		"ORDER BY at"
}
