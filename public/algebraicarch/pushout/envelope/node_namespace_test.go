package envelope

import (
	"errors"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// rejectedBothWays asserts that p is refused on encode and, written past the
// guard with the raw codec, on decode.
func rejectedBothWays(tt *testing.T, p *patch.Patch, want error) {
	tt.Helper()
	reg := testRegistry(tt)
	env := EnvelopeV1{Patch: p, Producer: "mallory", Timestamp: time.Unix(0, 0).UTC()}
	if _, err := reg.Encode(CBORV1Name, env); !errors.Is(err, want) {
		tt.Fatalf("encode: expected %v, got: %v", want, err)
	}
	payload, err := CBORV1{}.Encode(env)
	if err != nil {
		tt.Fatal(err)
	}
	framed, err := Frame(CBORV1Name, payload)
	if err != nil {
		tt.Fatal(err)
	}
	if _, _, err := reg.Decode(framed); !errors.Is(err, want) {
		tt.Fatalf("decode: expected %v, got: %v", want, err)
	}
}

// A NewNode in another patch's namespace passes every other check — the
// dependency computation ignores a new node's own id — and would apply or
// fail depending on whether the receiving repo holds that patch. It is
// refused at the door.
func TestEnvelope_RejectsNewNodeInAForeignNamespace(tt *testing.T) {
	foreign := t.PatchHash{42}
	p := patch.NewPatch("mallory", "a node in someone else's patch", nil, []patch.Change{{
		Kind:      patch.ChangeKindNewNode,
		NodeID:    t.NodeID{Patch: foreign, Index: 3},
		Content:   []byte("x\n"),
		UpContext: []t.NodeID{t.RootNodeID},
	}})
	rejectedBothWays(tt, p, ErrForeignNode)
}

// Two NewNode changes of one patch with the same id are refused.
func TestEnvelope_RejectsTheSameNewNodeTwice(tt *testing.T) {
	same := t.NodeID{Patch: t.PlaceholderHash, Index: 0}
	p := patch.NewPatch("mallory", "one node, twice", nil, []patch.Change{
		{Kind: patch.ChangeKindNewNode, NodeID: same, Content: []byte("a\n"), UpContext: []t.NodeID{t.RootNodeID}},
		{Kind: patch.ChangeKindNewNode, NodeID: same, Content: []byte("b\n"), UpContext: []t.NodeID{t.RootNodeID}},
	})
	rejectedBothWays(tt, p, ErrDuplicateNode)
}

// A well-formed patch — new nodes in its own namespace, anchored on each
// other — still passes.
func TestEnvelope_OwnNamespaceNodesPass(tt *testing.T) {
	if err := Validate(EnvelopeV1{Patch: samplePatch(tt), Producer: "alice", Timestamp: time.Unix(0, 0).UTC()}); err != nil {
		tt.Fatal(err)
	}
}
