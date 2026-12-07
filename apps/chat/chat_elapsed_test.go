package chat

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

func TestTheElapsedNoteReadsInTheStepsUnit(t *testing.T) {
	assert.Equal(t, "You have been working on this turn for 6 minutes.", elapsedNote(6*time.Minute+40*time.Second, 5*time.Minute))
	assert.Equal(t, "You have been working on this turn for 1 minute.", elapsedNote(90*time.Second, time.Minute))
	assert.Equal(t, "You have been working on this turn for 125 minutes.", elapsedNote(125*time.Minute, 30*time.Minute))
	assert.Equal(t, "You have been working on this turn for 45 seconds.", elapsedNote(45*time.Second+300*time.Millisecond, 30*time.Second))
}

func TestStepsOfWorkingTime(t *testing.T) {
	assert.Equal(t, 0, elapsedSteps(4*time.Minute+59*time.Second, 5*time.Minute))
	assert.Equal(t, 1, elapsedSteps(5*time.Minute, 5*time.Minute))
	assert.Equal(t, 2, elapsedSteps(14*time.Minute, 5*time.Minute))
	assert.Equal(t, 0, elapsedSteps(time.Hour, 0), "no step, nothing to tell")
	assert.Equal(t, 0, elapsedSteps(-time.Second, time.Minute))
}

// The step is the profile's: off leaves the fingerprint as it was, set it
// names the step, and a step under a second is refused.
func TestTheElapsedStepIsALimitOfTheProfile(t *testing.T) {
	p := defaultProfile()
	require.Zero(t, p.ElapsedStep, "off unless the host sets it")
	off := p.Fingerprint()
	p.ElapsedStep = 5 * time.Minute
	require.NoError(t, p.Validate())
	five := p.Fingerprint()
	assert.NotEqual(t, off, five)
	p.ElapsedStep = 10 * time.Minute
	assert.NotEqual(t, five, p.Fingerprint())
	assert.Equal(t, "10m0s", p.fields()["elapsed_step"])
	p.ElapsedStep = 0
	assert.Equal(t, off, p.Fingerprint())
	p.ElapsedStep = 10 * time.Millisecond
	assert.Error(t, p.Validate())
	p.ElapsedStep = -time.Minute
	assert.Error(t, p.Validate())
}

// agingModel is a scripted model whose call number n finds the running turn
// older by age[n]: the turn's time passes while the model works.
type agingModel struct {
	*scriptedModel
	coord *coordinator
	age   []time.Duration
	calls int
}

func (inst *agingModel) Complete(ctx context.Context, req openaichat.CompletionRequest) (openaichat.CompletionResponse, error) {
	if inst.calls < len(inst.age) && inst.coord != nil {
		st := &inst.coord.stops
		st.mu.Lock()
		st.started = st.started.Add(-inst.age[inst.calls])
		st.mu.Unlock()
	}
	inst.calls++
	return inst.scriptedModel.Complete(ctx, req)
}

// elapsedRig is questionsRig over any model.
func elapsedRig(t *testing.T, model openaichat.ClientI) (coord *coordinator, cli *llm.Client, req llm.Request) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := llm.NewService(context.Background(), bus, zerolog.Nop(), llm.Config{Journal: llm.AcceptAnyJournal{}, Endpoint: "http://127.0.0.1:1234/v1", Model: "m", Client: model})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	chatBus := bus.NewClient(ManifestId, manifest.Caps)
	cli = llm.NewClient(chatBus)
	cli.Timeout = 10 * time.Second
	conv := newConversation()
	coord = newCoordinator(agent.NewClient(chatBus), nil, conv.id)
	coord.offer(false, true)
	req = conv.request("write me the report")
	req.Messages = append([]openaichat.Message{{Role: openaichat.ChatRoleSystem, Content: systemPrompt(false, true)}}, req.Messages...)
	return
}

