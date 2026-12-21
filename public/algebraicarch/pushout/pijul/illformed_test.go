package pijul

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/envelope"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/repo/filestore"
)

// A repo that holds an ill-formed patch from before the engine refused them
// can still be edited: the node that replaces an ill-formed one takes
// a place the engine admits, and the order is linear again.
func TestSetAndRecord_OnAnIllFormedGraph(tt *testing.T) {
	ctx := context.Background()
	self := t.NodeID{Patch: t.PlaceholderHash}
	root := []t.NodeID{t.RootNodeID}
	node := func(up, down []t.NodeID) patch.Change {
		return patch.Change{Kind: patch.ChangeKindNewNode, NodeID: self, Content: []byte(formatCellLine(KVLine{Path: "a", Value: "1"})), UpContext: up, DownContext: down}
	}
	loop := patch.Change{Kind: patch.ChangeKindNewEdge, Src: self, Dest: self}
	for name, changes := range map[string][]patch.Change{
		"no parent":                    {node(nil, nil)},
		"before the root":              {node(nil, root)},
		"a cycle through root":         {node(root, root)},
		"an edge to itself":            {node(root, nil), loop},
		"an edge to itself, no parent": {node(nil, nil), loop},
	} {
		tt.Run(name, func(tt *testing.T) {
			b := NewPushoutBackend()
			pr := b.NewRepo("alice", tt.TempDir()).(*PushoutRepo)
			st, err := filestore.Open(filepath.Join(pr.Path(), ".pushout"))
			require.NoError(tt, err)
			reg, err := NewEnvelopeRegistry()
			require.NoError(tt, err)
			p := patch.NewPatch("old", "", nil, changes)
			require.ErrorIs(tt, p.CheckForm(), patch.ErrIllFormed)
			framed, err := reg.Encode(WireCodecName, envelope.EnvelopeV1{Patch: p, Producer: "old", Timestamp: time.Unix(1, 0)})
			require.NoError(tt, err)
			require.NoError(tt, st.PutEnvelope(ctx, p.Hash, framed))
			require.NoError(tt, st.AppendApplied(ctx, p.Hash))
			require.NoError(tt, st.Close())

			_, err = pr.Init(ctx)
			require.NoError(tt, err)
			defer func() { _ = pr.Close(ctx) }()
			var want []string
			held, _ := stateCells(tt, pr)
			for i := range held {
				if held[i].Path == "a" {
					held[i].Value = "2"
				}
				want = append(want, held[i].Path+" "+held[i].Value)
			}
			mustRecord(tt, pr, held, "alice", "edit")
			var got []string
			cells, _ := stateCells(tt, pr)
			for _, c := range cells {
				require.Nil(tt, c.Conflict)
				got = append(got, c.Path+" "+c.Value)
			}
			require.ElementsMatch(tt, want, got)
			require.NoError(tt, pr.Engine().View(ctx, func(v repo.ViewI) error {
				require.NotNil(tt, v.LinearOrder())
				return nil
			}))
			assertRepoInvariants(tt, pr)
		})
	}
}
