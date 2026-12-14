package trivialsql

import (
	"errors"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// regions is a record of several rows whose money column declares how it
// reads in its name.
func regions(t *testing.T) map[string]arrow.RecordBatch {
	t.Helper()
	schema := arrow.NewSchema([]arrow.Field{
		{Name: "region", Type: arrow.BinaryTypes.String},
		{Name: "revenue@gloss/money;unit=USD", Type: arrow.PrimitiveTypes.Float64},
		{Name: "orders", Type: arrow.PrimitiveTypes.Uint64},
		{Name: "rank", Type: arrow.PrimitiveTypes.Int32, Nullable: true},
		{Name: "share@a", Type: arrow.PrimitiveTypes.Float64},
		{Name: "share@b", Type: arrow.PrimitiveTypes.Float64},
	}, nil)
	b := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	defer b.Release()
	b.Field(0).(*array.StringBuilder).AppendValues([]string{"emea", "apac", "amer", "emea"}, nil)
	b.Field(1).(*array.Float64Builder).AppendValues([]float64{412, 227, 193, 9}, nil)
	b.Field(2).(*array.Uint64Builder).AppendValues([]uint64{2597, 1542, 1308, 7}, nil)
	b.Field(3).(*array.Int32Builder).AppendValues([]int32{1, 2, -3, 0}, []bool{true, true, true, false})
	b.Field(4).(*array.Float64Builder).AppendValues([]float64{1, 2, 3, 4}, nil)
	b.Field(5).(*array.Float64Builder).AppendValues([]float64{1, 2, 3, 4}, nil)
	batch := b.NewRecordBatch()
	t.Cleanup(batch.Release)
	return map[string]arrow.RecordBatch{"by_region": batch}
}

// A column that declares how it reads is named by the part before the @,
// and keeps the rest of its name under an alias too. Without the
// option the statement is as ClickHouse has it: an unknown column.
func TestShortNames(t *testing.T) {
	tables := regions(t)
	ans, err := ReadTablesWith(t.Context(), reg(t), "SELECT region AS x, revenue FROM by_region", nil, tables, Options{ShortNames: true})
	require.NoError(t, err)
	defer ans.Release()
	assert.Equal(t, "x", ans.Main.ColumnName(0))
	assert.Equal(t, "revenue@gloss/money;unit=USD", ans.Main.ColumnName(1))
	assert.Same(t, tables["by_region"].Column(1).Data(), ans.Main.Column(1).Data())

	named, err := ReadTablesWith(t.Context(), reg(t), "SELECT revenue AS y FROM by_region", nil, tables, Options{ShortNames: true})
	require.NoError(t, err)
	defer named.Release()
	assert.Equal(t, "y@gloss/money;unit=USD", named.Main.ColumnName(0), "an alias names the short part and the format stays")

	whole, err := ReadTablesWith(t.Context(), reg(t), `SELECT revenue AS "y@gloss/money;unit=USD;as=full", "revenue@gloss/money;unit=USD" AS plain FROM by_region`, nil, tables, Options{ShortNames: true})
	require.NoError(t, err)
	defer whole.Release()
	assert.Equal(t, "y@gloss/money;unit=USD;as=full", whole.Main.ColumnName(0), "an alias with a format is the whole name")
	assert.Equal(t, "plain", whole.Main.ColumnName(1), "and the whole name under an alias is the alias, as ClickHouse has it")

	_, err = ReadTables(t.Context(), reg(t), "SELECT revenue FROM by_region", nil, tables)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrNeedsClickHouse))
	assert.ErrorContains(t, err, "the source has no column revenue; it has region, revenue@gloss/money;unit=USD, orders")

	// A short name two columns have names neither.
	_, err = ReadTablesWith(t.Context(), reg(t), "SELECT share FROM by_region", nil, tables, Options{ShortNames: true})
	assert.ErrorIs(t, err, ErrNeedsClickHouse)
	_, err = ReadTablesWith(t.Context(), reg(t), "SELECT nope FROM by_region", nil, tables, Options{ShortNames: true})
	assert.ErrorContains(t, err, "no column nope")
}

// A WHERE of equalities picks rows, where the caller asks for that; any
// other WHERE, and every WHERE without the option, is refused.
func TestPickRows(t *testing.T) {
	tables := regions(t)
	pick := Options{PickRows: true, ShortNames: true}
	for _, c := range []struct {
		sql  string
		rows int64
		at0  float64
	}{
		{"SELECT revenue FROM by_region WHERE region = 'apac'", 1, 227},
		{"SELECT revenue FROM by_region WHERE 'amer' = region", 1, 193},
		{"SELECT revenue FROM by_region WHERE region = 'emea'", 2, 412},
		{"SELECT revenue FROM by_region WHERE region = 'emea' AND orders = 7", 1, 9},
		{"SELECT revenue FROM by_region WHERE (region = 'emea') AND (orders == 2597)", 1, 412},
		{"SELECT revenue FROM by_region WHERE rank = -3", 1, 193},
		{"SELECT revenue FROM by_region WHERE rank = 0", 0, 0},
		{"SELECT revenue FROM by_region WHERE region = 'nowhere'", 0, 0},
		{"SELECT revenue FROM by_region WHERE orders = 2597 LIMIT 1", 1, 412},
	} {
		ans, err := ReadTablesWith(t.Context(), reg(t), c.sql, nil, tables, pick)
		if !assert.NoError(t, err, c.sql) {
			continue
		}
		assert.Equal(t, c.rows, ans.Main.NumRows(), c.sql)
		if c.rows > 0 {
			assert.Equal(t, c.at0, ans.Main.Column(0).(*array.Float64).Value(0), c.sql)
		}
		ans.Release()
	}
	// Rows that do not lie together are joined, in order.
	ans, err := ReadTablesWith(t.Context(), reg(t), "SELECT orders FROM by_region WHERE region = 'emea'", nil, tables, pick)
	require.NoError(t, err)
	assert.Equal(t, []uint64{2597, 7}, ans.Main.Column(0).(*array.Uint64).Uint64Values())
	ans.Release()

	for _, sql := range []string{
		"SELECT revenue FROM by_region WHERE orders > 7",
		"SELECT revenue FROM by_region WHERE region = 'emea' OR orders = 7",
		"SELECT revenue FROM by_region WHERE region = lower('EMEA')",
		"SELECT revenue FROM by_region WHERE region = 7",
		"SELECT revenue FROM by_region WHERE orders = 'seven'",
		"SELECT revenue FROM by_region WHERE revenue = 412",
		"SELECT revenue FROM by_region WHERE region = NULL",
	} {
		_, err = ReadTablesWith(t.Context(), reg(t), sql, nil, tables, pick)
		assert.ErrorIs(t, err, ErrNeedsClickHouse, sql)
	}
	_, err = ReadTablesWith(t.Context(), reg(t), "SELECT revenue FROM by_region WHERE nope = 1", nil, tables, pick)
	assert.ErrorContains(t, err, "no column nope")
	_, err = ReadTables(t.Context(), reg(t), "SELECT orders FROM by_region WHERE region = 'apac'", nil, tables)
	assert.ErrorIs(t, err, ErrNeedsClickHouse)
}
