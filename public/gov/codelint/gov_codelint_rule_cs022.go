package codelint

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const factsDmlPkgPath = "github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"

// factsDmlControlFuncs are the entity-frame control methods on the shared
// facts DML builder (factsschema/dml.InEntityFacts), keyed by
// types.Func.FullName. Generated record stores that bind SharedDML call these
// inside *_store.out.go; arbitrary callers invoking them (directly or through
// builder.Raw()) would drive entity frames past store bookkeeping.
var factsDmlControlFuncs = map[string]struct{}{
	"(*" + factsDmlPkgPath + ".InEntityFacts).BeginEntity":     {},
	"(*" + factsDmlPkgPath + ".InEntityFacts).CommitEntity":    {},
	"(*" + factsDmlPkgPath + ".InEntityFacts).RollbackEntity":  {},
	"(*" + factsDmlPkgPath + ".InEntityFacts).SetId":           {},
	"(*" + factsDmlPkgPath + ".InEntityFacts).SetTimestamp":    {},
	"(*" + factsDmlPkgPath + ".InEntityFacts).TransferRecords": {},
	"(*" + factsDmlPkgPath + ".InEntityFacts).Builder":         {},
}

// factsDmlControlAllowPkgs are the existing in-tree packages authorized to
// drive factsschema/dml entity frames directly (hand-written writers and
// format converters). New facts writers should use a generated record store
// (storegen.Input) rather than adding to this list.
var factsDmlControlAllowPkgs = map[string]struct{}{
	factsDmlPkgPath: {},
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/cborarrow": {},
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore":          {},
	"github.com/stergiotis/boxer/public/keelson/runtime/factsschema/factsread":       {},
	"github.com/stergiotis/boxer/public/keelson/runtime/queryrunsvc":                 {},
	"github.com/stergiotis/boxer/public/keelson/runtime/queryrunfacts":               {},
	"github.com/stergiotis/boxer/public/gov/capmapfacts":                             {},
}

// RuleCS022 — direct entity-frame control calls on the shared factsschema/dml
// builder outside generated record stores and authorized low-level writers.
//
// Sharing `factsschema/dml` across facts-bound record stores avoids duplicating
// ~7,000 lines of DML scaffolding per store. Because the shared builder
// exports its control methods, this AST rule preserves the ADR-0100 SD6
// control wall: only generated `*_store.out.go` files (and the legacy
// authorized writers above) may invoke BeginEntity, CommitEntity,
// RollbackEntity, SetId, SetTimestamp, TransferRecords, or Builder on `*factsschema/dml.InEntityFacts`.
// A call through an interface is not seen. Test files are exempt; a legitimate one-off caller carries
// `//boxer:lint disable=CS022 reason="…"`.
type RuleCS022 struct{}

func NewRuleCS022() (inst *RuleCS022) {
	inst = &RuleCS022{}
	return
}

func (inst *RuleCS022) Id() (id string) {
	id = "CS022"
	return
}

func (inst *RuleCS022) DefaultSeverity() (sev FindingSeverityE) {
	sev = FindingSeverityError
	return
}

func (inst *RuleCS022) Analyzer() (a *analysis.Analyzer) {
	a = &analysis.Analyzer{
		Name: "cs022",
		Doc:  "CS022: do not call entity-frame control methods on shared factsschema/dml outside generated *_store.out.go files",
		Run:  inst.run,
	}
	return
}

func (inst *RuleCS022) run(pass *analysis.Pass) (res any, err error) {
	if pass.Pkg != nil {
		if _, ok := factsDmlControlAllowPkgs[pass.Pkg.Path()]; ok {
			return
		}
	}
	for _, file := range pass.Files {
		fname := pass.Fset.Position(file.Pos()).Filename
		if strings.HasSuffix(fname, "_test.go") || strings.HasSuffix(fname, "_store.out.go") {
			continue
		}
		ast.Inspect(file, func(n ast.Node) (cont bool) {
			cont = true
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return
			}
			fn, ok := pass.TypesInfo.Uses[sel.Sel].(*types.Func)
			if !ok {
				return
			}
			if _, banned := factsDmlControlFuncs[fn.FullName()]; !banned {
				return
			}
			pass.Report(analysis.Diagnostic{
				Pos:     sel.Pos(),
				End:     sel.End(),
				Message: "CS022: direct factsschema/dml.InEntityFacts." + fn.Name() + " call outside a generated *_store.out.go — drive entity frames through the store's Begin/Commit/Flush verbs instead of Raw() or direct DML control",
			})
			return
		})
	}
	return
}
