package launchcfg_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/mdedit/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/kindcheck"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

func TestRoundTripAndKindCheck(t *testing.T) {
	orig := launchcfg.MdeditLaunch{
		Text: "# Title\n\nbody — with a fence:\n\n```sql\nSELECT 1\n```\n",
		Name: "chat 2026-10-03",
		Book: "boxer",
		Path: "reports/summary.md",
	}
	wire, err := buscodec.Encode(orig)
	require.NoError(t, err)
	got, err := buscodec.Decode[launchcfg.MdeditLaunch](wire)
	require.NoError(t, err)
	assert.Equal(t, orig.Text, got.Text)
	assert.Equal(t, orig.Name, got.Name)
	assert.Equal(t, orig.Book, got.Book)
	assert.Equal(t, orig.Path, got.Path)
	assert.NoError(t, kindcheck.Check(launchcfg.Kind, wire))
}
