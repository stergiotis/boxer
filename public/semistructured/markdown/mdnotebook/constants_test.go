package mdnotebook

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadConstants(t *testing.T) {
	const text = "SELECT 'emea' AS region, -- one of three\n       -1.5 AS factor, true AS weekdays,\n       toDate('2026-11-02') AS day, toDateTime('2026-11-02 08:00:00', 'UTC') AS since"
	row, ok := ReadConstants(text)
	require.True(t, ok)
	var got []Constant
	for _, v := range row.Values {
		v.span.Start, v.span.End = 0, 0
		got = append(got, v)
	}
	assert.Equal(t, []Constant{{Name: "region", Text: "emea"}, {Name: "factor", Kind: ConstantKindNumber, Text: "-1.5"}, {Name: "weekdays", Kind: ConstantKindBool, Text: "true"},
		{Name: "day", Kind: ConstantKindDate, Text: "2026-11-02"}, {Name: "since", Kind: ConstantKindTime, Text: "2026-11-02 08:00:00"}}, got)

	for _, tc := range []struct{ name, value, want string }{
		{"region", "it's", "SELECT 'it\\'s' AS region, -- one of three"},
		{"region", "", "SELECT '' AS region, -- one of three"},
		{"factor", " 2 ", "2 AS factor"},
		{"weekdays", "false", "false AS weekdays"},
		{"day", "2026-12-01", "toDate('2026-12-01') AS day"},
		{"since", "2026-12-01 00:00:00", "toDateTime('2026-12-01 00:00:00', 'UTC') AS since"},
	} {
		out, err := row.With(tc.name, tc.value)
		require.NoError(t, err)
		assert.Contains(t, out, tc.want)
		again, ok := ReadConstants(out)
		require.True(t, ok, out)
		assert.Len(t, again.Values, 5)
	}
	for _, bad := range [][2]string{{"factor", "1) OR (1"}, {"factor", "0x10"}, {"factor", "nan"}, {"weekdays", "maybe"}, {"day", "tomorrow"}, {"since", "2026-12-01"}, {"other", "1"}} {
		_, err := row.With(bad[0], bad[1])
		assert.Error(t, err, bad[1])
	}
}

func TestOtherStatementsAreNoConstants(t *testing.T) {
	for _, s := range []string{
		"SELECT 1", "SELECT 1 AS a FROM t", "SELECT now() AS t", "SELECT 1 + 1 AS a", "SELECT 'a' || 'b' AS s", "SELECT a AS b",
		"WITH x AS (SELECT 1 AS a) SELECT 1 AS a", "SELECT 1 AS a UNION ALL SELECT 2 AS a", "SELECT toDate(now()) AS d",
		"SELECT toDate(concat('2026-', '11-02')) AS d", "SELECT NULL AS n", "SELECT", "SELECT [1] AS a",
		"SELECT DISTINCT 1 AS a", "SELECT 1 AS a WHERE 0", "SELECT 1 AS a LIMIT 0", "SELECT 1 AS a HAVING 0", "SELECT 1 AS a ORDER BY a",
		"SELECT 1 AS a GROUP BY a", "SELECT 1 AS a ARRAY JOIN [1, 2] AS b", "SELECT 1 AS a SETTINGS max_threads = 1",
	} {
		_, ok := ReadConstants(s)
		assert.False(t, ok, s)
	}
}
