package codeview

import (
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// ColourSpan is a run of a source's bytes, [Start, End), drawn in Colour.
type ColourSpan struct {
	Start  int
	End    int
	Colour color.Color
}

// LanguageHighlighterF colours src. Spans index src; bytes no span covers
// are drawn in the view's default colour, and spans that fall outside src
// or are empty are dropped.
type LanguageHighlighterF func(src string) []ColourSpan

// builtinLanguages are the language names the package highlights itself;
// none of them can be registered.
var builtinLanguages = map[string]func(src string) typed.RetainedFffiHolderTyped[c.CodeViewJobS]{
	"go":       PrepareGo,
	"golang":   PrepareGo,
	"rust":     PrepareRust,
	"rs":       PrepareRust,
	"sql":      PrepareSql,
	"json":     PrepareJson,
	"markdown": PrepareMarkdown,
	"md":       PrepareMarkdown,
}

// languages holds the highlighters registered with [RegisterLanguage],
// keyed by normalised language name.
var languages = struct {
	mu sync.RWMutex
	m  map[string]LanguageHighlighterF
}{m: map[string]LanguageHighlighterF{}}

// NormaliseLanguage is name as a language is looked up: trimmed and lower
// case, the form a markdown fence's info string is compared in.
func NormaliseLanguage(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// RegisterLanguage makes h the highlighter of every language in names. A
// package that owns a language calls it from init and reports the error
// through the host's registration record. It refuses an empty name list, a
// nil highlighter, an empty name, a built-in name and a name already
// registered; on refusal nothing is registered.
func RegisterLanguage(names []string, h LanguageHighlighterF) (err error) {
	if len(names) == 0 || h == nil {
		return eb.Build().Strs("names", names).Errorf("a language needs at least one name and a highlighter")
	}
	norm := make([]string, 0, len(names))
	for _, n := range names {
		k := NormaliseLanguage(n)
		if k == "" {
			return eb.Build().Strs("names", names).Errorf("a language name is empty")
		}
		if _, builtin := builtinLanguages[k]; builtin {
			return eb.Build().Str("name", k).Errorf("the language is highlighted by codeview itself")
		}
		norm = append(norm, k)
	}
	languages.mu.Lock()
	defer languages.mu.Unlock()
	seen := make(map[string]struct{}, len(norm))
	for _, k := range norm {
		_, registered := languages.m[k]
		_, repeated := seen[k]
		if registered || repeated {
			return eb.Build().Str("name", k).Errorf("the language is already registered")
		}
		seen[k] = struct{}{}
	}
	for _, k := range norm {
		languages.m[k] = h
	}
	return
}

// HasLanguage reports whether [PrepareLanguage] highlights lang.
func HasLanguage(lang string) bool {
	k := NormaliseLanguage(lang)
	if _, ok := builtinLanguages[k]; ok {
		return true
	}
	languages.mu.RLock()
	_, ok := languages.m[k]
	languages.mu.RUnlock()
	return ok
}

// PrepareLanguage highlights src as the language lang names, built in or
// registered, through the package memo; ok is false for a language
// nothing highlights.
func PrepareLanguage(lang string, src string) (job typed.RetainedFffiHolderTyped[c.CodeViewJobS], ok bool) {
	k := NormaliseLanguage(lang)
	if prepare, builtin := builtinLanguages[k]; builtin {
		return prepare(src), true
	}
	languages.mu.RLock()
	h, ok := languages.m[k]
	languages.mu.RUnlock()
	if !ok {
		return
	}
	job = memo.prepare(memoKey{lang: langRegistered, name: k, src: src}, func() typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
		return buildFromSections(src, clampSpans(h(src), len(src)))
	})
	return
}

// clampSpans resolves spans against a source of n bytes: each is clipped
// to it, and empty spans are dropped.
func clampSpans(spans []ColourSpan, n int) (out []section) {
	out = make([]section, 0, len(spans))
	for _, s := range spans {
		start, end := max(s.Start, 0), min(s.End, n)
		if end <= start {
			continue
		}
		out = append(out, section{start: uint32(start), stop: uint32(end), col: s.Colour})
	}
	return
}
