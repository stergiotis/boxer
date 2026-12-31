package mdblocks

import "testing"

func TestSubKindOf(t *testing.T) {
	if subKindOf("```go\nx\n```", blockKindCode) != subKindCode || subKindOf("    indented", blockKindCode) != subKindNone {
		t.Fatal("code")
	}
	if subKindOf("| a |\n| - |\n| 1 |", blockKindTable) != subKindTable || subKindOf("| a |", blockKindTable) != subKindNone {
		t.Fatal("table")
	}
	if subKindOf("> [!note] T\n> body", blockKindCallout) != subKindCallout || subKindOf("> plain", blockKindCallout) != subKindNone {
		t.Fatal("callout")
	}
	if subKindOf("![alt](u.png)", blockKindParagraph) != subKindImage || subKindOf("![[f.png|300]]", blockKindParagraph) != subKindImage || subKindOf("text ![alt](u.png)", blockKindParagraph) != subKindNone {
		t.Fatal("image")
	}
}

func TestCodeSubRoundTrips(t *testing.T) {
	var s subState
	text := "```go\nfunc main() {}\n\n```"
	s.load(text, subKindCode, 0)
	if s.codeLang != "go" || s.codeBody != "func main() {}\n" || s.codeClose != "```" {
		t.Fatalf("%+v", s)
	}
	if s.compose() != text {
		t.Fatalf("round trip %q", s.compose())
	}
	s.codeLang = "rust"
	if s.compose() != "```rust\nfunc main() {}\n\n```" {
		t.Fatalf("%q", s.compose())
	}
	// unclosed fence, tilde fence inside a quote, and an empty body
	s.load("> ~~~~\n> x", subKindCode, 0)
	if s.codeOpenRun != "> ~~~~" || s.codeClose != "" || s.compose() != "> ~~~~\n> x" {
		t.Fatalf("%+v", s)
	}
	s.load("```\n```", subKindCode, 0)
	if s.codeBody != "" || s.codeClose != "```" || s.compose() != "```\n```" {
		t.Fatalf("empty: %+v %q", s, s.compose())
	}
}

func TestCalloutSubRoundTrips(t *testing.T) {
	var s subState
	text := "> [!warning]- Mind\n> first\n>\n> > nested"
	s.load(text, subKindCallout, 0)
	if s.calType != "warning" || s.calFold != "-" || s.calTitle != "Mind" || s.calBody != "first\n\n> nested" {
		t.Fatalf("%+v", s)
	}
	if s.compose() != text {
		t.Fatalf("round trip %q", s.compose())
	}
	s.calFold, s.calTitle = "", ""
	if s.compose() != "> [!warning]\n> first\n>\n> > nested" {
		t.Fatalf("%q", s.compose())
	}
}

func TestImageSubRoundTrips(t *testing.T) {
	var s subState
	s.load(`![An alt](pic.png "A title")`, subKindImage, 0)
	if s.imgAlt != "An alt" || s.imgTarget != "pic.png" || s.imgTit != "A title" || s.compose() != `![An alt](pic.png "A title")` {
		t.Fatalf("%+v %q", s, s.compose())
	}
	s.load("![[Engelbart.jpg|100x145]]", subKindImage, 0)
	if !s.imgWiki || s.imgTarget != "Engelbart.jpg" || s.imgSize != "100x145" || s.compose() != "![[Engelbart.jpg|100x145]]" {
		t.Fatalf("%+v", s)
	}
	s.imgSize = ""
	if s.compose() != "![[Engelbart.jpg]]" {
		t.Fatal(s.compose())
	}
}

func TestTableSubKeepsUntouchedRowsVerbatim(t *testing.T) {
	var s subState
	text := "| a  |  b |\n|:--|--:|\n| 1 | two \\| pipe |\n|3|4|"
	s.load(text, subKindTable, 0)
	if len(s.tbl.rows) != 3 || len(s.tbl.align) != 2 || s.tbl.rows[1][1] != "two | pipe" || s.tbl.rows[2][0] != "3" {
		t.Fatalf("%+v", s.tbl.rows)
	}
	if s.compose() != text {
		t.Fatalf("round trip:\n%q\n%q", s.compose(), text)
	}
	s.tbl.rows[2][1] = "four"
	want := "| a  |  b |\n|:--|--:|\n| 1 | two \\| pipe |\n| 3 | four |"
	if s.compose() != want {
		t.Fatalf("edited row only:\n%q\n%q", s.compose(), want)
	}
	s.tbl.insertColumn(s.tbl.cols())
	if s.compose() != "| a | b |  |\n| :-- | --: | --- |\n| 1 | two \\| pipe |  |\n| 3 | four |  |" {
		t.Fatalf("add column:\n%q", s.compose())
	}
}

