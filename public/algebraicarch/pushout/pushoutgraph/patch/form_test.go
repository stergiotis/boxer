package patch

import (
	"errors"
	"testing"

	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

func TestCheckForm(tt *testing.T) {
	self := func(i uint64) t.NodeID { return t.NodeID{Patch: t.PlaceholderHash, Index: i} }
	other := t.NodeID{Patch: t.PatchHash{7}}
	root := []t.NodeID{t.RootNodeID}
	node := Change{Kind: ChangeKindNewNode, NodeID: self(0), Content: []byte("x\n"), UpContext: root}
	with := func(c Change, edit func(c *Change)) Change { edit(&c); return c }
	del := Change{Kind: ChangeKindDeleteNode, NodeID: other}
	edge := Change{Kind: ChangeKindNewEdge, Src: other, Dest: self(0)}

	for _, tc := range []struct {
		name    string
		changes []Change
		ok      bool
	}{
		{"a node below the root", []Change{node}, true},
		{"a node between two others", []Change{with(node, func(c *Change) { c.UpContext = []t.NodeID{other}; c.DownContext = []t.NodeID{self(1)} })}, true},
		{"an edge from the root", []Change{with(edge, func(c *Change) { c.Src = t.RootNodeID })}, true},
		{"one node deleted twice", []Change{del, del}, true},
		{"a cycle over two nodes", []Change{node, edge, {Kind: ChangeKindNewEdge, Src: self(0), Dest: other}}, true},
		{"no up-context", []Change{with(node, func(c *Change) { c.UpContext = nil })}, false},
		{"a node before the root", []Change{with(node, func(c *Change) { c.DownContext = root })}, false},
		{"an edge into the root", []Change{with(edge, func(c *Change) { c.Dest = t.RootNodeID })}, false},
		{"an edge from the root to itself", []Change{{Kind: ChangeKindNewEdge}}, false},
		{"an edge from a node to itself", []Change{with(edge, func(c *Change) { c.Dest = c.Src })}, false},
		{"a new node with an edge source", []Change{with(node, func(c *Change) { c.Src = other })}, false},
		{"a deletion with content", []Change{with(del, func(c *Change) { c.Content = []byte("hidden") })}, false},
		{"a deletion with a context", []Change{with(del, func(c *Change) { c.UpContext = root })}, false},
		{"an edge with content", []Change{with(edge, func(c *Change) { c.Content = []byte("hidden") })}, false},
		{"an edge with a node", []Change{with(edge, func(c *Change) { c.NodeID = other })}, false},
		{"a defect in a later change", []Change{node, with(del, func(c *Change) { c.Dest = other })}, false},
		{"deletion of the root node", []Change{{Kind: ChangeKindDeleteNode, NodeID: t.RootNodeID}}, false},
	} {
		tt.Run(tc.name, func(tt *testing.T) {
			if err := CheckChangesForm(tc.changes); tc.ok != (err == nil) || (err != nil && !errors.Is(err, ErrIllFormed)) {
				tt.Errorf("CheckChangesForm: err = %v, want ok = %v", err, tc.ok)
			}
			// As built, before the fixup of the self-references, and after it.
			for stage, p := range map[string]*Patch{"raw": {Changes: tc.changes}, "hashed": NewPatch("a", "", nil, tc.changes)} {
				err := p.CheckForm()
				if tc.ok != (err == nil) || (err != nil && !errors.Is(err, ErrIllFormed)) {
					tt.Errorf("%s: err = %v, want ok = %v", stage, err, tc.ok)
				}
			}
		})
	}

	tt.Run("unknown change kind", func(tt *testing.T) {
		bad := []Change{{Kind: ChangeKindE(99)}}
		if err := CheckChangesForm(bad); !errors.Is(err, ErrIllFormed) {
			tt.Fatalf("CheckChangesForm(unknown kind) = %v, want ErrIllFormed", err)
		}
		if err := (&Patch{Changes: bad}).CheckForm(); !errors.Is(err, ErrIllFormed) {
			tt.Fatalf("CheckForm(unknown kind) = %v, want ErrIllFormed", err)
		}
	})
}
