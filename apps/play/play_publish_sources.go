package play

import (
	"strings"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
)

// generatorTableFunctions make their rows from their arguments alone: a
// statement that reads only these reads nothing a bundle could name as its
// input.
var generatorTableFunctions = map[string]bool{
	"numbers": true, "numbers_mt": true, "zeros": true, "zeros_mt": true,
	"generate_series": true, "generateseries": true, "values": true, "null": true,
	"generaterandom": true,
}

// readsNoSource says sql reads no table and no table function other than a
// generator: its rows are values written into the statement. A statement
// that does not parse is not judged and reads as a source, as does a name
// a CTE binds, so the answer is true only where the parse shows nothing is
// read.
func readsNoSource(sql string) (none bool) {
	pr, err := nanopass.Parse(sql)
	if err != nil {
		return false
	}
	if len(analysis.ExtractTables(pr)) > 0 || len(analysis.InOperandTables(pr)) > 0 {
		return false
	}
	reading := nanopass.FindAll(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		tf, ok := ctx.(*grammar1.TableFunctionExprContext)
		if !ok {
			return false
		}
		if _, isArg := tf.GetParent().(*grammar1.TableArgExprContext); isArg {
			// An argument of a table function is an expression unless
			// its owner reads it as a table, and that owner is not a
			// generator.
			return false
		}
		id := tf.Identifier()
		if id == nil {
			return true
		}
		name := strings.ToLower(strings.Trim(id.GetText(), "`\""))
		return !generatorTableFunctions[name]
	})
	return len(reading) == 0
}

// noSourceWarning is publish_result's word on a result whose statement
// reads nothing.
const noSourceWarning = "the statement reads no table, dataset or table function: it makes its rows itself, from values in its text, so the bundle's lineage ends at this statement. If they were computed in another app, publish them from that app, so the bundle names what they came from"
