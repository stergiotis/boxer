package projection

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// churn is a conversation as a chat with apps on drives it: a head of
// system text and tool schemas that the estimator undercounts, four
// snapshot notes told before the first turn and again after every cut,
// and turns that each search, read a page and answer. The provider's
// count is a model of one, stated here: bytesPerToken of text and
// toolTokens a declared tool.
type churn struct {
	c             Constants
	sectionBytes  int
	tools         int
	noteBytes     []int
	bytesPerToken float64
	toolTokens    int64
	// context and percent, when set, have every request take its trigger
	// from the fixed part as it sizes it (Trigger), as the chat does;
	// reserve is what the raise stops short of.
	context int64
	percent int
	reserve int64

	es      []agentrun.Entry
	ord     uint32
	last    Batch
	cuts    []string
	reread  int64
	reqs    int
	peak    int64
	sumReal int64
	// off is, per cut, what the plan expected the cut to leave less what
	// the provider then counted.
	off     []int64
	refused int
}

func (inst *churn) add(e agentrun.Entry) uint32 {
	inst.ord++
	e.Ordinal = inst.ord
	inst.es = append(inst.es, e)
	return e.Ordinal
}

// real is the provider's count of a batch under the model.
func (inst *churn) real(b Batch) int64 {
	var bytes int
	for _, m := range b.Messages {
		bytes += len(m.Content) + len(m.Calls) + len(m.ToolCallId)
	}
	return int64(float64(bytes)/inst.bytesPerToken) + int64(len(b.Messages))*messageHeaderTokens + int64(len(b.Tools))*inst.toolTokens
}

func (inst *churn) notes(turn string) {
	for i, n := range inst.noteBytes {
		inst.add(agentrun.Entry{Kind: agentrun.KindNote, Name: "note" + strconv.Itoa(i), Form: agentrun.FormSnapshot, Body: strings.Repeat("n", n), Turn: turn})
	}
}

// request plans, compacts when the plan says so, and sends: it returns the
// ordinal of the reply entry the caller appends next, whose usage is the
// provider's count of what went out.
func (inst *churn) request(turn string, summaryBytes int) (reported uint32) {
	var tokens int64
	var at uint32
	for i := len(inst.es) - 1; i >= 0; i-- {
		if e := inst.es[i]; e.Kind == agentrun.KindReply {
			if e.Reply != nil {
				tokens, at = int64(e.Reply.InputTokens), e.Ordinal
			}
			break
		}
	}
	if inst.percent > 0 {
		inst.c.TriggerTokens = Trigger(inst.context, inst.percent, Fixed(inst.es, nil, tokens, at), inst.reserve)
	}
	p := PlanCompaction(inst.es, nil, inst.c, tokens, at)
	switch p.Verdict {
	case VerdictElide:
		inst.add(agentrun.Entry{Kind: agentrun.KindCompact, Target: p.Cut, From: p.From, Form: FormElide, Body: p.Elided, Turn: turn})
		inst.notes(turn)
	case VerdictSummarise:
		inst.add(agentrun.Entry{Kind: agentrun.KindCompact, Target: p.Cut, From: p.From, Form: FormSummary, Body: strings.Repeat("s", summaryBytes) + PersonVerbatim(p.Person, inst.c.PinBytes), Turn: turn})
		inst.notes(turn)
	case VerdictRefuse:
		inst.cuts = append(inst.cuts, "refuse")
		inst.refused++
	}
	b := Fold(inst.es, nil)
	size := inst.real(b)
	if p.Verdict == VerdictElide || p.Verdict == VerdictSummarise {
		// What a server that kept the previous request reads again: all
		// after the messages the two requests share from the start.
		shared := 0
		for shared < len(b.Messages) && shared < len(inst.last.Messages) && b.Messages[shared].Content == inst.last.Messages[shared].Content && b.Messages[shared].Calls == inst.last.Messages[shared].Calls {
			shared++
		}
		again := size - inst.real(Batch{Messages: b.Messages[:shared], Tools: b.Tools})
		inst.reread += again
		inst.off = append(inst.off, p.After-size)
		inst.cuts = append(inst.cuts, turn+" "+p.Verdict.String()+"@"+strconv.Itoa(int(p.Cut))+" est "+strconv.FormatInt(p.Estimated, 10)+"→"+strconv.FormatInt(p.After, 10)+" real→"+strconv.FormatInt(size, 10)+" again "+strconv.FormatInt(again, 10))
	}
	inst.last = b
	inst.reqs++
	inst.sumReal += size
	inst.peak = max(inst.peak, size)
	return uint32(size)
}

