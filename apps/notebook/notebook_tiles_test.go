package notebook

import (
	"context"
	"errors"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/httpegress"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
)

// fetchBus keeps the last fetch asked for and answers none.
type fetchBus struct {
	subject string
	payload []byte
}

func (inst *fetchBus) Publish(string, []byte) error { return nil }
func (inst *fetchBus) Subscribe(string, app.MsgHandlerFunc) (func(), error) {
	return func() {}, nil
}
func (inst *fetchBus) Request(_ context.Context, subject string, payload []byte) ([]byte, error) {
	inst.subject, inst.payload = subject, payload
	return nil, errors.New("no service here")
}

// fetchedFor fetches a tile as a map would and says whose task it was for.
func fetchedFor(t *testing.T, inst *App, bus *fetchBus) (task string) {
	t.Helper()
	_, err := inst.tiles.Get(context.Background(), "http://tiles.example/1/0/0.png")
	require.Error(t, err)
	require.Equal(t, httpegress.Subject(basemap.Destination), bus.subject)
	var req struct {
		Task string `json:"obo_task"`
	}
	require.NoError(t, cbor.Unmarshal(bus.payload, &req))
	return req.Task
}

// Tiles say where a map looks, so the ones under what an agent wrote or
// opened are fetched as its task's work until the person takes the notebook
// over by running it or opening another; editing a cell does not.
func TestTilesUnderAnAgentsMapAreItsTasksWork(t *testing.T) {
	inst, h := minimalOpen(t)
	bus := &fetchBus{}
	inst.tiles = basemap.NewTiles(bus, "test")
	apply := func(call app.OperationCall, op string, args any) {
		t.Helper()
		raw, err := buscodec.Encode(args)
		require.NoError(t, err)
		_, err = h.ApplyCommand(call, op, raw)
		require.NoError(t, err)
		read(t, inst)
	}
	agent := app.OperationCall{Writer: "task:t", OnBehalfOf: &app.OnBehalfOf{Task: "t", Epoch: 1, Call: "c"}}
	person := app.OperationCall{}
	assert.Empty(t, fetchedFor(t, inst, bus), "the person's own window")

	apply(agent, opInsertCell, InsertCellArgs{Kind: "record", Name: "alone", Text: "SELECT 1 AS x"})
	assert.Equal(t, "t", fetchedFor(t, inst, bus))
	apply(person, opInsertCell, InsertCellArgs{Kind: "prose", Text: "Said by the person."})
	assert.Equal(t, "t", fetchedFor(t, inst, bus), "an edit of one cell takes nothing over")
	apply(app.OperationCall{Writer: "task:t"}, opOpenSample, OpenSampleArgs{Name: "minimal"})
	assert.Equal(t, "t", fetchedFor(t, inst, bus), "a task's call without its context clears nothing")
	apply(person, opOpenSample, OpenSampleArgs{Name: "minimal"})
	assert.Empty(t, fetchedFor(t, inst, bus))

	apply(agent, opOpenSample, OpenSampleArgs{Name: "minimal"})
	assert.Equal(t, "t", fetchedFor(t, inst, bus))
	inst.run = func(context.Context, string) ([]byte, error) { return nil, errors.New("no server") }
	apply(person, opRunLive, RunArgs{Queries: []string{"readings"}})
	assert.Empty(t, fetchedFor(t, inst, bus), "the person's run is theirs")
}

// The window may ask for what it draws maps over.
func TestTheManifestDeclaresTheBasemap(t *testing.T) {
	assert.Contains(t, manifest.Caps, basemap.ClientCaps("notebook: basemap tiles under a cell drawn on a map")[0])
}