// elapsedNotes are the notes of the turn's duration in a request, with the
// index each stands at.
func elapsedNotes(req openaichat.CompletionRequest) (texts []string, at []int) {
	for i, m := range req.Messages {
		if m.Role == openaichat.ChatRoleSystem && strings.HasPrefix(m.Content, "You have been working on this turn for ") {
			texts, at = append(texts, m.Content), append(at, i)
		}
	}
	return
}

// A turn is told its duration each time another step of working time has
// passed, at the start of the round that follows, and not in between; a
// note stays where it was written.
func TestATurnIsToldItsDurationAtEachStep(t *testing.T) {
	p := defaultProfile()
	p.ElapsedStep = 5 * time.Minute
	setProfileForTest(t, p)
	scripted := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		toolCall("a2", "no_such_tool", `{}`),
		toolCall("a3", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}
	// The turn is 6 minutes old after the first call, 8 after the second
	// and 11 after the third.
	model := &agingModel{scriptedModel: scripted, age: []time.Duration{6 * time.Minute, 2 * time.Minute, 3 * time.Minute}}
	coord, cli, req := elapsedRig(t, model)
	model.coord = coord
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, "Here is the report.", res.final.Content)
	require.Len(t, scripted.seen, 4)
	texts, _ := elapsedNotes(scripted.seen[0])
	assert.Empty(t, texts, "nothing to tell at the turn's start")
	texts, first := elapsedNotes(scripted.seen[1])
	require.Equal(t, []string{"You have been working on this turn for 6 minutes."}, texts)
	assert.Equal(t, len(scripted.seen[1].Messages)-1, first[0], "after the round's tool result")
	texts, at := elapsedNotes(scripted.seen[2])
	assert.Equal(t, []string{"You have been working on this turn for 6 minutes."}, texts, "8 minutes is no new step")
	assert.Equal(t, first, at, "the note stays where it was written")
	texts, at = elapsedNotes(scripted.seen[3])
	assert.Equal(t, []string{"You have been working on this turn for 6 minutes.", "You have been working on this turn for 11 minutes."}, texts)
	assert.Equal(t, first[0], at[0])
}

// Without a step the model is told nothing, however long the turn takes.
func TestWithoutAStepNoDurationIsTold(t *testing.T) {
	scripted := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}
	model := &agingModel{scriptedModel: scripted, age: []time.Duration{time.Hour}}
	coord, cli, req := elapsedRig(t, model)
	model.coord = coord
	_, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Len(t, scripted.seen, 2)
	texts, _ := elapsedNotes(scripted.seen[1])
	assert.Empty(t, texts)
	for _, e := range coord.journalNow().Entries() {
		assert.NotEqual(t, elapsedNoteName, e.Name)
	}
}

// The time a turn waited on the person is not working time.
func TestTimeWaitedOnThePersonIsNotTold(t *testing.T) {
	coord := &coordinator{}
	coord.stops.started = time.Now().Add(-10 * time.Minute)
	coord.stops.clock.total = 7 * time.Minute
	working := coord.workingNow()
	assert.GreaterOrEqual(t, working, 3*time.Minute)
	assert.Less(t, working, 4*time.Minute)
	assert.Zero(t, (&coordinator{}).workingNow(), "no turn has started")
}

func TestTheNoteOfABudgetSaysWhatIsLeft(t *testing.T) {
	b := 45 * time.Minute
	assert.Equal(t, "You have been working on this turn for 6 minutes of the 45 minutes it may take; 38 minutes are left.", usageNote(6*time.Minute+40*time.Second, 2*time.Minute, b, false))
	assert.Equal(t, "You have been working on this turn for 41 minutes of the 45 minutes it may take; 4 minutes are left. Finish what you are doing and give your answer now.", usageNote(41*time.Minute, 2*time.Minute, b, true))
	assert.Equal(t, "You have been working on this turn for 44 minutes of the 45 minutes it may take; less than a minute is left. Finish what you are doing and give your answer now.", usageNote(44*time.Minute+30*time.Second, 0, b, true))
	assert.Equal(t, "You have been working on this turn for 47 minutes: the 45 minutes it may take are used up. Give your answer now.", usageNote(47*time.Minute, 2*time.Minute, b, true))
	assert.Equal(t, "You have been working on this turn for 89 seconds of the 90 seconds it may take; 1 second is left.", usageNote(89*time.Second, 10*time.Second, 90*time.Second, false))
	assert.Equal(t, elapsedNote(6*time.Minute, time.Minute), usageNote(6*time.Minute, time.Minute, 0, false), "no budget, the plain note")
	assert.False(t, answerDue(40*time.Minute, b))
	assert.True(t, answerDue(40*time.Minute+30*time.Second, b), "the last tenth")
	assert.False(t, answerDue(time.Hour, 0), "no budget, nothing due")
}

