package notebook

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// An agent's run and collection reach the server, so its grant must list
// it; a call of the person's is not asked.
func TestAnAgentsRunNeedsTheServerInItsGrant(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	inst.destination = func() string { return "clickhouse:db.test" }
	var asked atomic.Int64
	inst.run = func(context.Context, string) ([]byte, error) { asked.Add(1); return nil, context.Canceled }
	inst.publish = func(ladingpublish.Request) (ladingpublish.Result, error) { return ladingpublish.Result{}, nil }
	require.NoError(t, inst.openSample("minimal"))
	read(t, inst)
	h := inst.Operations()
	call := func(op string, args any, dests ...string) error {
		raw, err := buscodec.Encode(args)
		require.NoError(t, err)
		_, err = h.ApplyCommand(app.OperationCall{Writer: "task:t1", OnBehalfOf: &app.OnBehalfOf{Task: "t1", Destinations: dests}}, op, raw)
		return err
	}
	for op, args := range map[string]any{opRunLive: RunArgs{}, opCollectNotebook: CollectArgs{Tier: "GREEN"}} {
		var r *app.OperationRefusal
		require.ErrorAs(t, call(op, args, "clickhouse:other"), &r, op)
		assert.Equal(t, []string{"clickhouse:db.test"}, r.Destinations, op)
	}
	assert.Zero(t, inst.cells.runSeq)
	assert.Zero(t, inst.collect.seq)
	assert.Zero(t, asked.Load())
	require.NoError(t, call(opRunLive, RunArgs{}, "clickhouse:db.test"))
	assert.EqualValues(t, 1, inst.cells.runSeq)
	require.NoError(t, CheckRunDestination(app.OperationCall{Writer: "person"}, "clickhouse:db.test", "a run"))
	require.NoError(t, CheckRunDestination(app.OperationCall{OnBehalfOf: &app.OnBehalfOf{Task: "t1"}}, "", "a run"), "no server is named")
	require.NoError(t, inst.Unmount(nil))
}
