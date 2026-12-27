package notebook

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// windowAsking is a window over text whose queries a server of the test's
// answers.
func windowAsking(t *testing.T, text string) (inst *App, server *deskServer) {
	t.Helper()
	t.Cleanup(egui2test.Install())
	inst = newApp()
	server = newDeskServer(t)
	inst.run, _ = server.send()
	inst.setDocument(&document{name: "p.md", origin: "test", text: []byte(text), fsys: emptyFS{}, handed: true})
	read(t, inst)
	t.Cleanup(inst.cells.close)
	return
}

// Running one query again and storing keeps what is stored for the others, in
// the snapshot, in an export and in the window that shows them.
func TestStoringAfterAPartialRunKeepsTheOtherResults(t *testing.T) {
	inst, _ := windowAsking(t, deskText)
	var stored []ladingpublish.Request
	inst.publish = func(req ladingpublish.Request) (ladingpublish.Result, error) {
		stored = append(stored, req)
		return ladingpublish.Result{Mount: 0x2a, SnapNanos: 1731500000000000000 + int64(len(stored)), ExpiresNanos: 1734092000000000000}, nil
	}
	store := func() {
		require.NoError(t, inst.startCollect(agentrun.TierGreen))
		storing(t, inst)
		inst.syncDoc()
	}
	require.NoError(t, inst.cells.desk.ask())
	ran(t, inst)
	store()
	queries := queriesOf(inst.nb)
	require.Len(t, inst.nb.Records, len(queries))

	require.NoError(t, inst.cells.desk.ask("alone"))
	ran(t, inst)
	out, err := inst.sealing().seal()
	require.NoError(t, err)
	assert.Len(t, out.nb.Records, len(queries), "an export")

	store()
	require.Len(t, inst.nb.Records, len(queries), "the text")
	assert.Len(t, stored[1].Files, len(stored[0].Files), "the files that go into the snapshot")
	ld := mdnotebook.Load(inst.nb, inst.doc.fsys)
	defer ld.Release()
	assert.Empty(t, mdnotebook.Problems(inst.nb, ld))
	assert.Empty(t, inst.cells.needed)
}