func TestTheNoteATurnStartsWith(t *testing.T) {
	now := time.Date(2026, 12, 5, 17, 4, 30, 0, time.FixedZone("", 3600))
	assert.Empty(t, turnTimeNote(now, time.Hour, tellTerms{budget: 0, step: time.Minute, clock: false}, 0), "neither clock nor budget")
	assert.Equal(t, "It is Saturday, 5 December 2026, 17:04 (UTC+01:00).", turnTimeNote(now, 20*time.Second, tellTerms{budget: 0, step: 0, clock: true}, 0))
	assert.Equal(t, "It is Saturday, 5 December 2026, 17:04 (UTC+01:00). The turn before this one ended 3 h 12 min ago.", turnTimeNote(now, 3*time.Hour+12*time.Minute, tellTerms{budget: 0, step: 0, clock: true}, 0))
	assert.Equal(t, "This turn may take 45 minutes of working time.", turnTimeNote(now, 0, tellTerms{budget: 45 * time.Minute, step: 0, clock: false}, 0))
	assert.Equal(t, "This turn may take 45 minutes of working time. You are told how much of it is used as you work. Do not guess how long you have worked: go by these figures.", turnTimeNote(now, 0, tellTerms{budget: 45 * time.Minute, step: 2 * time.Minute, clock: false}, 0))
	assert.Equal(t, "It is Saturday, 5 December 2026, 17:04 (UTC+01:00). This turn may take 45 minutes of working time. You are told how much of it is used as you work, and read_clock tells you at any time. Do not guess how long you have worked: go by these figures.", turnTimeNote(now, 0, tellTerms{budget: 45 * time.Minute, step: 2 * time.Minute, clock: true}, 0))
}

// The budget is the profile's: off leaves the fingerprint as it was, set it
// names the budget, and one under a second is refused.
func TestTheTurnBudgetIsALimitOfTheProfile(t *testing.T) {
	p := defaultProfile()
	require.Zero(t, p.TurnBudget, "off unless the host sets it")
	off := p.Fingerprint()
	p.TurnBudget = 45 * time.Minute
	require.NoError(t, p.Validate())
	set := p.Fingerprint()
	assert.NotEqual(t, off, set)
	p.TurnBudget = 30 * time.Minute
	assert.NotEqual(t, set, p.Fingerprint())
	assert.Equal(t, "30m0s", p.fields()["turn_budget"])
	p.TurnBudget = 0
	assert.Equal(t, off, p.Fingerprint())
	p.TurnBudget = 10 * time.Millisecond
	assert.Error(t, p.Validate())
}

// timeNotesOf are a request's system messages that begin with one of the
// prefixes, in order.
func timeNotesOf(req openaichat.CompletionRequest, prefixes ...string) (texts []string) {
	for _, m := range req.Messages {
		if m.Role != openaichat.ChatRoleSystem {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(m.Content, p) {
				texts = append(texts, m.Content)
				break
			}
		}
	}
	return
}

