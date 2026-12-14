package play

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/keelson/data/passreg"
	passregdefaults "github.com/stergiotis/boxer/public/keelson/data/passreg/defaults"
)

// TestASendStageSendsWhatAPlayClientSends holds the stage a sender with a
// connection of its own applies (ADR-0425) to the one a play client
// applies: the same registry over the same server's column lists makes the
// same text of a statement, whichever of the two is asked.
func TestASendStageSendsWhatAPlayClientSends(t *testing.T) {
	url, probes := schemaEndpoint(t, schemaWithSymbol)
	reg := passreg.NewRegistry()
	require.NoError(t, passregdefaults.RegisterStandard(reg))
	require.NoError(t, RegisterPasses(reg))

	client := NewClient(ClientConfig{URL: url}, nil)
	client.passes = reg
	installLeewayNameResolution(client)

	stage := NewSendStageOf(reg, ColumnNamesOver(chclient.New(chclient.Config{URL: url + "/", User: "default"}, nil), map[string]string{"readonly": "2"}))

	for _, statement := range []string{
		"SELECT k, v FROM src ORDER BY k",
		"SELECT number > 1 ? 'a' : 'b', [1, 2][1], number::String FROM numbers(3)",
		"SELECT gloss(bytes, 'gloss/bytes'), gloss(a + b, 'gloss/bytes', 'label', 'sum') FROM src",
		"SELECT `symbol:value`, count() AS n FROM facts GROUP BY 1",
		"SELECT descriptiveStatistics(v) FROM src",
		"WITH big AS (SELECT * FROM src WHERE v > 1) SELECT count() AS n FROM big",
	} {
		want, _ := client.buildResidual(statement)
		got, skipped := stage.Rewrite(statement)
		assert.Equal(t, want, got, statement)
		assert.Empty(t, skipped, statement)
		assert.NotEqual(t, statement, got, "the stage canonicalises: %s", statement)
	}
	assert.Positive(t, probes.Load())

	// The handle is resolved against the server's columns, by both.
	got, _ := stage.Rewrite("SELECT `symbol:value` FROM facts")
	assert.Contains(t, got, "tv:symbol:value:val:s:124::I:0::data")

	// A step that fails is passed over and named, and the text goes on as
	// the steps before left it.
	got, skipped := stage.Rewrite("SELECT gloss(bytes, 'no-such-type') FROM src")
	assert.Contains(t, got, "gloss")
	require.Len(t, skipped, 1)
	assert.Contains(t, skipped[0], "GlossExpand: ")

	// Without column lists the late-bound steps are left out, as for a
	// play client that has no endpoint to ask.
	offline := NewSendStageOf(reg, nil)
	got, skipped = offline.Rewrite("SELECT `symbol:value` FROM facts")
	assert.Contains(t, got, "symbol:value")
	assert.NotContains(t, got, "tv:symbol")
	assert.Empty(t, skipped)
}

// A function a person calls for a result is expanded before the leeway
// column names are resolved, so it reads a handle as written and mints a
// name that holds the handle; the column it reads is then resolved to the
// stored one. With the canonicalising pass ahead of both, the minted name
// does not carry that pass's quoting either.
func TestTheStageMintsShortNamesOverStoredColumns(t *testing.T) {
	url, _ := schemaEndpoint(t, schemaWithSymbol)
	reg := passreg.NewRegistry()
	require.NoError(t, passregdefaults.RegisterStandard(reg))
	require.NoError(t, RegisterPasses(reg))
	stage := NewSendStageOf(reg, ColumnNamesOver(chclient.New(chclient.Config{URL: url + "/", User: "default"}, nil), nil))
	const stored = `"tv:symbol:value:val:s:124::I:0::data"`

	got, skipped := stage.Rewrite("SELECT gloss(`symbol:value`, 'gloss/bytes') FROM facts")
	require.Empty(t, skipped)
	assert.Contains(t, got, stored+` AS "symbol:value@gloss/bytes"`, got)

	got, skipped = stage.Rewrite("SELECT gloss(length(`symbol:value`) > 1 ? 1 : 0, 'gloss/bytes') FROM facts")
	require.Empty(t, skipped)
	assert.Contains(t, got, `AS "if(length(symbol:value) > 1, 1, 0)@gloss/bytes"`, got)
	assert.Contains(t, got, `"length"(`+stored+`)`, got)

	got, skipped = stage.Rewrite("SELECT descriptiveStatistics(`symbol:value`) FROM facts")
	require.Empty(t, skipped)
	assert.Contains(t, got, `'symbol:value' AS series, count(`+stored+`) AS n`, got)
}
