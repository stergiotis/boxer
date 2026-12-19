// Package l1labelcasing implements IDS Tier 1 rule L1 — sentence case on
// labels (ADR-0029 §SD8 and its 2026-12-19 update): the first word takes a
// capital, later words do not unless they are names or acronyms.
//
// It reports three shapes:
//
//   - `c.Label(LIT)` whose first non-whitespace character is a lowercase
//     letter. Text that starts with a non-letter ("(loading...)", "404 — …")
//     passes.
//   - Title Case in the label of a control: a constant string of two or more
//     words, all of them capitalised, in one of the [controlLabels] calls.
//     It may be a direct argument or sit in an atom or widget-text
//     chain (`c.Atoms().Text("Save Changes").Keep()`), with or without an
//     `icons.X + ` prefix.
//   - The label of a button or menu button that starts with a lowercase
//     letter, a leading icon or symbol aside.
//
// What it does not see: a label held in a variable or returned by a helper.
// The other controls may start lowercase: the options of a choice and a caption
// beside them do (ADR-0029, 2026-08-08 update). Title Case cannot be told from a
// name by its letters, so a label that ends in one ("Open Zotero") is reported
// and takes a `// designlint:ignore=L1 (name)`.
package l1labelcasing

import (
	"go/ast"
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/stergiotis/boxer/public/keelson/designsystem/lint/internal/ignoreann"
)

// allowlistedPkgPathSuffixes are package-path tails where literal labels
// legitimately appear without policy enforcement — currently empty; the
// styletokens module doesn't construct UI labels.
var allowlistedPkgPathSuffixes = []string{}

// controlLabels maps a control's factory in the bindings to the index of its
// label argument. ComboBox's other text argument is the selected value, which
// is data, not a label.
var controlLabels = map[string]int{
	"Button":           1,
	"MenuButton":       0,
	"CollapsingHeader": 1,
	"Window":           1,
	"RadioButton":      1,
	"ComboBox":         1,
	"Checkbox":         2,
	"SelectableLabel":  2,
}

// buttons are the controls whose label must also start with a capital.
var buttons = map[string]bool{"Button": true, "MenuButton": true}

// chainText maps the text-bearing methods of an atom or widget-text chain to
// the index of their text argument.
var chainText = map[string]int{
	"Text":                 0,
	"BeginRichText":        0,
	"BeginRichTextColored": 2,
}

// minorWords are written lowercase in Title Case too, so they say nothing
// about which of the two a label is in.
var minorWords = map[string]bool{
	"a": true, "an": true, "and": true, "as": true, "at": true, "by": true,
	"for": true, "from": true, "in": true, "of": true, "on": true, "or": true,
	"the": true, "to": true, "with": true,
}

