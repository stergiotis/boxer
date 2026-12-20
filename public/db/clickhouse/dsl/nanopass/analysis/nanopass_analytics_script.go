package analysis

import (
	"strings"
)

// SplitStatements cuts a script at its top-level statement separators (`;`)
// and returns the non-empty statements in order, trimmed, without the
// separators. It skips semicolons inside single-quoted strings, double-quoted
// and backquoted identifiers, `$tag$...$tag$` heredoc strings, `--` / `//` /
// `#` line comments, and nested `/* ... */` block comments.
//
// Chunks containing only whitespace and comments (e.g. a trailing `-- done`
// after a final semicolon) are dropped. A text with no separator and at least
// one non-comment token comes back as one statement.
func SplitStatements(sql string) (stmts []string) {
	start := 0
	hasCode := false
	add := func(end int) {
		if !hasCode {
			return
		}
		if s := strings.TrimSpace(sql[start:end]); s != "" {
			stmts = append(stmts, s)
		}
	}
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case (c == '-' && i+1 < n && sql[i+1] == '-') ||
			(c == '/' && i+1 < n && sql[i+1] == '/') ||
			(c == '#' && isHashCommentStart(sql, i)):
			for i < n && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && sql[i+1] == '*':
			// ClickHouse nests block comments.
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if sql[i] == '/' && i+1 < n && sql[i+1] == '*' {
					depth++
					i += 2
				} else if sql[i] == '*' && i+1 < n && sql[i+1] == '/' {
					depth--
					i += 2
				} else {
					i++
				}
			}
		case c == '\'' || c == '"' || c == '`':
			hasCode = true
			q := c
			i++
			for i < n {
				if sql[i] == '\\' && i+1 < n {
					i += 2
				} else if sql[i] == q {
					if i+1 < n && sql[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				} else {
					i++
				}
			}
		case c == '$':
			hasCode = true
			// A heredoc only opens at a token boundary (not inside an identifier
			// like `a$b$c`) and only when a matching closing delimiter exists.
			if i == 0 || !isIdentByte(sql[i-1]) {
				if end, ok := scanHeredoc(sql, i); ok {
					i = end
					continue
				}
			}
			i++
		case c == ';':
			add(i)
			start = i + 1
			hasCode = false
			i++
		default:
			hasCode = true
			i++
		}
	}
	add(n)
	return
}

// isHashCommentStart reports whether `#` at sql[i] starts a ClickHouse hash
// comment (`# ` / `#!` / `#\t` / `#\n` / trailing `#`).
func isHashCommentStart(sql string, i int) bool {
	if i+1 >= len(sql) {
		return true
	}
	next := sql[i+1]
	return next == ' ' || next == '!' || next == '\t' || next == '\r' || next == '\n'
}

// scanHeredoc scans a ClickHouse `$tag$...$tag$` raw string literal starting
// at sql[start] == '$'. Returns the byte offset past the closing delimiter and
// true only when both opening and closing `$tag$` delimiters exist (ClickHouse
// treats an unmatched `$tag$` as an identifier, not an unterminated string).
func scanHeredoc(sql string, start int) (end int, ok bool) {
	n := len(sql)
	j := start + 1
	for j < n && isHeredocTagByte(sql[j]) {
		j++
	}
	if j >= n || sql[j] != '$' {
		return 0, false
	}
	delim := sql[start : j+1]
	rest := sql[j+1:]
	idx := strings.Index(rest, delim)
	if idx < 0 {
		return 0, false
	}
	return j + 1 + idx + len(delim), true
}

func isIdentByte(c byte) bool {
	return isHeredocTagByte(c) || c == '$'
}

func isHeredocTagByte(c byte) bool {
	return c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}
