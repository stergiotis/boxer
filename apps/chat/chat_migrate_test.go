package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
)

func migrationsOf(coord *coordinator) (done []migration, stayed []migration) {
	for _, e := range coord.journalNow().Entries() {
		if m, s, ok := migrationOf(e); ok && s {
			stayed = append(stayed, m)
		} else if ok {
			done = append(done, m)
		}
	}
	return
}

// The forecast the panel states is what the migrating turn then does, and
// the turn records it and hands the line to the window once.
func TestAMigrationDoesWhatItsForecastSaid(t *testing.T) {
	for _, tc := range []struct {
		name  string
		turns int
		prep  prepE
		says  string
	}{{"fits", 1, prepFits, ""}, {"in parts", 10, prepSummarise, "parts first"}} {
		t.Run(tc.name, func(t *testing.T) {
			far := &sizedModel{answerBytes: 16000}
			near := &strictModel{context: compactContext, density: 4}
			coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
			talkOnFar(t, coord, cli, conv, tc.turns)
			f := coord.forecastHistory(llm.RouteNear)
			assert.Equal(t, tc.prep, f.prep)

			_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
			require.NoError(t, err)
			done, stayed := migrationsOf(coord)
			assert.Empty(t, stayed)
			require.Len(t, done, 1)
			m := done[0]
			assert.Equal(t, []string{llm.RouteFar, llm.RouteNear, "big", "small", laneByPerson, "CLEAR"}, []string{m.From, m.To, m.FromModel, m.ToModel, m.By, m.Tier})
			assert.Contains(t, m.Prepared, tc.says)
			if tc.says == "" {
				assert.Empty(t, m.Prepared)
			} else {
				assert.InDelta(t, near.parts, f.parts, 1, "the forecast is made without the message still to be written")
			}
			assert.True(t, strings.HasPrefix(m.line(), "Migrated to near (small) — you chose it"), m.line())
			require.NotNil(t, coord.takeMigrated())
			assert.Nil(t, coord.takeMigrated())

			_, err = runTurn(context.Background(), cli, coord, conv.request("more"), nil)
			require.NoError(t, err)
			done, _ = migrationsOf(coord)
			assert.Len(t, done, 1, "a turn on the same lane migrates nothing")
		})
	}
}

// A preparation that fails leaves the lane, the pin and the record of where
// the conversation is as they were, for a resume too.
func TestAFailedPreparationLeavesTheConversationWhereItWas(t *testing.T) {
	far := &sizedModel{answerBytes: 16000}
	near := &strictModel{context: compactContext, density: 4, failPart: 1}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 10)
	_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	var failed *notMigratedError
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, llm.RouteFar, failed.Pin)
	assert.Contains(t, failureReason(err), "was not migrated to near and stays on far: its history")
	assert.Contains(t, failureReason(err), "the summariser failed")
	assert.Equal(t, llm.RouteFar, coord.laneNow())
	assert.Equal(t, llm.RouteFar, coord.lanePinNow())
	assert.Contains(t, coord.laneReadout(), "lane far")
	assert.Nil(t, coord.takeMigrated(), "no line for a migration that was not made")
	for _, r := range near.taken {
		assert.Equal(t, summariserPartsNote, r.Messages[0].Content, "the turn itself was not sent")
	}

	entries := coord.journalNow().Entries()
	assert.Equal(t, llm.RouteFar, lastLaneOf(entries), "though the latest request went to near")
	pin, decided := lanePinOf(entries)
	assert.True(t, decided)
	assert.Equal(t, llm.RouteFar, pin)

	out, err := runTurn(context.Background(), cli, coord, conv.request("go on"), nil)
	require.NoError(t, err)
	assert.NotEmpty(t, out.final.Content)
	done, stayed := migrationsOf(coord)
	assert.Empty(t, done)
	assert.Len(t, stayed, 1)
}

