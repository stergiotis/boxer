package analysis

import (
	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// TableRef represents a reference to a table in a query.
type TableRef struct {
	Database string // empty if not qualified
	Table    string
}

// ExtractTables walks the CST and returns all table references found in
// TableIdentifier nodes, with names decoded (quoting removed). Column
// qualifiers (ColumnQualifier) and qualified-star prefixes (`m.*`) are not
// reported. The walk is purely syntactic: CTE references and INSERT targets
// look like table references and ARE included — resolve against
// nanopass.BuildScopes (TableSource.IsCTE) when real read tables must be
// distinguished.
//
// A name on the right of an IN is not among them, though the server may read
// it as a table: see [InOperandTables].
func ExtractTables(pr *nanopass.ParseResult) (refs []TableRef) {
	if !isGrammar1Tree(pr) {
		return
	}
	nodes := nanopass.FindAll(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		// Column qualifiers ("t1" in "t1.id") are ColumnQualifier nodes.
		// Qualified-star prefixes ("m" in "m.*") reuse TableIdentifier in the
		// grammar, so exclude TableIdentifier nodes under asterisk contexts.
		tid, ok := ctx.(*grammar1.TableIdentifierContext)
		if !ok {
			return false
		}
		switch tid.GetParent().(type) {
		case *grammar1.ColumnsExprAsteriskContext, *grammar1.ColumnExprAsteriskContext:
			return false
		}
		return true
	})
	refs = make([]TableRef, 0, len(nodes))
	for _, n := range nodes {
		tid := n.(*grammar1.TableIdentifierContext)
		ref := TableRef{Table: nanopass.TableIdentifierName(tid)}
		if tid.DatabaseIdentifier() != nil {
			ref.Database = nanopass.DatabaseIdentifierName(tid.DatabaseIdentifier())
		}
		refs = append(refs, ref)
	}
	return
}