// A turn with a budget is told it at its start, what is left at each step,
// and once that the answer is due, though no step has passed since.
func TestATurnIsToldItsBudgetAndWhenTheAnswerIsDue(t *testing.T) {
	p := defaultProfile()
	p.ElapsedStep, p.TurnBudget = 5*time.Minute, 20*time.Minute
	setProfileForTest(t, p)
	scripted := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		toolCall("a2", "no_such_tool", `{}`),
		toolCall("a3", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}
	// The turn is 6 minutes old after the first call, 18.5 after the second
	// and 19 after the third.
	model := &agingModel{scriptedModel: scripted, age: []time.Duration{6 * time.Minute, 12*time.Minute + 30*time.Second, 30 * time.Second}}
	coord, cli, req := elapsedRig(t, model)
	model.coord = coord
	_, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Len(t, scripted.seen, 4)
	const opens, works = "This turn may take ", "You have been working on this turn for "
	assert.Equal(t, []string{"This turn may take 20 minutes of working time. You are told how much of it is used as you work. Do not guess how long you have worked: go by these figures."},
		timeNotesOf(scripted.seen[0], opens, works), "the budget, before the first model call")
	assert.Equal(t, []string{"You have been working on this turn for 6 minutes of the 20 minutes it may take; 13 minutes are left."}, timeNotesOf(scripted.seen[1], works))
	third := timeNotesOf(scripted.seen[2], works)
	require.Len(t, third, 2)
	assert.Equal(t, "You have been working on this turn for 18 minutes of the 20 minutes it may take; 1 minute is left. Finish what you are doing and give your answer now.", third[1])
	assert.Equal(t, third, timeNotesOf(scripted.seen[3], works), "told once that the answer is due")
	assert.Len(t, timeNotesOf(scripted.seen[3], opens), 1, "the starting note is written once")
}

// The time since the turn before is counted from that turn's last entry;
// the run's first turn has none before it.
func TestTheTimeSinceTheTurnBefore(t *testing.T) {
	ctx := context.Background()
	w, err := agentrun.Open(ctx, agentrun.NewMemStore(), agentrun.Run{Conversation: "c", OwnerApp: string(ManifestId), Coordinator: "1"})
	require.NoError(t, err)
	_, err = w.Append(ctx, agentrun.Entry{Kind: agentrun.KindNote, Name: "n", Body: "first", Turn: "t1"})
	require.NoError(t, err)
	now := time.Now()
	assert.Zero(t, sinceTurnBefore(w, "t1", now.Add(time.Hour)), "the first turn")
	assert.Zero(t, sinceTurnBefore(nil, "t2", now))
	_, err = w.Append(ctx, agentrun.Entry{Kind: agentrun.KindNote, Name: "n", Body: "second", Turn: "t2"})
	require.NoError(t, err)
	gap := sinceTurnBefore(w, "t2", now.Add(3*time.Hour))
	assert.GreaterOrEqual(t, gap, 3*time.Hour-time.Minute)
	assert.Less(t, gap, 3*time.Hour+time.Minute)
}

