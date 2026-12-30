package pijul

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// FormatCellLine renders one [KVLine] to the canonical single-line
// flat-KV text the backends store as a pushoutgraph node's content:
// `<path> <quoted-value>\n` (value strconv.Quote'd, trailing newline
// included). Exported so out-of-package tooling — notably the external
// GUI demo's draft-diff preview, which must format lines byte-identically to what
// the backend records or [patch.LineDiff] reports spurious changes —
// can reference the canonical formatter instead of keeping a drift-prone
// copy.
func FormatCellLine(c KVLine) (s string) {
	s = formatCellLine(c)
	return
}

// formatCellLine renders one [KVLine] to a single line of flat-KV text
// including the trailing newline.
func formatCellLine(c KVLine) (s string) {
	s = c.Path + " " + strconv.Quote(c.Value) + "\n"
	return
}

// SplitKVLine is the inverse of [FormatCellLine]: it parses a single
// flat-KV line (with or without its trailing newline) into path and
// strconv.Unquote'd value. ok is false when the line does not match the
// `<path> <quoted-value>` shape (e.g. a conflict side-marker node), so
// callers can use it as a "not a clean cell line" signal.
func SplitKVLine(line string) (path string, value string, ok bool) {
	path, value, ok = splitKVLine(strings.TrimSuffix(line, "\n"))
	return
}

// splitKVLine parses one `<path> <quoted-value>` cell line. The value is
// a strconv.Quote'd string literal — the exact inverse of
// [formatCellLine] — so quotes, backslashes, and escaped newlines in
// values round-trip byte-exactly.
func splitKVLine(line string) (path string, value string, ok bool) {
	parts := strings.SplitN(line, " ", 2)
	if len(parts) < 2 {
		return
	}
	v, uerr := strconv.Unquote(parts[1])
	if uerr != nil {
		return
	}
	path = parts[0]
	value = v
	ok = true
	return
}

// ValidateCellPaths rejects cell paths that cannot survive the
// `<path> <quoted-value>` line format: the path must be non-empty and
// free of spaces (the separator), tabs, quotes, carriage returns, and
// newlines. Values are unrestricted — quoting handles them.
func ValidateCellPaths(cells []KVLine) (err error) {
	err = validateCellPaths(cells)
	return
}

func validateCellPaths(cells []KVLine) (err error) {
	for _, c := range cells {
		if c.Path == "" || strings.ContainsAny(c.Path, " \"\n\r\t") {
			err = eb.Build().Str("path", c.Path).Errorf("invalid cell path: must be non-empty, without whitespace or quotes")
			return
		}
	}
	return
}
