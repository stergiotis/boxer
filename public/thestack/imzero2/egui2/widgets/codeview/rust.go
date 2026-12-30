package codeview

import (
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

type rustCatE uint8

const (
	rustCatPlain rustCatE = iota
	rustCatKeyword
	rustCatType
	rustCatFunc
	rustCatMacro
	rustCatLifetime
	rustCatAttribute
	rustCatBool
	rustCatString
	rustCatNumber
	rustCatComment
	rustCatDocComment
)

var rustColors [rustCatDocComment + 1]color.Color
var rustSpec highlighterSpec

var rustKeywords = map[string]bool{
	"as": true, "async": true, "await": true, "break": true, "const": true,
	"continue": true, "crate": true, "dyn": true, "else": true, "enum": true,
	"extern": true, "fn": true, "for": true, "if": true, "impl": true,
	"in": true, "let": true, "loop": true, "match": true, "mod": true,
	"move": true, "mut": true, "pub": true, "ref": true, "return": true,
	"self": true, "Self": true, "static": true, "struct": true, "super": true,
	"trait": true, "type": true, "union": true, "unsafe": true, "use": true,
	"where": true, "while": true,
}

var rustBuiltinTypes = map[string]bool{
	"bool": true, "char": true, "str": true,
	"i8": true, "i16": true, "i32": true, "i64": true, "i128": true, "isize": true,
	"u8": true, "u16": true, "u32": true, "u64": true, "u128": true, "usize": true,
	"f32": true, "f64": true,
	"Option": true, "Result": true, "Some": true, "None": true, "Ok": true, "Err": true,
	"String": true, "Vec": true, "Box": true, "Rc": true, "Arc": true,
	"Cow": true, "Pin": true, "Send": true, "Sync": true, "Sized": true,
	"Copy": true, "Clone": true, "Default": true, "Drop": true,
}

func init() {
	defaultColor := internPlain()
	rustColors[rustCatPlain] = defaultColor
	rustColors[rustCatKeyword] = internRgb(86, 156, 214)
	rustColors[rustCatType] = internRgb(78, 201, 176)
	rustColors[rustCatFunc] = internRgb(220, 220, 170)
	rustColors[rustCatMacro] = internRgb(197, 134, 192)
	rustColors[rustCatLifetime] = internRgb(215, 186, 125)
	rustColors[rustCatAttribute] = internRgb(155, 155, 155)
	rustColors[rustCatBool] = internRgb(197, 134, 192)
	rustColors[rustCatString] = internRgb(206, 145, 120)
	rustColors[rustCatNumber] = internRgb(181, 206, 168)
	rustColors[rustCatComment] = internRgb(106, 153, 85)
	rustColors[rustCatDocComment] = internRgb(96, 139, 78)

	rustSpec = highlighterSpec{
		highlight:   rustHighlight,
		gutterColor: internRgb(96, 96, 96),
		plainColor:  defaultColor,
		tabReplace:  goTabExpansion,
	}
}

func rustHighlight(src string) (out []section) {
	n := len(src)
	out = make([]section, 0, n/16+8)
	emit := func(start, stop int, cat rustCatE) {
		if stop <= start {
			return
		}
		col := rustColors[cat]
		if len(out) > 0 && out[len(out)-1].stop == uint32(start) && out[len(out)-1].col == col {
			out[len(out)-1].stop = uint32(stop)
			return
		}
		out = append(out, section{start: uint32(start), stop: uint32(stop), col: col})
	}

	prevKw := ""
	i := 0
	for i < n {
		b := src[i]

		// Line comments (//, ///, //!).
		if b == '/' && i+1 < n && src[i+1] == '/' {
			start := i
			cat := rustCatComment
			if i+2 < n && (src[i+2] == '/' || src[i+2] == '!') {
				if !(src[i+2] == '/' && i+3 < n && src[i+3] == '/') {
					cat = rustCatDocComment
				}
			}
			for i < n && src[i] != '\n' {
				i++
			}
			emit(start, i, cat)
			continue
		}

		// Nested block comments (/* ... */).
		if b == '/' && i+1 < n && src[i+1] == '*' {
			start := i
			cat := rustCatComment
			if i+2 < n && (src[i+2] == '!' || (src[i+2] == '*' && !(i+3 < n && (src[i+3] == '*' || src[i+3] == '/')))) {
				cat = rustCatDocComment
			}
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if src[i] == '/' && i+1 < n && src[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			emit(start, i, cat)
			continue
		}

		// Attributes (#[...] or #![...]).
		if b == '#' && ((i+1 < n && src[i+1] == '[') || (i+2 < n && src[i+1] == '!' && src[i+2] == '[')) {
			start := i
			i++
			if src[i] == '!' {
				i++
			}
			depth := 0
			for i < n {
				if end, ok := scanRustRawString(src, i); ok {
					i = end
					continue
				}
				ch := src[i]
				if ch == '"' {
					i = scanRustQuoted(src, i)
					continue
				}
				if ch == '\'' {
					if end, ok := scanRustCharLit(src, i); ok {
						i = end
						continue
					}
				}
				if ch == '[' {
					depth++
				} else if ch == ']' {
					depth--
					i++
					if depth <= 0 {
						break
					}
					continue
				}
				i++
			}
			emit(start, i, rustCatAttribute)
			prevKw = ""
			continue
		}

		// Raw strings: r"...", r#"..."#, br"...", br#"..."#, cr"...", cr#"..."#.
		if end, ok := scanRustRawString(src, i); ok {
			emit(i, end, rustCatString)
			i = end
			prevKw = ""
			continue
		}

		// Prefixed strings/chars: b"...", c"...", b'a'.
		if (b == 'b' || b == 'c') && i+1 < n && src[i+1] == '"' {
			end := scanRustQuoted(src, i+1)
			emit(i, end, rustCatString)
			i = end
			prevKw = ""
			continue
		}
		if b == 'b' && i+1 < n && src[i+1] == '\'' {
			if end, ok := scanRustCharLit(src, i+1); ok {
				emit(i, end, rustCatString)
				i = end
				prevKw = ""
				continue
			}
		}

		// Double-quoted strings.
		if b == '"' {
			end := scanRustQuoted(src, i)
			emit(i, end, rustCatString)
			i = end
			prevKw = ""
			continue
		}

		// Char literal vs lifetime ('a, 'static, '_).
		if b == '\'' {
			if end, ok := scanRustCharLit(src, i); ok {
				emit(i, end, rustCatString)
				i = end
				prevKw = ""
				continue
			}
			if i+1 < n && isRustIdentStart(src[i+1]) {
				start := i
				i++
				for i < n && isRustIdentCont(src[i]) {
					i++
				}
				emit(start, i, rustCatLifetime)
				prevKw = ""
				continue
			}
			emit(i, i+1, rustCatPlain)
			i++
			prevKw = ""
			continue
		}

		// Numeric literals.
		if b >= '0' && b <= '9' {
			start := i
			i = scanRustNumber(src, i)
			emit(start, i, rustCatNumber)
			prevKw = ""
			continue
		}

		// Identifiers, keywords, types, functions, and macros.
		if isRustIdentStart(b) || (b >= utf8.RuneSelf && isRustUnicodeIdentStart(src[i:])) {
			start := i
			// Raw identifier r#ident.
			if b == 'r' && i+2 < n && src[i+1] == '#' && isRustIdentStart(src[i+2]) {
				i += 2
			}
			for i < n {
				if isRustIdentCont(src[i]) {
					i++
					continue
				}
				if src[i] >= utf8.RuneSelf {
					r, sz := utf8.DecodeRuneInString(src[i:])
					if r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
						i += sz
						continue
					}
				}
				break
			}
			word := src[start:i]
			cat := classifyRustIdent(src, word, i, prevKw)
			if cat == rustCatMacro && i < n && src[i] == '!' {
				i++
			}
			emit(start, i, cat)
			if cat == rustCatKeyword {
				prevKw = word
			} else {
				prevKw = ""
			}
			continue
		}

		// Whitespace preserves prevKw so `fn foo` / `struct Bar` classify foo/Bar.
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			start := i
			for i < n && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
				i++
			}
			emit(start, i, rustCatPlain)
			continue
		}

		// Punctuation / operators.
		start := i
		_, sz := utf8.DecodeRuneInString(src[i:])
		if sz <= 0 {
			sz = 1
		}
		i += sz
		emit(start, i, rustCatPlain)
		prevKw = ""
	}
	return out
}

