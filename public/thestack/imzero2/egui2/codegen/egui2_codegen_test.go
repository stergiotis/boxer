package codegen

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOverwriteCodeAtMarker_MissingMarkerReturnsError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.rs")
	require.NoError(t, os.WriteFile(p, []byte("fn main() {}\n"), 0o644))

	found, err := overwriteCodeAtMarker([]string{p}, "//MISSING_MARKER", "fn generated() {}")
	require.Error(t, err)
	assert.Empty(t, found)
	got, rerr := os.ReadFile(p)
	require.NoError(t, rerr)
	assert.Equal(t, "fn main() {}\n", string(got), "original file must remain untouched on error")
}

func TestOverwriteCodeAtMarker_ReplacesBlockAtomically(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.rs")
	const marker = "//TEST_MARKER"
	orig := "fn before() {}\n" + marker + "\n/*--------------------- " + marker + " -----------------------*/\nold()\n/*===================== " + marker + " =======================*/\nfn after() {}\n"
	require.NoError(t, os.WriteFile(p, []byte(orig), 0o644))

	found, err := overwriteCodeAtMarker([]string{p}, marker, "new_code()")
	require.NoError(t, err)
	assert.Equal(t, p, found)

	got, rerr := os.ReadFile(p)
	require.NoError(t, rerr)
	s := string(got)
	assert.Contains(t, s, "fn before() {}")
	assert.Contains(t, s, "new_code()")
	assert.NotContains(t, s, "old()")
	assert.Contains(t, s, "fn after() {}")

	// No stray temp files left behind.
	entries, derr := os.ReadDir(dir)
	require.NoError(t, derr)
	assert.Len(t, entries, 1)
}

func TestWriteFileFormated_SyntaxErrorFailsWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "broken.go")
	err := writeFileFormated(p, "package broken\nfunc ((( {\n")
	require.Error(t, err)
	_, statErr := os.Stat(p)
	assert.True(t, os.IsNotExist(statErr), "invalid Go source must not be written")
}

func TestWriteFileFormated_ValidSourceWritten(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ok.go")
	err := writeFileFormated(p, "package ok\nvar   x=1\n")
	require.NoError(t, err)
	got, rerr := os.ReadFile(p)
	require.NoError(t, rerr)
	assert.Equal(t, "package ok\n\nvar x = 1\n", string(got))
}
