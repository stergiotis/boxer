package ladingfs

import (
	"maps"
	"strings"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// fillSlots writes a prelude's `SET param_x = …` values where the statement
// has `{x:Type}`, cast to the type, and drops the lines: the server takes one
// statement, and a prelude makes it several.
//
// The value goes into the slot's place and not into a WITH definition, as
// passes.InjectNamedParamsAsCastCTE has it: a definition hides a column of its
// name, which that pass refuses, and the statements of the `lading` book name
// their slots `path` and `ext` after the columns they are compared with.
var fillSlots = nanopass.Pass{
	Name:  "FillSlots",
	Apply: applyFillSlots,
	Properties: nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody | nanopass.RegionParams,
		Writes:     nanopass.RegionBody | nanopass.RegionParams,
	},
}

func applyFillSlots(e *grammarenv.Environment, body string) (result string, err error) {
	pr, err := nanopass.Parse(body)
	if err != nil {
		return
	}
	rw := nanopass.NewRewriter(pr)
	nanopass.WalkCST(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		slot, isSlot := ctx.(*grammar1.ParamSlotContext)
		if !isSlot {
			return true
		}
		if err != nil || slot.Identifier() == nil || slot.ColumnTypeExpr() == nil {
			return false
		}
		name := slot.Identifier().GetText()
		typ := strings.TrimSpace(nanopass.NodeText(pr, slot.ColumnTypeExpr()))
		value := e.Params[grammarenv.ParamPrefix+name].Raw
		switch {
		case value == "":
			err = eb.Build().Str("slot", name).Errorf("the slot has no value; put SET param_<slot> = …; on a line of its own ahead of the statement")
		case typ == "Identifier":
			err = eb.Build().Str("slot", name).Errorf("a slot for a name cannot be filled here; write the name into the statement")
		default:
			nanopass.ReplaceNode(rw, slot, "CAST("+value+", "+marshalling.EscapeString(typ)+")")
		}
		return false
	})
	if err != nil {
		return
	}
	maps.DeleteFunc(e.Params, func(name string, _ grammarenv.Param) bool {
		return strings.HasPrefix(name, grammarenv.ParamPrefix)
	})
	return nanopass.GetText(rw), nil
}