func (inst *churn) turn(n int, pageBytes int) {
	turn := "t" + strconv.Itoa(n)
	inst.add(agentrun.Entry{Kind: agentrun.KindUser, Role: RoleUser, Body: strings.Repeat("q", 100), Turn: turn})
	for r, result := range []int{1450, pageBytes} {
		in := inst.request(turn, 2949)
		id := turn + "r" + strconv.Itoa(r)
		inst.add(agentrun.Entry{Kind: agentrun.KindReply, Key: id, Role: RoleAssistant, Calls: CallsBody([]openaichat.ToolCall{{Id: id, Name: "read_help", Arguments: `{"app":"chat","doc":"page"}`}}), Turn: turn, Reply: &agentrun.ReplyMeta{InputTokens: in}})
		inst.add(agentrun.Entry{Kind: agentrun.KindOutcome, Key: id + "#0", Name: id, Role: RoleTool, Body: strings.Repeat("x", result), Turn: turn})
	}
	in := inst.request(turn, 2949)
	inst.add(agentrun.Entry{Kind: agentrun.KindReply, Key: turn + "a", Role: RoleAssistant, Body: strings.Repeat("a", 550), Turn: turn, Reply: &agentrun.ReplyMeta{InputTokens: in}})
	inst.add(agentrun.Entry{Kind: agentrun.KindTurn, Turn: turn, Body: "answered"})
}

func newChurn(context int64, mod func(*churn)) *churn {
	c := Constants{KeepTurns: 2, KeepRounds: 2, PinBytes: 4096, ElideMinBytes: 512, SummaryTokens: 1024, TailTokens: 2048, RoundMarginTokens: 1024}
	c.TriggerTokens = context * 70 / 100
	c.TargetTokens = context * 50 / 100
	inst := &churn{c: c, sectionBytes: 10929, tools: 40, noteBytes: []int{6193, 149, 664, 35}, bytesPerToken: 3.8, toolTokens: 225}
	if mod != nil {
		mod(inst)
	}
	inst.add(agentrun.Entry{Kind: agentrun.KindSection, Name: "coordinator", Body: strings.Repeat("s", inst.sectionBytes)})
	names := make([]string, inst.tools)
	for i := range names {
		names[i] = "tool" + strconv.Itoa(i)
	}
	inst.add(agentrun.Entry{Kind: agentrun.KindTools, Tools: &agentrun.ToolCatalog{Names: names}})
	inst.notes("")
	return inst
}

// An elision carries the person's and the model's words and stubs for the
// tool results, and none of the snapshot notes: the act tells those again
// after the cut, so a copy in the elision would be a second, older one,
// and one more at every later cut. The conversation is the shape of a
// drive of 2026-12-14 (ADR-0316 Update 2026-12-14); the provider's count
// is a model, so the test states what the elisions hold and how they
// grow, and no number of compactions.
func TestAnElisionCarriesNoSnapshotNote(t *testing.T) {
	inst := newChurn(32768, nil)
	for i, p := range []int{6525, 8063, 9223, 10751, 3767, 7501, 6500, 8000} {
		inst.turn(i+1, p)
	}
	note := strings.Repeat("n", inst.noteBytes[0])
	var elisions []agentrun.Entry
	for _, e := range inst.es {
		if e.Kind == agentrun.KindCompact && e.Form == FormElide {
			elisions = append(elisions, e)
		}
	}
	require.GreaterOrEqual(t, len(elisions), 2, "the conversation compacts by elision more than once: %v", inst.cuts)
	for _, e := range elisions {
		assert.NotContains(t, e.Body, note, "the elision at %d holds a snapshot note", e.Ordinal)
		assert.NotContains(t, e.Body, "A note from the host:", "the elision at %d holds a note", e.Ordinal)
		assert.Contains(t, e.Body, strings.Repeat("q", 100), "the person's words stay")
	}
	// A rolling elision grows by what the turns between two cuts said,
	// which is far less than one telling of the notes.
	var told int
	for _, n := range inst.noteBytes {
		told += n
	}
	for i := 1; i < len(elisions); i++ {
		assert.Less(t, len(elisions[i].Body)-len(elisions[i-1].Body), told, "the elision at %d grew by a telling of the notes", elisions[i].Ordinal)
	}
	// The notes stand once in the request after a cut: told again, and
	// not carried.
	b := Fold(inst.es, nil)
	var standing int
	for _, m := range b.Messages {
		standing += strings.Count(m.Content, note)
	}
	assert.Equal(t, 1, standing, "the request holds the notes once")
	assert.Empty(t, CheckCompaction(inst.es))
}