// A resumed conversation knows the lane it was on, so its first turn under
// another pin migrates it, and the rebuilt transcript has the line above the
// message that began the turn.
func TestAResumedConversationMigratesAndItsLineIsRebuilt(t *testing.T) {
	far := &sizedModel{answerBytes: 100}
	near := &sizedModel{answerBytes: 100}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 1)
	coord.resumeLane(lastLaneOf(coord.journalNow().Entries()), llm.RouteFar)
	coord.setLanePin(llm.RouteNear)
	_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.NoError(t, err)

	var kinds []string
	for _, e := range transcriptOf(coord.journalNow().Entries()) {
		switch {
		case e.speaker == speakerTool:
			kinds = append(kinds, e.text)
		case e.speaker == speakerUser:
			kinds = append(kinds, "you: "+e.text)
		default:
			kinds = append(kinds, "model")
		}
	}
	assert.Equal(t, []string{"you: question 0", "model", "Migrated to near (small) — you chose it", "you: and now?", "model"}, kinds)
}

func TestTheModelIsNotToldOfAMigration(t *testing.T) {
	far := &sizedModel{answerBytes: 100}
	near := &sizedModel{answerBytes: 100}
	coord, cli, conv := sizedLanesRig(t, near, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 1)
	_, err := runTurn(context.Background(), cli, coord, conv.request("and now?"), nil)
	require.NoError(t, err)
	_, err = runTurn(context.Background(), cli, coord, conv.request("more"), nil)
	require.NoError(t, err)
	require.Len(t, near.seen, 2)
	for _, r := range near.seen {
		for _, m := range r.Messages {
			assert.NotContains(t, strings.ToLower(m.Content), "migrat")
		}
	}
}

// migrateApp is a window over two lanes whose conversation is on far.
func migrateApp(t *testing.T) (inst *App) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	far := &sizedModel{answerBytes: 100}
	coord, cli, conv := sizedLanesRig(t, &sizedModel{answerBytes: 100}, compactContext, far, 8*compactContext)
	talkOnFar(t, coord, cli, conv, 1)
	inst = newApp()
	inst.conv, inst.coord, inst.lanePin, inst.answered = conv, coord, llm.RouteFar, true
	conv.started, conv.coord = true, coord
	conv.entries = []entry{{speaker: speakerUser, text: "question 0"}, {speaker: speakerModel, text: "answer"}}
	free := []llm.AdmissionE{llm.AdmissionFree, llm.AdmissionFree, llm.AdmissionAsks, llm.AdmissionRefused, llm.AdmissionRefused}
	inst.model = llm.Description{Configured: true, Model: "small", Local: true, Lanes: []llm.LaneDescription{
		{Id: llm.RouteNear, Configured: true, Model: "small", EndpointHost: "127.0.0.1", Local: true, ContextTokens: compactContext,
			Admits: llm.LaneAdmissions{Ordinary: make([]llm.AdmissionE, 5), Confined: make([]llm.AdmissionE, 5)}},
		{Id: llm.RouteFar, Configured: true, Model: "big", EndpointHost: "far.example.net", ContextTokens: 8 * compactContext,
			Admits: llm.LaneAdmissions{Ordinary: free}}}}
	for i := range inst.model.Lanes[0].Admits.Ordinary {
		inst.model.Lanes[0].Admits.Ordinary[i], inst.model.Lanes[0].Admits.Confined[i] = llm.AdmissionFree, llm.AdmissionFree
	}
	coord.setLanes(inst.model)
	inst.turnChip = inst.newTurnChip()
	return
}

func keysOf(in decision.Input) (keys []string) {
	for _, o := range in.Options {
		keys = append(keys, o.Key)
	}
	return
}

