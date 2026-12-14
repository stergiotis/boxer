package launchcfg_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/notebookcreator/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/kindcheck"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

func TestRoundTripAndKindCheck(t *testing.T) {
	orig := launchcfg.NotebookDraft{Text: "# Report\n\n```sql\nSELECT 1 AS one\n```\n^one\n", Name: "report", History: `[{"n":1}]`}
	wire, err := buscodec.Encode(orig)
	require.NoError(t, err)
	got, err := buscodec.Decode[launchcfg.NotebookDraft](wire)
	require.NoError(t, err)
	assert.Equal(t, orig.Text, got.Text)
	assert.Equal(t, orig.Name, got.Name)
	assert.Equal(t, orig.History, got.History)
	assert.NoError(t, kindcheck.Check(launchcfg.Kind, wire))

	bare, err := buscodec.Encode(launchcfg.NotebookDraft{})
	require.NoError(t, err)
	got, err = buscodec.Decode[launchcfg.NotebookDraft](bare)
	require.NoError(t, err)
	assert.Empty(t, got.Text)
	assert.Empty(t, got.History)
}