func TestTheNoteOfTheRounds(t *testing.T) {
	assert.Equal(t, "You have used 50 of this turn's 200 rounds of tool calls; 150 are left.", roundsNote(50, 200))
	assert.Equal(t, "You have used 199 of this turn's 200 rounds of tool calls; 1 is left.", roundsNote(199, 200))
	assert.False(t, roundsDue(179, 200))
	assert.True(t, roundsDue(180, 200), "the last tenth")
	assert.False(t, roundsDue(7, 8), "a limit under ten has no last tenth")
	assert.Equal(t, 0, roundSteps(24, 25))
	assert.Equal(t, 3, roundSteps(75, 25))
	assert.Equal(t, 0, roundSteps(75, 0), "no step, nothing to tell")
	rounds := tellTerms{roundsStep: 25}
	assert.Equal(t, "You have used 50 of this turn's 200 rounds of tool calls; 150 are left.", budgetsNote(time.Hour, rounds, 50, 200), "rounds alone, no time")
	assert.Equal(t, "You have used 180 of this turn's 200 rounds of tool calls; 20 are left. Finish what you are doing and give your answer now.", budgetsNote(0, rounds, 180, 200))
	both := tellTerms{step: time.Minute, budget: 45 * time.Minute, roundsStep: 25}
	assert.Equal(t, "You have been working on this turn for 6 minutes of the 45 minutes it may take; 39 minutes are left. You have used 50 of this turn's 200 rounds of tool calls; 150 are left.", budgetsNote(6*time.Minute, both, 50, 200))
	assert.Equal(t, "You have been working on this turn for 6 minutes of the 45 minutes it may take; 39 minutes are left. You have used 190 of this turn's 200 rounds of tool calls; 10 are left. Finish what you are doing and give your answer now.", budgetsNote(6*time.Minute, both, 190, 200))
	assert.Equal(t, "You have been working on this turn for 42 minutes of the 45 minutes it may take; 3 minutes are left. Finish what you are doing and give your answer now. You have used 190 of this turn's 200 rounds of tool calls; 10 are left.", budgetsNote(42*time.Minute, both, 190, 200), "said once")
	assert.Equal(t, usageNote(6*time.Minute, time.Minute, 45*time.Minute, false), budgetsNote(6*time.Minute, tellTerms{step: time.Minute, budget: 45 * time.Minute}, 50, 200), "no step in rounds, the note of time alone")
	now := time.Date(2026, 12, 5, 17, 4, 30, 0, time.FixedZone("", 3600))
	assert.Equal(t, "This turn may take 200 rounds of tool calls. You are told how many of them are used as you work.", turnTimeNote(now, 0, rounds, 200))
	assert.Equal(t, "It is Saturday, 5 December 2026, 17:04 (UTC+01:00). This turn may take 45 minutes of working time and 200 rounds of tool calls. You are told how much of each is used as you work, and read_clock tells you at any time. Do not guess how long you have worked: go by these figures.",
		turnTimeNote(now, 0, tellTerms{step: time.Minute, budget: 45 * time.Minute, roundsStep: 25, clock: true}, 200))
}

// The step in rounds is the profile's: off leaves the fingerprint as it
// was.
func TestTheRoundsStepIsALimitOfTheProfile(t *testing.T) {
	p := defaultProfile()
	require.Zero(t, p.RoundsStep, "off unless the host sets it")
	off := p.Fingerprint()
	p.RoundsStep = 25
	require.NoError(t, p.Validate())
	assert.NotEqual(t, off, p.Fingerprint())
	assert.Equal(t, "25", p.fields()["rounds_step"])
	p.RoundsStep = 0
	assert.Equal(t, off, p.Fingerprint())
	p.RoundsStep = -1
	assert.Error(t, p.Validate())
}

// A turn with a step in rounds is told its limit at its start and its
// rounds at each step, and nothing of time where no time is told.
func TestATurnIsToldItsRounds(t *testing.T) {
	p := defaultProfile()
	p.RoundsStep = 2
	setProfileForTest(t, p)
	scripted := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("a1", "no_such_tool", `{}`),
		toolCall("a2", "no_such_tool", `{}`),
		toolCall("a3", "no_such_tool", `{}`),
		{Content: "Here is the report.", FinishReason: "stop"},
	}}
	coord, cli, req := elapsedRig(t, scripted)
	limit := coord.roundLimit()
	_, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Len(t, scripted.seen, 4)
	const opens, used = "This turn may take ", "You have used "
	n := strconv.Itoa(limit)
	assert.Equal(t, []string{"This turn may take " + n + " rounds of tool calls. You are told how many of them are used as you work."}, timeNotesOf(scripted.seen[0], opens, used))
	assert.Empty(t, timeNotesOf(scripted.seen[1], used), "one round is no step")
	assert.Equal(t, []string{"You have used 2 of this turn's " + n + " rounds of tool calls; " + strconv.Itoa(limit-2) + " are left."}, timeNotesOf(scripted.seen[2], used))
	assert.Len(t, timeNotesOf(scripted.seen[3], used), 1, "three rounds are no second step")
}
