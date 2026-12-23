package agentconsole

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/opsdemo"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestThePhaseFollowsTheGrant(t *testing.T) {
	assert.Equal(t, phaseNoGrant, observePhase(false, ""))
	assert.Equal(t, phaseAsking, observePhase(true, ""))
	assert.Equal(t, phaseAsking, observePhase(true, "h"), "a second request is asked while the first grant holds")
	assert.Equal(t, phaseGranted, observePhase(false, "h"))
}

func TestEveryPhaseIsReachable(t *testing.T) {
	m := newPhaseMachine()
	for _, ph := range allPhases[1:] {
		assert.True(t, m.CanReach(phaseNoGrant, ph), ph.String())
	}
}

// The seeded window draws, mirrors its phase and says why nothing is off.
func TestTheWindowDraws(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := tourInit(c.NewWidgetIdStack()).(*App)
	require.NoError(t, inst.Frame(nil))
	assert.Equal(t, phaseGranted, inst.phaseMachine.Current())
	v := inst.viewLocked()
	assert.Empty(t, inst.whyNoCall(&v))
	assert.Equal(t, int64(len(tourRows)-1), inst.shownRow(&v), "the oldest call is selected, and the newest is first")
}

func TestWhatIsMissingIsSaid(t *testing.T) {
	inst := newApp()
	v := inst.viewLocked()
	assert.Equal(t, whyNoWindow, inst.whyNoCall(&v))
	assert.Equal(t, whyNoBus, inst.whyNoRequest(&v))
	inst.windowKey = "2"
	assert.Equal(t, whyNoGrant, inst.whyNoCall(&v))
	inst.asking = true
	v = inst.viewLocked()
	assert.Equal(t, whyAsking, inst.whyNoCall(&v))
}

// Picking an operation fills in its arguments, once its schema is here.
func TestAPickedOperationFillsInItsArguments(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := tourInit(c.NewWidgetIdStack()).(*App)
	schema := inst.cat.schemas["set_note"]
	delete(inst.cat.schemas, "set_note")
	inst.pick("set_note")
	inst.takePickedLocked()
	assert.Equal(t, "{}", inst.args, "the schema is still on its way")
	inst.cat.schemas["set_note"] = schema
	inst.takePickedLocked()
	assert.JSONEq(t, `{"text":""}`, inst.args)
	inst.args = "mine"
	inst.takePickedLocked()
	assert.Equal(t, "mine", inst.args, "what the person writes after that stays")
}

// A repeat of what is known is not an outcome: it would put an old call's
// line over a newer one's.
func TestAPollThatFindsNothingNewIsNoOutcome(t *testing.T) {
	inst := newApp()
	r := &row{key: "k1", op: "set_note", phase: "sent"}
	inst.addRow(r)
	inst.update(r, agent.Outcome{Phase: "proposed"})
	assert.Equal(t, "k1 · set_note · proposed", inst.note)
	inst.setNote("k2 · get_state · completed")
	inst.update(r, agent.Outcome{Phase: "proposed"})
	assert.Equal(t, "k2 · get_state · completed", inst.note)
}

func TestBlankArgumentsFollowTheSchema(t *testing.T) {
	const schema = `{"type":"object","additionalProperties":false,"required":["name","n","mode","tags","on","part"],"properties":{
		"name":{"type":"string","description":"which one"},"n":{"type":"string","pattern":"^-?[0-9]+$"},
		"mode":{"type":"string","enum":["fast","slow"]},"tags":{"type":"array","items":{"type":"string"}},"on":{"type":"boolean"},
		"part":{"type":"object","required":["k"],"properties":{"k":{"type":"integer","minimum":1}}},
		"limit":{"anyOf":[{"type":"number"},{"type":"null"}]}}}`
	assert.JSONEq(t, `{"name":"","n":"0","mode":"fast","tags":[],"on":false,"part":{"k":1}}`, blankArgs(schema))
	assert.Equal(t, "{}", blankArgs("not a schema"))
	lines := argumentLines(schema)
	require.Len(t, lines, 7)
	assert.Contains(t, lines, "name · string — which one")
	assert.Contains(t, lines, "n · integer as text")
	assert.Contains(t, lines, "tags · list of string")
	assert.Equal(t, "limit · number or null · optional", lines[6], "the optional ones come last")
}

// Every operation in this binary gets arguments to start from.
func TestEveryCallableAppHasBlankArguments(t *testing.T) {
	apps := callableApps()
	require.NotEmpty(t, apps)
	assert.Contains(t, func() (ids []app.AppIdT) {
		for _, m := range apps {
			ids = append(ids, m.Id)
		}
		return
	}(), opsdemo.AppId)
	for name, schema := range tourCatalog().schemas {
		_, ok := parseSchema(schema)
		assert.True(t, ok, name)
	}
}
