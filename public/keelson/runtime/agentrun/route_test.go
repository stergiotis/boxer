package agentrun

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A request entry's lane and what chose it (ADR-0410 §SD9) round-trip
// through the ledger entity, and an entry that names no lane writes no
// route component, so its canonical form is the one it had before the
// component existed.
func TestARequestEntrysRouteRoundTrips(t *testing.T) {
	in := Entry{Run: 7, Ordinal: 3, Kind: KindRequest, Key: "c1", Name: "digest", Turn: "t1",
		Request: &RequestMeta{Digest: "d", Messages: 4, Tools: 2, Round: 1, Label: "x", Route: "far", RouteBy: "rule:far-turns", RouteReason: "far clears the call"}}
	ent, err := ledgerEntity(in)
	require.NoError(t, err)
	require.True(t, ent.RouteChoice.Has)
	assert.Equal(t, in.Request, entryOfLedger(ent).Request)

	plain := in
	plain.Request = &RequestMeta{Digest: "d", Messages: 4, Tools: 2, Round: 1, Label: "x"}
	ent, err = ledgerEntity(plain)
	require.NoError(t, err)
	assert.False(t, ent.RouteChoice.Has, "no lane, no component")
	before, err := plain.CanonicalForm()
	require.NoError(t, err)
	withRoute, err := in.CanonicalForm()
	require.NoError(t, err)
	assert.NotEqual(t, before, withRoute, "the lane is committed to by the chain")
	assert.Contains(t, in.RecordBody(), `"route":"far"`)
}
