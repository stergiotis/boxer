package codeview

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The registry is package-global and has no removal, so every test
// registers names of its own.

func TestRegisterLanguageRefusals(t *testing.T) {
	h := func(src string) []ColourSpan { return nil }
	assert.Error(t, RegisterLanguage(nil, h), "no names")
	assert.Error(t, RegisterLanguage([]string{"refusal-a"}, nil), "no highlighter")
	assert.Error(t, RegisterLanguage([]string{" "}, h), "an empty name")
	assert.Error(t, RegisterLanguage([]string{"refusal-b", "SQL"}, h), "a built-in name, in any case")
	assert.Error(t, RegisterLanguage([]string{"refusal-c", "Refusal-C"}, h), "a name twice in one call")
	assert.False(t, HasLanguage("refusal-b"), "a refused call registers none of its names")
	assert.False(t, HasLanguage("refusal-c"))

	require.NoError(t, RegisterLanguage([]string{"refusal-d"}, h))
	assert.Error(t, RegisterLanguage([]string{"refusal-e", " REFUSAL-D "}, h), "a name already registered")
	assert.False(t, HasLanguage("refusal-e"))
}

func TestPrepareLanguageLooksUpBuiltinAndRegistered(t *testing.T) {
	memo.reset()

	_, ok := PrepareLanguage("lookup-none", "x")
	assert.False(t, ok, "an unknown language is not highlighted")

	sqlJob, ok := PrepareLanguage(" SQL ", sampleSQL)
	require.True(t, ok)
	assert.Equal(t, contentOf(PrepareSql(sampleSQL)), contentOf(sqlJob), "a built-in name is the built-in highlighter")

	calls := 0
	red := internRgb(200, 0, 0)
	require.NoError(t, RegisterLanguage([]string{"lookup-a", "lookup-alias"}, func(src string) []ColourSpan {
		calls++
		return []ColourSpan{{Start: -3, End: 2, Colour: red}, {Start: 4, End: 4, Colour: red}, {Start: 3, End: 99, Colour: red}}
	}))
	assert.True(t, HasLanguage("Lookup-A"))

	first, ok := PrepareLanguage("Lookup-A", "abcdef")
	require.True(t, ok)
	again, ok := PrepareLanguage("lookup-a", "abcdef")
	require.True(t, ok)
	assert.Equal(t, 1, calls, "the second prepare is served by the memo")
	assert.Equal(t, contentOf(first), contentOf(again))

	want := buildFromSections("abcdef", []section{{0, 2, red}, {3, 6, red}})
	assert.Equal(t, contentOf(want), contentOf(first), "spans are clipped to the source and empty ones dropped")

	_, ok = PrepareLanguage("lookup-alias", "abcdef")
	require.True(t, ok)
	assert.Equal(t, 2, calls, "each name keys the memo on its own")
}