// A cut that would take only snapshot notes takes nothing: the act would
// tell them again, and everything kept would be read again for it.
func TestACutThatTakesOnlySnapshotNotesIsNoCompaction(t *testing.T) {
	es := []agentrun.Entry{
		{Ordinal: 1, Kind: agentrun.KindSection, Name: "coordinator", Body: "Work in windows."},
		{Ordinal: 2, Kind: agentrun.KindNote, Name: "apps", Form: agentrun.FormSnapshot, Body: strings.Repeat("n", 4000)},
	}
	es = appendTurn(es, "t1", 0, 0)
	es = appendTurn(es, "t2", 0, 0)
	c := testConstants
	c.TriggerTokens = 300
	p := PlanCompaction(es, nil, c, 0, 0)
	require.GreaterOrEqual(t, p.Estimated, c.TriggerTokens)
	for _, m := range p.Span {
		assert.NotEqual(t, uint32(2), m.Ordinal, "the snapshot note is no part of a span")
	}
	notice := slices.Clone(es)
	notice[1].Form = agentrun.FormNotice
	q := PlanCompaction(notice, nil, c, 0, 0)
	require.NotEmpty(t, q.Span, "a notice is carried: nothing tells it again")
	assert.Equal(t, uint32(2), q.Span[0].Ordinal)
	assert.Contains(t, q.Elided, "A note from the host:")
}

// The plan works from the provider's count for the last request plus its
// own estimate of what came after (ADR-0316 Update 2026-12-14). With a
// head the estimator undercounts by the tool declarations, what the plan
// expects a cut to leave stays within a round's margin of what the
// provider then counts, so a cut that fits is taken and none is refused.
// The provider is the model the conversation states: one near the
// estimator's four bytes a token.
func TestThePlanSizesWhatACutLeaves(t *testing.T) {
	inst := newChurn(32768, nil)
	for i, p := range []int{6525, 8063, 9223, 10751, 3767, 7501, 6500, 8000, 9200, 10700, 3800, 7500} {
		inst.turn(i+1, p)
	}
	require.NotEmpty(t, inst.off, "the conversation compacts")
	assert.Zero(t, inst.refused, "no cut is refused: %v", inst.cuts)
	for i, d := range inst.off {
		assert.Less(t, max(d, -d), inst.c.RoundMarginTokens, "cut %d: the plan was off by %d tokens: %v", i, d, inst.cuts)
	}
	assert.Less(t, inst.peak, inst.c.TriggerTokens+inst.c.RoundMarginTokens, "no request goes out far over the trigger")
}

// Size is what a context meter shows after a cut: the request as it
// stands now, on top of the provider's last report, and so not short by
// what the estimator undercounts in the head.
func TestSizeAfterACutStaysOnTheReport(t *testing.T) {
	inst := newChurn(32768, nil)
	for i, p := range []int{6525, 8063, 9223, 10751} {
		inst.turn(i+1, p)
	}
	require.NotEmpty(t, inst.off, "the conversation compacted")
	var reported int64
	var at uint32
	for _, e := range inst.es {
		if e.Kind == agentrun.KindReply && e.Reply != nil {
			reported, at = int64(e.Reply.InputTokens), e.Ordinal
		}
	}
	b := Fold(inst.es, nil)
	size := Size(inst.es, nil, reported, at)
	real := inst.real(b)
	assert.Less(t, max(size-real, real-size), inst.c.RoundMarginTokens, "the size is near the provider's count: %d against %d", size, real)
	assert.Greater(t, real-Tokens(b), 4*inst.c.RoundMarginTokens, "the estimate alone is far under it: the tool declarations")
	assert.Equal(t, Tokens(b), Size(inst.es, nil, 0, 0), "no report: the estimate")
}