func classifyRustIdent(src string, word string, after int, prevKw string) rustCatE {
	if word == "true" || word == "false" {
		return rustCatBool
	}
	if rustKeywords[word] {
		return rustCatKeyword
	}
	if after < len(src) && src[after] == '!' && !(after+1 < len(src) && src[after+1] == '=') {
		return rustCatMacro
	}
	if prevKw == "fn" {
		return rustCatFunc
	}
	if prevKw == "struct" || prevKw == "enum" || prevKw == "trait" || prevKw == "type" || prevKw == "union" {
		return rustCatType
	}
	if rustBuiltinTypes[word] {
		return rustCatType
	}
	// PascalCase convention for user-defined types/traits/variants.
	if len(word) > 0 && word[0] >= 'A' && word[0] <= 'Z' && !isAllUpperRust(word) {
		return rustCatType
	}
	// Function call heuristic: identifier followed by '('.
	j := after
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	if j < len(src) && src[j] == '(' {
		return rustCatFunc
	}
	return rustCatPlain
}

func isAllUpperRust(s string) bool {
	hasLetter := false
	for i := range len(s) {
		b := s[i]
		if b >= 'a' && b <= 'z' {
			return false
		}
		if b >= 'A' && b <= 'Z' {
			hasLetter = true
		}
	}
	return hasLetter && len(s) > 1
}

func isRustIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isRustIdentCont(b byte) bool {
	return isRustIdentStart(b) || (b >= '0' && b <= '9')
}

func isRustUnicodeIdentStart(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r != utf8.RuneError && unicode.IsLetter(r)
}

func scanRustQuoted(src string, quotePos int) int {
	i := quotePos + 1
	for i < len(src) {
		if src[i] == '\\' {
			i += 2
			if i > len(src) {
				return len(src)
			}
			continue
		}
		if src[i] == '"' {
			return i + 1
		}
		i++
	}
	return len(src)
}

func scanRustRawString(src string, start int) (end int, ok bool) {
	n := len(src)
	i := start
	if i < n && (src[i] == 'b' || src[i] == 'c') {
		i++
	}
	if i >= n || src[i] != 'r' {
		return 0, false
	}
	i++
	hashes := 0
	for i < n && src[i] == '#' {
		hashes++
		i++
	}
	if i >= n || src[i] != '"' {
		return 0, false
	}
	i++
	for i < n {
		if src[i] == '"' {
			j := i + 1
			matched := 0
			for matched < hashes && j < n && src[j] == '#' {
				matched++
				j++
			}
			if matched == hashes {
				return j, true
			}
		}
		i++
	}
	return n, true
}

func scanRustCharLit(src string, start int) (end int, ok bool) {
	n := len(src)
	if start+2 >= n || src[start] != '\'' {
		return 0, false
	}
	i := start + 1
	if src[i] == '\\' {
		i++
		if i >= n {
			return 0, false
		}
		switch src[i] {
		case 'n', 'r', 't', '\\', '0', '\'', '"':
			i++
		case 'x':
			if i+2 >= n || !isRustHexDigit(src[i+1]) || !isRustHexDigit(src[i+2]) {
				return 0, false
			}
			i += 3
		case 'u':
			i++
			if i >= n || src[i] != '{' {
				return 0, false
			}
			for i < n && src[i] != '}' && src[i] != '\n' {
				i++
			}
			if i >= n || src[i] != '}' {
				return 0, false
			}
			i++
		default:
			return 0, false
		}
	} else if src[i] == '\'' || src[i] == '\n' {
		return 0, false
	} else {
		_, sz := utf8.DecodeRuneInString(src[i:])
		if sz <= 0 {
			return 0, false
		}
		i += sz
	}
	if i < n && src[i] == '\'' {
		return i + 1, true
	}
	return 0, false
}

func scanRustNumber(src string, start int) int {
	n := len(src)
	i := start
	if i+1 < n && src[i] == '0' && (src[i+1] == 'x' || src[i+1] == 'X' || src[i+1] == 'b' || src[i+1] == 'B' || src[i+1] == 'o' || src[i+1] == 'O') {
		i += 2
		for i < n && (isRustHexDigit(src[i]) || src[i] == '_') {
			i++
		}
	} else {
		for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
			i++
		}
		if i+1 < n && src[i] == '.' && src[i+1] >= '0' && src[i+1] <= '9' {
			i++
			for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
				i++
			}
		}
		if i < n && (src[i] == 'e' || src[i] == 'E') {
			j := i + 1
			if j < n && (src[j] == '+' || src[j] == '-') {
				j++
			}
			if j < n && src[j] >= '0' && src[j] <= '9' {
				i = j
				for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
					i++
				}
			}
		}
	}
	// Optional numeric type suffix (e.g. u64, i32, f64, usize).
	for i < n && isRustIdentCont(src[i]) {
		i++
	}
	return i
}

func isRustHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// BuildRust highlights Rust source and returns a retained CodeViewJob.
func BuildRust(src string) typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
	return build(rustSpec, src)
}

// PrepareRust highlights Rust source through the package memo.
func PrepareRust(src string) typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
	return memo.prepare(memoKey{lang: langRust, src: src}, func() typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
		return build(rustSpec, src)
	})
}

// BuildRustLines highlights src and renders the byte slice covering 1-based
// lines [firstLine, lastLine] (inclusive) with a right-aligned line-number gutter.
func BuildRustLines(src string, firstLine int32, lastLine int32) typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
	return buildLines(rustSpec, src, firstLine, lastLine)
}

// PrepareRustLines renders a Rust line window through the package memo.
func PrepareRustLines(src string, firstLine int32, lastLine int32) typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
	return memo.prepare(
		memoKey{lang: langRustLines, firstLine: firstLine, lastLine: lastLine, src: src},
		func() typed.RetainedFffiHolderTyped[c.CodeViewJobS] {
			return buildLines(rustSpec, src, firstLine, lastLine)
		})
}
