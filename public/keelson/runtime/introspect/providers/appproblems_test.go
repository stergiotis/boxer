package providers

import (
	"errors"
	"testing"

	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// The provider lists every registered board's records, and a nil registry
// is an empty table with the same columns rather than an absent one.
func TestAppProblemsProviderReadsRegistry(t *testing.T) {
	empty, err := appProblemsProvider{}.Snapshot(t.Context(), introspect.AllColumns())
	require.NoError(t, err)
	defer empty.Release()
	assert.EqualValues(t, 0, empty.NumRows())

	reg := problems.NewRegistry()
	b := problems.NewBoard("tally", 9, zerolog.Nop())
	reg.Add(b)
	b.Set("conn", problems.Problem{Code: "not_connected", Severity: problems.SeverityWarning, Message: "No server is connected.",
		Cause: errors.New("dial: refused"), Anchor: "sources", Values: []problems.Value{{Key: "host", Value: "db1"}},
		Action: problems.Action{Label: "Connect", Op: "connect"}})

	rec, err := appProblemsProvider{reg: reg}.Snapshot(t.Context(), introspect.AllColumns())
	require.NoError(t, err)
	defer rec.Release()
	require.EqualValues(t, 1, rec.NumRows())
	assert.Equal(t, empty.Schema().String(), rec.Schema().String())
	for col, want := range map[string]string{
		"app_id": "tally", "source": "conn", "code": "not_connected", "severity": "warning", "life": "condition",
		"message": "No server is connected.", "cause": "dial: refused", "anchor": "sources", "action_op": "connect",
	} {
		assert.Equal(t, want, firstString(t, rec, col), col)
	}
	idx := rec.Schema().FieldIndices("instance_key")
	require.Len(t, idx, 1)
	assert.Equal(t, uint64(9), rec.Column(idx[0]).(*array.Uint64).Value(0))
	vals := rec.Column(rec.Schema().FieldIndices("values")[0]).(*array.List)
	assert.Equal(t, "host=db1", vals.ListValues().(*array.String).Value(0))
}
