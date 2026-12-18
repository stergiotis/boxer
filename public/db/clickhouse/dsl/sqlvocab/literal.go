package sqlvocab

import "strings"

var clickhouseStringEscaper = strings.NewReplacer(
	`\`, `\\`,
	`'`, `\'`,
	"\x00", `\0`,
)

// QuoteString renders s as a single-quoted ClickHouse SQL string literal,
// escaping embedded backslashes, single quotes, and NUL bytes.
func QuoteString(s string) (quoted string) {
	quoted = "'" + clickhouseStringEscaper.Replace(s) + "'"
	return
}