func TestTableMoveCellAddsARowPastTheEnd(t *testing.T) {
	var s subState
	s.load("| a | b |\n| - | - |\n| 1 | 2 |", subKindTable, 0)
	if s.tbl.moveCell(1, 0, true, false) || s.tbl.focusR != 1 || s.tbl.focusC != 1 || len(s.tbl.rows) != 2 {
		t.Fatalf("tab: %+v", s)
	}
	if !s.tbl.moveCell(1, 1, true, false) || s.tbl.focusR != 2 || s.tbl.focusC != 0 || len(s.tbl.rows) != 3 {
		t.Fatalf("tab past the end adds a row: %d %d %d", s.tbl.focusR, s.tbl.focusC, len(s.tbl.rows))
	}
	s.tbl.moveCell(2, 0, true, true)
	if s.tbl.focusR != 1 || s.tbl.focusC != 1 {
		t.Fatalf("shift+tab: %d %d", s.tbl.focusR, s.tbl.focusC)
	}
	s.tbl.moveCell(0, 1, false, false)
	if s.tbl.focusR != 1 || s.tbl.focusC != 1 {
		t.Fatalf("enter: %d %d", s.tbl.focusR, s.tbl.focusC)
	}
}

func TestSubEditorWriteBackSplicesOnlyTheDifference(t *testing.T) {
	src := "intro\n\n```go\nx := 1\n```\n\nafter"
	e := newTestEditor(t, src)
	e.FocusAt(10)
	frame(e)
	if e.sub.kind != subKindCode || e.sub.codeBody != "x := 1" {
		t.Fatalf("sub not open: %+v", e.sub)
	}
	e.sub.codeBody = "x := 12"
	frame(e)
	if e.src != "intro\n\n```go\nx := 12\n```\n\nafter" {
		t.Fatalf("%q", e.src)
	}
	if n := len(e.hist.undo); n != 1 || e.hist.undo[0].new != "2" || e.hist.undo[0].old != "" {
		t.Fatalf("history: %+v", e.hist.undo)
	}
	if e.sub.kind != subKindCode || e.sub.codeBody != "x := 12" {
		t.Fatalf("sub lost after its own edit: %+v", e.sub)
	}
}

func TestLeavingASubEditorForAnotherBlockSplicesNothing(t *testing.T) {
	src := "```go\nx\n```\n\npara"
	e := newTestEditor(t, src)
	e.FocusAt(2)
	frame(e)
	if e.sub.kind != subKindCode {
		t.Fatal("sub not open")
	}
	// a click on the paragraph lands between frames
	e.openBlock(1, 14)
	frame(e)
	if e.src != src || e.sub.kind != subKindNone || e.buf != "para" {
		t.Fatalf("src %q sub %v buf %q", e.src, e.sub.kind, e.buf)
	}
}

func TestOpeningASubEditorRewritesNothing(t *testing.T) {
	for _, src := range []string{
		"``` go \nx\n```",
		"| a | b |\n| - | - |\n| 1 |",
		">body\n>\n>[!note]",
		"> [!note]\n>body",
		`![a](u  "t") `,
	} {
		e := newTestEditor(t, src)
		e.FocusAt(1)
		frame(e)
		frame(e)
		if e.src != src || len(e.hist.undo) != 0 {
			t.Errorf("%q: opened as %q with %d undo entries", src, e.src, len(e.hist.undo))
		}
	}
}

func TestEditingASubEditorFieldStillSplices(t *testing.T) {
	e := newTestEditor(t, "``` go \nx\n```")
	e.FocusAt(1)
	frame(e)
	e.sub.codeLang = "rust"
	frame(e)
	if e.src != "```rust\nx\n```" {
		t.Fatalf("%q", e.src)
	}
}
