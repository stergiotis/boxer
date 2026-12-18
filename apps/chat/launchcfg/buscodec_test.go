package launchcfg_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/kindcheck"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

func TestRoundTripAndKindCheck(t *testing.T) {
	orig := launchcfg.ChatLaunch{Draft: "Why did these fail?", Text: "# Alerts\n\n```json\n{\"a\": 1}\n```\n", TextName: "alerts.md", Lane: "near"}
	wire, err := buscodec.Encode(orig)
	require.NoError(t, err)
	got, err := buscodec.Decode[launchcfg.ChatLaunch](wire)
	require.NoError(t, err)
	assert.Equal(t, orig.Draft, got.Draft)
	assert.Equal(t, orig.Text, got.Text)
	assert.Equal(t, orig.TextName, got.TextName)
	assert.Equal(t, orig.Lane, got.Lane)
	assert.NoError(t, kindcheck.Check(launchcfg.Kind, wire))
}

func TestOnlyTheDraftIsRequired(t *testing.T) {
	wire, err := buscodec.Encode(launchcfg.ChatLaunch{Draft: "hello"})
	require.NoError(t, err)
	got, err := buscodec.Decode[launchcfg.ChatLaunch](wire)
	require.NoError(t, err)
	assert.Equal(t, "hello", got.Draft)
	assert.Empty(t, got.Text)
	assert.Empty(t, got.Lane)
}