// The trigger is a share of what the fixed part leaves of the context
// (ADR-0316 Update 2026-12-14). In the conversation of the drive, where
// the fixed part is two fifths of a 32,768-token context, that is fewer
// compactions and fewer tokens read again after them than a share of the
// whole context gives, and no request closer to the context's end than
// the reserve. On a context twice the size the two rules compact alike.
func TestTheTriggerIsAShareOfWhatTheFixedPartLeaves(t *testing.T) {
	pages := []int{6525, 8063, 9223, 10751, 3767, 7501, 6500, 8000, 9200, 10700, 3800, 7500, 6500, 8000, 9200, 10700, 3800, 7500, 6500, 8000}
	run := func(context int64, over bool) *churn {
		inst := newChurn(context, func(c *churn) {
			if over {
				c.context, c.percent, c.reserve = context, 70, 4096
			}
		})
		for i, p := range pages {
			inst.turn(i+1, p)
		}
		return inst
	}
	whole, room := run(32768, false), run(32768, true)
	t.Logf("32768: share of the whole context: %d compactions, %d of %d tokens read again, peak %d; of the room: %d, %d of %d, peak %d (trigger %d)",
		len(whole.off), whole.reread, whole.sumReal, whole.peak, len(room.off), room.reread, room.sumReal, room.peak, room.c.TriggerTokens)
	assert.Zero(t, room.refused)
	assert.LessOrEqual(t, 4*len(room.off), 3*len(whole.off), "at least a quarter fewer compactions")
	assert.Less(t, room.reread, whole.reread)
	assert.LessOrEqual(t, room.peak, int64(32768-4096), "the answer keeps its reserve")
	assert.Greater(t, room.c.TriggerTokens, whole.c.TriggerTokens)
	for i, d := range room.off {
		assert.Less(t, max(d, -d), room.c.RoundMarginTokens, "cut %d: the plan was off by %d tokens", i, d)
	}
	wide, wideRoom := run(65536, false), run(65536, true)
	t.Logf("65536: %d and %d compactions, triggers %d and %d", len(wide.off), len(wideRoom.off), wide.c.TriggerTokens, wideRoom.c.TriggerTokens)
	assert.LessOrEqual(t, len(wideRoom.off), len(wide.off))
}

func TestTheTriggerRule(t *testing.T) {
	// No fixed part known: the share of the whole context.
	assert.EqualValues(t, 22937, Trigger(32768, 70, 0, 4096))
	// A fixed part of 13,000: it, plus the share of what it leaves.
	assert.EqualValues(t, 13000+(32768-13000)*70/100, Trigger(32768, 70, 13000, 4096))
	// On a large context a fixed part of that size moves little.
	assert.InDelta(t, 200000*70/100, Trigger(200000, 70, 13000, 4096), 4000)
	// A fixed part that leaves little: the raise stops at the reserve,
	// and the trigger is never under the share of the whole context.
	assert.EqualValues(t, 32768-4096, Trigger(32768, 70, 28000, 4096))
	assert.EqualValues(t, 8192*70/100, Trigger(8192, 70, 2500, 4096), "a context whose share already leaves less than the reserve keeps the share")
	assert.EqualValues(t, 22937, Trigger(32768, 70, 40000, 4096), "a fixed part past the context: the share")
	for _, fixed := range []int64{0, 1000, 13000, 30000} {
		assert.GreaterOrEqual(t, Trigger(32768, 70, fixed, 4096), int64(22937))
	}
}

// Fixed is the system text and the tool declarations: the estimate before
// a provider reported, and after one what the provider counted less the
// estimate of the messages, so the declarations are in it as counted.
func TestTheFixedPartIsAnchoredOnTheReport(t *testing.T) {
	inst := newChurn(32768, nil)
	head := Fold(inst.es[:2], nil)
	assert.Equal(t, Tokens(head), Fixed(inst.es, nil, 0, 0), "no report: the estimate, the notes not in it")
	inst.turn(1, 6525)
	var reported int64
	var at uint32
	for _, e := range inst.es {
		if e.Kind == agentrun.KindReply && e.Reply != nil {
			reported, at = int64(e.Reply.InputTokens), e.Ordinal
		}
	}
	fixed := Fixed(inst.es, nil, reported, at)
	counted := inst.real(head)
	assert.InDelta(t, counted, fixed, 500, "near what the provider counted for the head: %d against %d", fixed, counted)
	assert.Greater(t, fixed-Tokens(head), int64(5000), "the declarations as counted, not as allowed")
}