func TestThePanelOffersWhatTheTurnAllows(t *testing.T) {
	inst := migrateApp(t)
	frame := func() {
		inst.render()
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	frame()
	to, why, offered := inst.migrationOffer()
	require.True(t, offered)
	assert.Empty(t, why)
	require.Equal(t, llm.RouteNear, to)

	inst.openMigrate(to)
	frame()
	in := inst.migrateInput(inst.migrating)
	require.NoError(t, in.Validate())
	assert.Equal(t, []string{"migrate", "cancel"}, keysOf(in))
	said := strings.Join(in.Follows, "\n")
	assert.Contains(t, said, "near — may receive this conversation (on this machine)")
	assert.Contains(t, said, "it fits.")
	assert.Contains(t, said, "What far.example.net has received stays there.")

	// A running turn.
	inst.pending = &pendingTurn{}
	in = inst.migrateInput(inst.migrating)
	require.NoError(t, in.Validate())
	assert.Equal(t, []string{"migrate", "stop", "cancel"}, keysOf(in))
	inst.pending = nil

	// A turn that was not answered.
	inst.conv.entries[0].failed = true
	in = inst.migrateInput(inst.migrating)
	require.NoError(t, in.Validate())
	assert.Equal(t, []string{"resend", "migrate", "cancel"}, keysOf(in))
	inst.conv.entries[0].failed = false
	frame()

	// Chosen: the person's pin, the line that says so, and the way back.
	inst.answerMigrate(inst.migrating, "migrate")
	assert.Equal(t, llm.RouteNear, inst.lanePin)
	assert.Nil(t, inst.migrating)
	from, to, pending := inst.pendingMigration()
	assert.True(t, pending)
	assert.Equal(t, []string{llm.RouteFar, llm.RouteNear}, []string{from, to})
	frame()
	inst.lanePin = inst.coord.stoodPinNow()
	_, _, pending = inst.pendingMigration()
	assert.False(t, pending)
	frame()
}

// A lane that may not receive the content is named and cannot be chosen,
// and the badge says the same.
func TestALaneThatMayNotReceiveTheConversationIsNotOffered(t *testing.T) {
	inst := migrateApp(t)
	inst.coord.mu.Lock()
	inst.coord.confined = true
	inst.coord.mu.Unlock()
	a := &migrateAsk{conversation: inst.conv.id, from: llm.RouteNear, to: llm.RouteFar}
	in := inst.migrateInput(a)
	require.NoError(t, in.Validate())
	assert.True(t, in.Options[0].Disabled)
	assert.Equal(t, "far may not receive this conversation.", in.Options[0].Why)
	tip := tierTip(inst.coord.labelFacts(), inst.coord.lanesNow())
	assert.Contains(t, tip, "far — may not receive this conversation: it is confined")
	assert.Contains(t, tip, "near — may receive this conversation (on this machine)")

	info := laneInfo{admits: inst.model.Lanes[1].Admits}
	assert.Equal(t, "far — asks you first: the content is TLP:AMBER", admissionLine(llm.RouteFar, info, agentrun.TierAmber, false))
	assert.Equal(t, llm.AdmissionRefused, laneInfo{}.admission(agentrun.TierClear, true), "an older service: the sealed wall is known")
}

func TestAMigrationIsOfferedOnlyWhereThereIsAChoice(t *testing.T) {
	inst := migrateApp(t)
	inst.preset = &Preset{Lane: llm.RouteFar}
	_, why, offered := inst.migrationOffer()
	assert.True(t, offered)
	assert.Equal(t, tipMigrateFixed, why)
	inst.preset = nil
	inst.conv.started = false
	_, why, _ = inst.migrationOffer()
	assert.Equal(t, tipMigrateNot, why)
	inst.model.Lanes[1].Configured = false
	_, _, offered = inst.migrationOffer()
	assert.False(t, offered, "one lane")
}

// The line lands above the message whose turn migrated, and what the person
// had seen stays what they had seen.
func TestTheLineLandsAboveItsMessage(t *testing.T) {
	inst := migrateApp(t)
	inst.conv.entries = append(inst.conv.entries, entry{speaker: speakerUser, text: "and now?"})
	inst.looked.to, inst.looked.mark = 3, -1
	inst.coord.mu.Lock()
	inst.coord.migrated = &migration{From: llm.RouteFar, To: llm.RouteNear, Why: "you chose it"}
	inst.coord.mu.Unlock()
	inst.landMigration(1)
	require.Len(t, inst.conv.entries, 4)
	assert.Equal(t, "Migrated to near — you chose it", inst.conv.entries[2].text)
	assert.Equal(t, "and now?", inst.conv.entries[3].text)
	assert.Equal(t, 4, inst.looked.to)
	assert.Equal(t, -1, inst.looked.mark)
}
