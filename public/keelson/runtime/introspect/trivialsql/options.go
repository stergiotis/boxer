package trivialsql

import (
	"context"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonsql"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Options widen what [ReadTablesWith] answers. Each is asked for by name:
// [ReadTables] has none of them.
type Options struct {
	// ShortNames lets a name no column of the source has stand for the one
	// column whose name it is up to an `@`: `revenue` for
	// `revenue@gloss/money;unit=USD`, the name of a column that declares how
	// it reads (ADR-0186). The column keeps the rest of its name, and so
	// how it reads: an alias without an `@` names the short part anew
	// (`revenue AS y` is `y@gloss/money;unit=USD`), one with an `@` is the
	// whole name. ClickHouse does not answer such a statement: this is for
	// a caller whose statements are never sent there.
	ShortNames bool
	// PickRows admits a WHERE that is `column = constant`, or several of
	// them joined by AND, over text, whole-number and boolean columns. The
	// rows that match are picked and nothing is computed; a NULL matches
	// nothing. Any other WHERE stays refused.
	PickRows bool
}

// ReadTablesWith is [ReadTables] with opts.
func ReadTablesWith(ctx context.Context, reg *introspect.Registry, sql string, params map[string]string, tables map[string]arrow.RecordBatch, opts Options) (ans *Answer, err error) {
	if tables == nil {
		tables = map[string]arrow.RecordBatch{}
	}
	main, _, ev, err := read(ctx, reg, sql, params, nil, tables, opts)
	if err != nil {
		return nil, err
	}
	ans = &Answer{Main: main}
	for i, cte := range ev.ctes {
		var batch arrow.RecordBatch
		batch, err = ev.evalSelect(ctx, cte.sel, i)
		if err != nil {
			ans.Release()
			return nil, err
		}
		ans.With = append(ans.With, Named{Name: cte.name, Batch: batch})
	}
	ans.Tables = ev.reads
	return ans, nil
}

// columnOf finds the column of schema an identifier names: the column of
// that name, or under short names the one column the name is the short
// form of. short says the second was taken.
func columnOf(schema *arrow.Schema, name string, shortNames bool) (idx []int, short bool) {
	idx = schema.FieldIndices(name)
	if len(idx) > 0 || !shortNames {
		return idx, false
	}
	for i, f := range schema.Fields() {
		if strings.HasPrefix(f.Name, name+"@") {
			idx = append(idx, i)
		}
	}
	return idx, len(idx) > 0
}

// rowTest is one `column = constant` of a WHERE.
type rowTest struct {
	column string
	value  keelsonsql.Constant
}

// rowTests reads a WHERE as the conjunction of comparisons [Options.PickRows]
// admits.
func (inst *evaluator) rowTests(e grammar1.IColumnExprContext) (tests []rowTest, err error) {
	switch x := e.(type) {
	case *grammar1.ColumnExprParensContext:
		return inst.rowTests(x.ColumnExpr())
	case *grammar1.ColumnExprAndContext:
		for _, part := range x.AllColumnExpr() {
			var more []rowTest
			if more, err = inst.rowTests(part); err != nil {
				return nil, err
			}
			tests = append(tests, more...)
		}
		return tests, nil
	case *grammar1.ColumnExprPrecedence3Context:
		if x.EQ_SINGLE() == nil && x.EQ_DOUBLE() == nil {
			break
		}
		left, right := x.ColumnExpr(0), x.ColumnExpr(1)
		column, isColumn := bareColumn(left)
		if !isColumn || inst.scope.IsWithName(column) {
			// constant = column reads the same.
			left, right = right, left
			column, isColumn = bareColumn(left)
		}
		if !isColumn || inst.scope.IsWithName(column) {
			break
		}
		v, cErr := keelsonsql.EvalConstant(right, inst.scope)
		if cErr != nil || v.Null {
			break
		}
		return []rowTest{{column: column, value: v}}, nil
	}
	return nil, refuse("a WHERE other than column = constant, joined by AND")
}

// pickRows is src with the rows every test holds for, in order. The rows
// are sliced out of src, and joined when they do not lie together.
func (inst *evaluator) pickRows(src arrow.RecordBatch, tests []rowTest) (out arrow.RecordBatch, err error) {
	n := int(src.NumRows())
	keep := make([]bool, n)
	for i := range keep {
		keep[i] = true
	}
	for _, t := range tests {
		idx, _ := columnOf(src.Schema(), t.column, inst.opts.ShortNames)
		switch {
		case len(idx) == 0:
			return nil, noColumn(t.column, src.Schema())
		case len(idx) != 1:
			return nil, refuse("the column " + t.column + ", which the source does not have once")
		}
		holds, ok := equalsAt(src.Column(idx[0]), t.value)
		if !ok {
			return nil, refuse("WHERE on the column " + t.column + " of type " + src.Schema().Field(idx[0]).Type.String() +
				" against " + t.value.Type.String() + ": a text column is compared with a text, a whole-number column with a whole number")
		}
		for i := range keep {
			keep[i] = keep[i] && holds(i)
		}
	}
	// The runs of rows kept.
	var runs [][2]int64
	for i := 0; i < n; i++ {
		if !keep[i] {
			continue
		}
		j := i
		for j+1 < n && keep[j+1] {
			j++
		}
		runs = append(runs, [2]int64{int64(i), int64(j + 1)})
		i = j
	}
	switch len(runs) {
	case 0:
		return src.NewSlice(0, 0), nil
	case 1:
		return src.NewSlice(runs[0][0], runs[0][1]), nil
	}
	cols := make([]arrow.Array, 0, src.NumCols())
	defer func() {
		for _, c := range cols {
			c.Release()
		}
	}()
	var rows int64
	for _, r := range runs {
		rows += r[1] - r[0]
	}
	for c := 0; c < int(src.NumCols()); c++ {
		parts := make([]arrow.Array, 0, len(runs))
		for _, r := range runs {
			parts = append(parts, array.NewSlice(src.Column(c), r[0], r[1]))
		}
		joined, cErr := array.Concatenate(parts, memory.DefaultAllocator)
		for _, p := range parts {
			p.Release()
		}
		if cErr != nil {
			return nil, eb.Build().Str("column", src.ColumnName(c)).Errorf("trivialsql: join the rows picked: %w", cErr)
		}
		cols = append(cols, joined)
	}
	return array.NewRecordBatch(src.Schema(), cols, rows), nil
}

// equalsAt is the test `arr[i] = v`, for the pairs of types row picking
// compares; ok is false for any other pair. A NULL equals nothing.
func equalsAt(arr arrow.Array, v keelsonsql.Constant) (holds func(i int) bool, ok bool) {
	if dict, isDict := arr.(*array.Dictionary); isDict {
		inner, innerOk := equalsAt(dict.Dictionary(), v)
		if !innerOk {
			return nil, false
		}
		return func(i int) bool { return !dict.IsNull(i) && inner(dict.GetValueIndex(i)) }, true
	}
	valid := func(i int) bool { return !arr.IsNull(i) }
	switch {
	case v.Type == keelsonsql.ScalarTypeString:
		s, isText := arr.(array.StringLike)
		if !isText {
			return nil, false
		}
		return func(i int) bool { return valid(i) && s.Value(i) == v.Str }, true
	case v.Type == keelsonsql.ScalarTypeBool:
		b, isBool := arr.(*array.Boolean)
		if !isBool {
			return nil, false
		}
		return func(i int) bool { return valid(i) && b.Value(i) == v.Bool }, true
	case v.Type.IsUnsigned(), v.Type.IsSigned():
		// The constant as both readings: a column value equals it when
		// the two agree in sign and magnitude.
		neg := v.Type.IsSigned() && v.Int < 0
		mag := v.Uint
		if v.Type.IsSigned() && !neg {
			mag = uint64(v.Int)
		}
		signed := func(get func(i int) int64) func(i int) bool {
			return func(i int) bool {
				if !valid(i) {
					return false
				}
				x := get(i)
				if neg {
					return x == v.Int
				}
				return x >= 0 && uint64(x) == mag
			}
		}
		unsigned := func(get func(i int) uint64) func(i int) bool {
			return func(i int) bool { return valid(i) && !neg && get(i) == mag }
		}
		switch a := arr.(type) {
		case *array.Int8:
			return signed(func(i int) int64 { return int64(a.Value(i)) }), true
		case *array.Int16:
			return signed(func(i int) int64 { return int64(a.Value(i)) }), true
		case *array.Int32:
			return signed(func(i int) int64 { return int64(a.Value(i)) }), true
		case *array.Int64:
			return signed(func(i int) int64 { return a.Value(i) }), true
		case *array.Uint8:
			return unsigned(func(i int) uint64 { return uint64(a.Value(i)) }), true
		case *array.Uint16:
			return unsigned(func(i int) uint64 { return uint64(a.Value(i)) }), true
		case *array.Uint32:
			return unsigned(func(i int) uint64 { return uint64(a.Value(i)) }), true
		case *array.Uint64:
			return unsigned(func(i int) uint64 { return a.Value(i) }), true
		}
	}
	return nil, false
}
