package codelint

import (
	"go/types"
	"iter"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"
)

// Linter aggregates rules and runs them against a loaded package set.
//
// Zero value is usable; rules are added via Register.
type Linter struct {
	rules []RuleI
}

func NewLinter() (inst *Linter) {
	inst = &Linter{}
	return
}

// NewDefaultLinter returns a Linter carrying every shipped CS rule.
//
// This is the rule set `gov codelint` runs, and the one an embedder — the
// composite gate, a consuming repository's own entry point — gets by default.
// It exists so those callers cannot silently diverge from the command: a rule
// added here reaches all of them at once.
func NewDefaultLinter() (inst *Linter) {
	inst = NewLinterFor(BoxerScope())
	return
}

// Scope is which of a module's packages the module-scoped rules cover:
// CS017 (a goroutine an app starts outside its lifetime scope) and CS020
// (a rooted context or a ctx-less I/O signature). The other rules apply to
// whatever packages are loaded.
type Scope struct {
	// AppPrefixes are the import-path prefixes of the module's apps, which
	// CS017 covers.
	AppPrefixes []string
	// ContextPrefixes are the import-path prefixes CS020 covers.
	ContextPrefixes []string
	// ContextBaseline is the text of CS020's baseline file: grandfathered
	// findings, one key per line. Empty means none.
	ContextBaseline string
}

// BoxerScope is this repository's scope, with its committed CS020
// baseline.
func BoxerScope() (s Scope) {
	s = Scope{
		AppPrefixes:     []string{appsTreePkgPath},
		ContextPrefixes: []string{"github.com/stergiotis/boxer/public"},
		ContextBaseline: cs020Baseline,
	}
	return
}

// ModuleScope is the scope of another module: its apps tree and the whole
// module, without a baseline (ADR-0396 §8).
func ModuleScope(module string) (s Scope) {
	s = Scope{
		AppPrefixes:     []string{module + "/apps"},
		ContextPrefixes: []string{module},
	}
	return
}

// NewLinterFor returns a Linter carrying every shipped CS rule, with the
// module-scoped rules over scope.
func NewLinterFor(scope Scope) (inst *Linter) {
	inst = NewLinter()
	inst.Register(NewRuleCS001())
	inst.Register(NewRuleCS002())
	inst.Register(NewRuleCS003())
	inst.Register(NewRuleCS004())
	inst.Register(NewRuleCS005())
	inst.Register(NewRuleCS006())
	inst.Register(NewRuleCS007())
	inst.Register(NewRuleCS008())
	inst.Register(NewRuleCS009())
	inst.Register(NewRuleCS010())
	inst.Register(NewRuleCS011())
	inst.Register(NewRuleCS012())
	inst.Register(NewRuleCS013())
	inst.Register(NewRuleCS014())
	inst.Register(NewRuleCS015())
	inst.Register(NewRuleCS016())
	inst.Register(NewRuleCS017ForPrefixes(scope.AppPrefixes...))
	inst.Register(NewRuleCS018())
	inst.Register(NewRuleCS019())
	cs020 := NewRuleCS020ForPrefixes(scope.ContextPrefixes...)
	cs020.baseline = parseCS020Baseline(scope.ContextBaseline)
	inst.Register(cs020)
	inst.Register(NewRuleCS021())
	inst.Register(NewRuleCS022())
	return
}

func (inst *Linter) Register(r RuleI) {
	inst.rules = append(inst.rules, r)
}

// Run executes every registered rule against the supplied packages and
// yields findings as they are produced. Suppression directives are
// applied before yielding.
//
// Test-support packages are skipped for every rule — see
// IsTestSupportPackage.
func (inst *Linter) Run(pkgs []*packages.Package) iter.Seq2[Finding, error] {
	return func(yield func(Finding, error) bool) {
		for _, r := range inst.rules {
			analyzer := r.Analyzer()
			ruleId := r.Id()
			sev := r.DefaultSeverity()
			for _, pkg := range pkgs {
				if pkg.Types == nil || pkg.TypesInfo == nil {
					continue
				}
				if IsTestSupportPackage(pkg.Name) {
					continue
				}
				diags, perr := runAnalyzer(analyzer, pkg)
				if perr != nil {
					if !yield(Finding{}, eb.Build().
						Str("rule", ruleId).
						Str("pkg", pkg.PkgPath).
						Errorf("codelint pass: %w", perr)) {
						return
					}
					continue
				}
				disables := collectAllDisables(pkg)
				for _, d := range diags {
					pos := pkg.Fset.Position(d.Pos)
					if IsGeneratedFile(pos.Filename) {
						continue
					}
					if disables[pos.Filename].has(pos.Line, ruleId) {
						continue
					}
					f := Finding{
						RuleId:   ruleId,
						Severity: sev,
						Path:     pos.Filename,
						Line:     int32(pos.Line),
						Col:      int32(pos.Column),
						Message:  d.Message,
						Fix:      soleReplacement(d),
					}
					if !yield(f, nil) {
						return
					}
				}
			}
		}
	}
}

// soleReplacement renders a diagnostic's suggested fix as replacement text,
// for the single-edit case a rule uses when it can rewrite one expression. A
// fix spanning several edits has no single text to show and is reported as a
// finding without one, rather than as a partial suggestion someone might paste.
func soleReplacement(d analysis.Diagnostic) (text string) {
	if len(d.SuggestedFixes) != 1 {
		return
	}
	edits := d.SuggestedFixes[0].TextEdits
	if len(edits) != 1 {
		return
	}
	return string(edits[0].NewText)
}

// runAnalyzer builds a per-package analysis.Pass and invokes the analyzer.
// Analyzers with Requires are not yet supported — phase-1 rules don't need
// inspect.Analyzer, and adding dependency resolution is deferred until a
// rule actually needs it.
func runAnalyzer(a *analysis.Analyzer, pkg *packages.Package) (diags []analysis.Diagnostic, err error) {
	if len(a.Requires) > 0 {
		err = eb.Build().Str("analyzer", a.Name).Errorf("codelint: analyzer Requires not yet supported")
		return
	}
	var collected []analysis.Diagnostic
	pass := &analysis.Pass{
		Analyzer:   a,
		Fset:       pkg.Fset,
		Files:      pkg.Syntax,
		Pkg:        pkg.Types,
		TypesInfo:  pkg.TypesInfo,
		TypesSizes: types.SizesFor("gc", "amd64"),
		ResultOf:   map[*analysis.Analyzer]any{},
		Report: func(d analysis.Diagnostic) {
			collected = append(collected, d)
		},
	}
	_, err = a.Run(pass)
	if err != nil {
		return
	}
	diags = collected
	return
}

func collectAllDisables(pkg *packages.Package) (m map[string]*fileDisables) {
	m = make(map[string]*fileDisables, len(pkg.Syntax))
	for _, f := range pkg.Syntax {
		path := pkg.Fset.Position(f.Pos()).Filename
		m[path] = collectDisables(pkg.Fset, f)
	}
	return
}
