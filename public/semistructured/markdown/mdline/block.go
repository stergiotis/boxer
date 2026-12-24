package mdline

import "strings"

// BlockType is a kind of block a person can insert: its name, the source it
// starts out as, and where in it the caret goes, in bytes.
type BlockType struct {
	Name  string
	Text  string
	Caret int
}

// BlockTypes are the kinds, in the order a menu lists them: the block
// editor's slash menu and mdedit's Insert menu, from one table.
var BlockTypes = []BlockType{
	{"Heading 1", "# ", 2},
	{"Heading 2", "## ", 3},
	{"Heading 3", "### ", 4},
	{"Bulleted list", "- ", 2},
	{"Numbered list", "1. ", 3},
	{"Task list", "- [ ] ", 6},
	{"Quote", "> ", 2},
	{"Callout", "> [!note]\n> ", 12},
	{"Code block", "```\n\n```", 4},
	{"Table", "| a | b |\n| --- | --- |\n|  |  |", 2},
	{"Image", "![alt](url)", 2},
	{"Divider", "---", 3},
}

// InsertBlock puts text into src as a block of its own at the line that at is
// on: in place of a line with nothing on it, else after the line. What
// replaces [lo, hi) is ins, text with the blank lines a block needs on the
// sides where the document goes on; it starts head bytes into ins. at must
// not be inside a block that goes on below its line, which would be cut in
// two.
func InsertBlock(src string, at int, text string) (lo, hi int, ins string, head int) {
	at = min(max(at, 0), len(src))
	lo = LineStart(src, at)
	hi = len(src)
	if i := strings.IndexByte(src[at:], '\n'); i >= 0 {
		hi = at + i
	}
	if strings.TrimSpace(src[lo:hi]) != "" {
		lo = hi
	}
	before, after := "", ""
	if above := src[:lo]; strings.TrimSpace(above) != "" {
		before = strings.Repeat("\n", max(2-(len(above)-len(strings.TrimRight(above, "\n"))), 0))
	}
	if below := src[hi:]; strings.TrimSpace(below) != "" {
		after = strings.Repeat("\n", max(2-(len(below)-len(strings.TrimLeft(below, "\n"))), 0))
	}
	return lo, hi, before + text + after, len(before)
}
