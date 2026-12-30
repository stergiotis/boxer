package mdnotebook

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCellFormReadsWhatAFormShows(t *testing.T) {
	f, err := ReadCellForm("WITH chart_opts AS (SELECT 'stacked' AS mark, true AS log),\n     cell_opts AS (SELECT 'It''s lag' AS caption)\nSELECT t AS x, region AS series, p99 FROM readings")
	require.NoError(t, err)
	require.True(t, f.Simple)
	assert.Equal(t, "readings", f.From)
	assert.Equal(t, []Pick{{"t", "x"}, {"region", "series"}, {"p99", "p99"}}, f.Picks)
	for _, tc := range []struct{ member, name, want string }{
		{"chart_opts", "mark", "stacked"}, {"chart_opts", "log", "true"}, {"cell_opts", "caption", "It's lag"},
	} {
		got, ok := f.Setting(tc.member, tc.name)
		assert.True(t, ok)
		assert.Equal(t, tc.want, got)
	}
	_, ok := f.Setting("chart_opts", "legend")
	assert.False(t, ok)

	for _, more := range []string{
		"WITH edges AS (SELECT a, b FROM calls) SELECT * FROM edges",
		"SELECT a, * FROM readings",
		"SELECT a FROM readings WHERE b = 1",
		"SELECT a FROM x UNION ALL SELECT a FROM y",
	} {
		f, err = ReadCellForm(more)
		require.NoError(t, err, more)
		assert.False(t, f.Simple, more)
	}
	_, err = ReadCellForm("SELECT a FROM")
	assert.Error(t, err)
}

// Each change leaves the rest of the text as it was written, and what comes
// out is a statement that reads back as the change.
func TestCellFormChangesOneThing(t *testing.T) {
	const plain = "SELECT t AS x, -- the hour\n       p99 FROM readings"
	do := func(text string, change func(f *CellForm) (string, error)) string {
		f, err := ReadCellForm(text)
		require.NoError(t, err)
		out, err := change(f)
		require.NoError(t, err)
		_, err = ReadCellForm(out)
		require.NoError(t, err, out)
		return out
	}
	set := func(member, name, value string) func(f *CellForm) (string, error) {
		return func(f *CellForm) (string, error) { return f.SetText(member, name, value) }
	}

	one := do(plain, set("chart_opts", "mark", "bar"))
	assert.Equal(t, "WITH chart_opts AS (SELECT 'bar' AS mark)\n"+plain, one)
	two := do(one, set("chart_opts", "y_title", "it's ms"))
	assert.Equal(t, "WITH chart_opts AS (SELECT 'bar' AS mark, 'it\\'s ms' AS y_title)\n"+plain, two)
	three := do(two, set("cell_opts", "caption", "Lag"))
	assert.Equal(t, "WITH chart_opts AS (SELECT 'bar' AS mark, 'it\\'s ms' AS y_title),\n     cell_opts AS (SELECT 'Lag' AS caption)\n"+plain, three)
	assert.Equal(t, two, do(three, set("cell_opts", "caption", "")), "the last setting takes its row along")
	assert.Equal(t, "WITH chart_opts AS (SELECT 'line' AS mark, 'it\\'s ms' AS y_title)\n"+plain, do(two, set("chart_opts", "mark", "line")))
	assert.Equal(t, "WITH chart_opts AS (SELECT 'it\\'s ms' AS y_title)\n"+plain, do(two, set("chart_opts", "mark", "")))
	assert.Equal(t, plain, do(one, set("chart_opts", "mark", "")), "and the last row the WITH")
	assert.Equal(t, plain, do(plain, set("chart_opts", "mark", "")))
	assert.Equal(t, "WITH chart_opts AS (SELECT true AS log)\n"+plain, do(plain, func(f *CellForm) (string, error) { return f.SetFlag("chart_opts", "log", true) }))

	pick := func(as, column string) func(f *CellForm) (string, error) {
		return func(f *CellForm) (string, error) { return f.PickAs(as, column) }
	}
	assert.Equal(t, "SELECT t AS x, -- the hour\n       p99, region AS series FROM readings", do(plain, pick("series", "region")))
	assert.Equal(t, "SELECT \"hour of day\" AS x, -- the hour\n       p99 FROM readings", do(plain, pick("x", "hour of day")))
	assert.Equal(t, "SELECT p99 FROM readings", do(plain, pick("x", "")))
	assert.Equal(t, "SELECT a AS x, b FROM other", do(plain, func(f *CellForm) (string, error) {
		return f.ReadFrom("other", []Pick{{"a", "x"}, {"b", "b"}})
	}))

	assert.Equal(t, "-- drawn with bars\nSELECT p99 FROM readings", do("-- drawn with bars\nWITH chart_opts AS (SELECT 'bar' AS mark)\nSELECT p99 FROM readings", set("chart_opts", "mark", "")))

	f, err := ReadCellForm("SELECT * FROM readings")
	require.NoError(t, err)
	assert.True(t, f.Simple && f.Star)
	_, err = f.PickAs("x", "a")
	assert.Error(t, err)
	out, err := f.ReadFrom("readings", []Pick{{"a", "x"}, {"from", "from"}})
	require.NoError(t, err)
	assert.Equal(t, "SELECT a AS x, \"from\" FROM readings", out, "a keyword is quoted")

	f, err = ReadCellForm("SELECT a FROM readings")
	require.NoError(t, err)
	_, err = f.PickAs("a", "")
	assert.Error(t, err, "a statement picks a column")
	f, err = ReadCellForm("WITH cell_opts AS (SELECT * FROM stored) SELECT a FROM readings")
	require.NoError(t, err)
	_, err = f.SetText("cell_opts", "caption", "x")
	assert.Error(t, err, "a row from a record is not the form's")
}
