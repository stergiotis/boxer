package pijul

import (
	"context"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/store"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// TestFormatSplitCellLine_RoundTrip locks the exported single-cell
// contract the external GUI demo's draft-diff preview relies on: a value with
// quotes, backslashes, a tab and non-ASCII must round-trip through
// FormatCellLine -> SplitKVLine unchanged, and SplitKVLine must tolerate
// the trailing newline FormatCellLine appends. Non-conforming lines
// report ok=false.
func TestFormatSplitCellLine_RoundTrip(tt *testing.T) {
	for _, value := range []string{
		"plain",
		"",
		`has "quotes"`,
		`back\slash`,
		"tab\tinside",
		"unicode-π-é",
		`{"json":"v"}`,
	} {
		line := FormatCellLine(KVLine{Path: "/contact/email", Value: value})
		if !strings.HasSuffix(line, "\n") {
			tt.Errorf("FormatCellLine(%q) missing trailing newline: %q", value, line)
		}
		path, got, ok := SplitKVLine(line)
		if !ok {
			tt.Errorf("SplitKVLine(%q) ok=false, want true", line)
			continue
		}
		if path != "/contact/email" || got != value {
			tt.Errorf("round-trip %q: got (%q, %q), want (/contact/email, %q)", value, path, got, value)
		}
	}
	for _, bad := range []string{"", "no-space", "path unquoted", ">>>>>>> 1"} {
		if _, _, ok := SplitKVLine(bad); ok {
			tt.Errorf("SplitKVLine(%q) ok=true, want false", bad)
		}
	}
}

func TestValidateCellPaths_RejectsWhitespaceAndQuotes(tt *testing.T) {
	for _, bad := range []string{"", "a b", `a"b`, "a\nb", "a\tb", "a\rb"} {
		if err := ValidateCellPaths([]KVLine{{Path: bad, Value: "v"}}); err == nil {
			tt.Fatalf("expected path %q to be rejected", bad)
		}
	}
	if err := ValidateCellPaths([]KVLine{{Path: "/valid/path_1", Value: "has spaces\tand\nnewlines"}}); err != nil {
		tt.Fatalf("valid path rejected: %v", err)
	}
}

func FuzzCellLineRoundTrip(f *testing.F) {
	f.Add("k", "v")
	f.Add("len", `2"`)
	f.Add("q", `a"b\c"`)
	f.Add("m", "line1\nline2")
	f.Add("e", "")
	f.Fuzz(func(tt *testing.T, path, value string) {
		if validateCellPaths([]KVLine{{Path: path, Value: value}}) != nil {
			tt.Skip("path rejected by validation")
		}
		line := formatCellLine(KVLine{Path: path, Value: value})
		gotPath, gotValue, ok := splitKVLine(strings.TrimSuffix(line, "\n"))
		if !ok {
			tt.Fatalf("formatCellLine output unparseable: %q", line)
		}
		if gotPath != path || gotValue != value {
			tt.Fatalf("round-trip mismatch: (%q,%q) -> %q -> (%q,%q)", path, value, line, gotPath, gotValue)
		}
	})
}

// commonAnchors must exclude all nodes in conflictNodes (so a cycle between
// siblings never anchors onto a sibling being deleted) and select anchors
// deterministically across opposite insertion orders.
func TestCommonAnchors_CycleExclusionAndDeterminism(tt *testing.T) {
	p1 := t.PatchHash{0x11}
	p2 := t.PatchHash{0x22}
	p3 := t.PatchHash{0x33}
	a := t.NodeID{Patch: p1, Index: 0}
	b := t.NodeID{Patch: p2, Index: 0}
	tail := t.NodeID{Patch: p3, Index: 0}

	g := store.New()
	if err := g.AddNode(a, []byte("k \"a\"\n"), p1, []t.NodeID{t.RootNodeID}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddNode(b, []byte("k \"b\"\n"), p2, []t.NodeID{a}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddEdge(b, a, p2); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddNode(tail, []byte("t \"z\"\n"), p3, []t.NodeID{b}, nil); err != nil {
		tt.Fatal(err)
	}

	up, down := commonAnchors(g, []t.NodeID{a, b})
	if len(up) != 1 || up[0] != t.RootNodeID {
		tt.Fatalf("expected up=[root] excluding cycle members, got %v", up)
	}
	if len(down) != 1 || down[0] != tail {
		tt.Fatalf("expected down=[tail] excluding cycle members, got %v", down)
	}
	// Swapping input order must yield identical anchors.
	up2, down2 := commonAnchors(g, []t.NodeID{b, a})
	if len(up2) != 1 || up2[0] != up[0] || len(down2) != 1 || down2[0] != down[0] {
		tt.Fatalf("anchors depended on input order: (%v,%v) vs (%v,%v)", up, down, up2, down2)
	}
}

// Clean duplicate-key rows must stay clean KVLines when another path in the
// same graph is conflicted (State must agree with changesForResolution).
func TestState_CleanDuplicateKeyNotReportedAsConflict(tt *testing.T) {
	ctx := context.Background()
	b := NewPushoutBackend()
	alice := newTestRepo(tt, b, "alice")
	// Base has a clean duplicate-key path ("dup") and a normal path ("x").
	mustRecord(tt, alice, []KVLine{
		{Path: "dup", Value: "1"},
		{Path: "dup", Value: "2"},
		{Path: "x", Value: "base"},
	}, "alice", "base")

	bobI, _, err := b.Clone(ctx, alice, tt.TempDir(), "bob")
	if err != nil {
		tt.Fatal(err)
	}
	bob := bobI.(*PushoutRepo)

	// Diverge only on "x".
	mustRecord(tt, alice, []KVLine{
		{Path: "dup", Value: "1"},
		{Path: "dup", Value: "2"},
		{Path: "x", Value: "alice"},
	}, "alice", "alice x")
	mustRecord(tt, bob, []KVLine{
		{Path: "dup", Value: "1"},
		{Path: "dup", Value: "2"},
		{Path: "x", Value: "bob"},
	}, "bob", "bob x")

	_, hadConflict, err := bob.Pull(ctx, alice)
	if err != nil || !hadConflict {
		tt.Fatalf("expected conflict on x: hadConflict=%v err=%v", hadConflict, err)
	}

	cells, _ := stateCells(tt, bob)
	dupClean := 0
	xConflicted := false
	for _, c := range cells {
		if c.Path == "dup" {
			if c.Conflict != nil {
				tt.Fatalf("clean duplicate-key path reported as ConflictData: %+v", c)
			}
			dupClean++
		}
		if c.Path == "x" && c.Conflict != nil {
			xConflicted = true
		}
	}
	if dupClean != 2 || !xConflicted {
		tt.Fatalf("expected 2 clean dup rows and 1 conflicted x row, got cells=%+v", cells)
	}
	_ = patch.ChangeKindNewNode // keep import clear if needed
}