// Analyzer is the L1 default analyzer used by the designlint binary.
var Analyzer = &analysis.Analyzer{
	Name:     "l1labelcasing",
	Doc:      "L1: labels use sentence case; flag c.Label(\"...\") starting lowercase and Title Case on controls (ADR-0029 §SD8).",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (result any, err error) {
	if pkgIsAllowlisted(pass.Pkg.Path()) {
		return
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	ignoreByFile := make(map[*ast.File]*ignoreann.Index)

	nodeFilter := []ast.Node{(*ast.CallExpr)(nil)}
	insp.WithStack(nodeFilter, func(n ast.Node, push bool, stack []ast.Node) (proceed bool) {
		proceed = true
		if !push {
			return
		}
		call := n.(*ast.CallExpr)
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "c" {
			return
		}
		suppressed := func(pos token.Pos) bool {
			file := findFile(stack)
			idx, ok := ignoreByFile[file]
			if !ok {
				idx = ignoreann.Build(pass.Fset, file)
				ignoreByFile[file] = idx
			}
			return idx.Suppressed(pos, "L1") || idx.Suppressed(call.Pos(), "L1")
		}

		if sel.Sel.Name == "Label" {
			if len(call.Args) == 0 {
				return
			}
			text, ok := constString(pass, call.Args[0])
			if !ok || !leadsWithLowercaseLetter(text) || suppressed(call.Pos()) {
				return
			}
			pass.ReportRangef(call,
				"L1: label %s starts with a lowercase letter; labels use sentence case (ADR-0029 §SD8); annotate with // designlint:ignore=L1 (reason) if intentional",
				strconv.Quote(text))
			return
		}

		argIdx, ok := controlLabels[sel.Sel.Name]
		if !ok || argIdx >= len(call.Args) {
			return
		}
		lits, leading := labelTexts(pass, call.Args[argIdx])
		if buttons[sel.Sel.Name] && leading != nil {
			text, ok := constString(pass, leading)
			if ok && startsLowercase(text) && !suppressed(leading.Pos()) {
				pass.ReportRangef(leading,
					"L1: %s label %s starts with a lowercase letter; labels use sentence case (ADR-0029 §SD8); annotate with // designlint:ignore=L1 (reason) if it is a name",
					sel.Sel.Name, strconv.Quote(text))
			}
		}
		for _, lit := range lits {
			text, ok := constString(pass, lit)
			if !ok || !isTitleCase(text) || suppressed(lit.Pos()) {
				continue
			}
			pass.ReportRangef(lit,
				"L1: %s label %s is in Title Case; labels use sentence case (ADR-0029 §SD8); annotate with // designlint:ignore=L1 (reason) if it is a name",
				sel.Sel.Name, strconv.Quote(text))
		}
		return
	})
	return
}

// labelTexts returns the constant strings that make up a label argument: the
// argument itself, or the text arguments along an atom or widget-text chain.
// leading is the one the label starts with, nil when it starts with a value
// known only at run time; an icon or a symbol in front is not a start.
func labelTexts(pass *analysis.Pass, arg ast.Expr) (texts []ast.Expr, leading ast.Expr) {
	args := []ast.Expr{arg}
	if call, ok := arg.(*ast.CallExpr); ok {
		// The chain is walked from its last call to its first.
		args = args[:0]
		for ok {
			sel, isSel := call.Fun.(*ast.SelectorExpr)
			if !isSel {
				break
			}
			if i, has := chainText[sel.Sel.Name]; has && i < len(call.Args) {
				args = append(args, call.Args[i])
			}
			call, ok = sel.X.(*ast.CallExpr)
		}
		slices.Reverse(args)
	}
	started := false
	for _, a := range args {
		for _, e := range operands(nil, a) {
			text, ok := constString(pass, e)
			if ok {
				texts = append(texts, e)
			}
			if started || isIcon(e) || ok && !strings.ContainsFunc(text, isAlnum) {
				continue
			}
			started = true
			if ok {
				leading = e
			}
		}
	}
	return
}

// operands appends the operands of a string concatenation, left to right.
func operands(list []ast.Expr, e ast.Expr) (out []ast.Expr) {
	if x, ok := e.(*ast.BinaryExpr); ok && x.Op == token.ADD {
		return operands(operands(list, x.X), x.Y)
	}
	return append(list, e)
}

func isIcon(e ast.Expr) (ok bool) {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "icons"
}

func isAlnum(r rune) (ok bool) { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// constString returns the value of a string literal or constant.
func constString(pass *analysis.Pass, e ast.Expr) (text string, ok bool) {
	v := pass.TypesInfo.Types[e].Value
	if v == nil || v.Kind() != constant.String {
		return
	}
	return constant.StringVal(v), true
}

// startsLowercase reports whether the first letter or digit of s is a
// lowercase letter; symbols in front ("× remove") do not count.
func startsLowercase(s string) (ok bool) {
	i := strings.IndexFunc(s, isAlnum)
	return i >= 0 && leadsWithLowercaseLetter(s[i:])
}

// isTitleCase reports whether s has at least two words that count and every
// one of them is capitalised ("Save Changes"). Only plain words count: minor
// words, acronyms ("SQL"), numbers and mixed spellings ("NaN", "SelectableLabel")
// say nothing about casing, so "Copy SQL" is sentence case.
func isTitleCase(s string) (ok bool) {
	counted := 0
	for _, w := range strings.Fields(s) {
		w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) })
		if w == "" || minorWords[w] {
			continue
		}
		_, size := utf8.DecodeRuneInString(w)
		if size == len(w) || strings.ContainsFunc(w[size:], func(r rune) bool { return !unicode.IsLower(r) }) {
			continue
		}
		if !leadsWithUppercaseLetter(w) {
			return false
		}
		counted++
	}
	return counted >= 2
}

func leadsWithUppercaseLetter(s string) (ok bool) {
	for _, r := range s {
		return unicode.IsUpper(r)
	}
	return
}

// leadsWithLowercaseLetter returns true when the first non-whitespace
// character of s is a lowercase Unicode letter. Whitespace is skipped to
// tolerate accidental leading tabs/spaces. Status fragments and
// parenthetical labels such as "(loading…)" or "404 — not found" start
// with a non-letter and pass cleanly.
func leadsWithLowercaseLetter(s string) (ok bool) {
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if !unicode.IsLetter(r) {
			return
		}
		ok = unicode.IsLower(r)
		return
	}
	return
}

func pkgIsAllowlisted(path string) (ok bool) {
	return ignoreann.HasPathSuffix(path, allowlistedPkgPathSuffixes)
}

func findFile(stack []ast.Node) (file *ast.File) {
	return ignoreann.FindFile(stack)
}
