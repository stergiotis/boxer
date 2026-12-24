package mdline

import "testing"

func TestInsertBlockStandsAlone(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		at        int
		want      string
	}{
		{"into an empty document", "", 0, "@"},
		{"after a paragraph at the end", "one", 1, "one\n\n@"},
		{"after a paragraph and its newline", "one\n", 2, "one\n\n@\n"},
		{"on the empty last line", "one\n", 4, "one\n\n@"},
		{"between two paragraphs", "one\n\ntwo", 1, "one\n\n@\n\ntwo"},
		{"on the blank line between them", "one\n\ntwo", 4, "one\n\n@\n\ntwo"},
		{"on the middle of three", "one\n\n\n\ntwo", 5, "one\n\n@\n\ntwo"},
		{"in place of blanks", "one\n\n  \n\ntwo", 6, "one\n\n@\n\ntwo"},
		{"above everything", "\n\ntwo", 0, "@\n\ntwo"},
		{"past the end", "one", 99, "one\n\n@"},
	} {
		lo, hi, ins, head := InsertBlock(tc.src, tc.at, "@")
		if got := tc.src[:lo] + ins + tc.src[hi:]; got != tc.want || ins[head] != '@' {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
