package ipboundary

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadAllAndSearch(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "example.json"), []byte(`{
		"_source": "https://example.test/colors",
		"_retrieved": "2026-01-01",
		"_note": "fixture",
		"info-500": "#1A2B3C",
		"danger-500": "#ff0000"
	}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("ignored"), 0o600))

	sources, err := LoadAll(dir)
	require.NoError(t, err)
	require.Len(t, sources, 1)
	assert.Equal(t, "example", sources[0].System)
	assert.Equal(t, "https://example.test/colors", sources[0].URL)
	assert.Equal(t, "2026-01-01", sources[0].Date)
	assert.Equal(t, "#1a2b3c", sources[0].Anchors["info-500"])
	assert.NotContains(t, sources[0].Anchors, "_note")

	collisions := Search(map[string]string{
		"semantic.info.default":   "#1a2b3c",
		"neutral.spine.bg_canvas": "#000001",
	}, sources)
	require.Len(t, collisions, 1)
	assert.Equal(t, "semantic.info.default", collisions[0].IDSToken)
	assert.Equal(t, "info-500", collisions[0].SystemToken)
	assert.True(t, collisions[0].RoleMatches)
}

func TestLoadAll_MissingDirErrors(t *testing.T) {
	_, err := LoadAll(filepath.Join(t.TempDir(), "does-not-exist"))
	assert.Error(t, err)
}
