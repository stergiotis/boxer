// Snapshot codec tests: a byte-golden pins the GRG1 format (the
// persistence format is a compatibility surface — old snapshots must
// keep loading), a rapid property drives random pushoutgraphs through
// encode/decode and demands observable-state equality plus rebuilt-
// derived-state invariants, and a fuzzer guards the decoder against
// hostile bytes.
package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/qc"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

var updateSnapshotGolden = flag.Bool("update", false, "rewrite golden files from current output")

// goldenPushoutGraph builds a deterministic pushoutgraph exercising every encoded
// feature: live nodes (incl. empty content), a multi-deleter tombstone,
// a purged tombstone with deterministic timestamps, and live/deleted
// edges from distinct patches.
func goldenPushoutGraph(tt testing.TB) *PushoutGraph {
	g := New()
	g.SetClock(fakeClock(time.Unix(1000, 0), time.Unix(2000, 0)))

	a, b, c := nid("snapA", 0), nid("snapA", 1), nid("snapA", 2)
	if err := g.AddNode(a, []byte("alpha\n"), ph("snapA"), []t.NodeID{t.RootNodeID}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddNode(b, []byte(""), ph("snapA"), []t.NodeID{a}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddNode(c, []byte("gamma\n"), ph("snapA"), []t.NodeID{b}, nil); err != nil {
		tt.Fatal(err)
	}
	if err := g.AddEdge(a, c, ph("snapB")); err != nil {
		tt.Fatal(err)
	}
	if err := g.DeleteNode(b, ph("del1")); err != nil {
		tt.Fatal(err)
	}
	if err := g.DeleteNode(b, ph("del2")); err != nil {
		tt.Fatal(err)
	}
	if err := g.DeleteNode(c, ph("del1")); err != nil {
		tt.Fatal(err)
	}
	g.ResolvePseudoEdges()
	if n, _ := g.SweepTombstones(time.Unix(5000, 0), 3*time.Second); n == 0 {
		tt.Fatal("setup: expected the older tombstone purged")
	}
	return g
}

func TestSnapshot_Golden(tt *testing.T) {
	g := goldenPushoutGraph(tt)
	data, err := g.EncodeSnapshot()
	if err != nil {
		tt.Fatal(err)
	}
	path := filepath.Join("testdata", "golden_pushoutgraph.grg1")
	if *updateSnapshotGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			tt.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			tt.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		tt.Fatalf("read golden (regenerate with -args -update): %v", err)
	}
	if !bytes.Equal(data, want) {
		tt.Fatalf("snapshot format drift — old persisted snapshots would stop loading; if intentional, bump the magic and keep a loader for GRG1.\n got %d bytes, want %d", len(data), len(want))
	}
	// And the golden must keep DECODING — the actual compatibility claim.
	dec, err := DecodeSnapshot(want)
	if err != nil {
		tt.Fatalf("golden snapshot no longer decodes: %v", err)
	}
	if errs := qc.CheckInvariants(dec); len(errs) != 0 {
		tt.Fatalf("decoded golden violates invariants: %v", errs)
	}
}

func TestSnapshot_Deterministic(tt *testing.T) {
	g := goldenPushoutGraph(tt)
	a, err := g.EncodeSnapshot()
	if err != nil {
		tt.Fatal(err)
	}
	b, err := g.Clone().EncodeSnapshot()
	if err != nil {
		tt.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		tt.Fatal("encode is not deterministic across clones")
	}
}

// snapshotState extends the observable projection with the retention
// bookkeeping the snapshot must preserve exactly.
func snapshotState(g *PushoutGraph) string {
	var sb bytes.Buffer
	sb.WriteString(canonicalObservableState(g))
	for _, id := range g.deletedNodes.Items() {
		sb.WriteString(id.String())
		sb.WriteString(" at=")
		sb.WriteString(g.tombstoneAt[id].UTC().Format(time.RFC3339Nano))
		if _, p := g.contentPurged[id]; p {
			sb.WriteString(" purged")
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func TestSnapshot_RoundTripProperty(tt *testing.T) {
	lineVals := []string{"a\n", "b\n", "c\n", "d\n"}
	rapid.Check(tt, func(rt *rapid.T) {
		// Random history via real patches, with a deterministic clock so
		// tombstoneAt comparisons are exact.
		g := New()
		tick := time.Unix(10_000, 0)
		g.SetClock(func() time.Time { tick = tick.Add(time.Minute); return tick })

		steps := rapid.IntRange(1, 8).Draw(rt, "steps")
		for i := range steps {
			liveIDs := []t.NodeID{}
			for id := range g.AllLiveNodes() {
				if id != t.RootNodeID {
					liveIDs = append(liveIDs, id)
				}
			}
			if len(liveIDs) > 0 && rapid.Bool().Draw(rt, "delete") {
				victim := liveIDs[rapid.IntRange(0, len(liveIDs)-1).Draw(rt, "victim")]
				ch := []patch.Change{{Kind: patch.ChangeKindDeleteNode, NodeID: victim}}
				p := patch.NewPatch("snap", "del", patch.ComputeDependencies(ch), ch)
				if err := p.Apply(g); err != nil {
					rt.Fatalf("del apply: %v", err)
				}
				continue
			}
			up := t.RootNodeID
			if len(liveIDs) > 0 {
				up = liveIDs[rapid.IntRange(0, len(liveIDs)-1).Draw(rt, "up")]
			}
			ch := []patch.Change{{
				Kind:      patch.ChangeKindNewNode,
				NodeID:    t.NodeID{Patch: t.PlaceholderHash, Index: uint64(i)},
				Content:   []byte(rapid.SampledFrom(lineVals).Draw(rt, "val")),
				UpContext: []t.NodeID{up},
			}}
			p := patch.NewPatch("snap", "ins", patch.ComputeDependencies(ch), ch)
			if err := p.Apply(g); err != nil {
				rt.Fatalf("ins apply: %v", err)
			}
		}
		if rapid.Bool().Draw(rt, "sweep") {
			g.SweepTombstones(tick.Add(time.Hour), time.Duration(rapid.IntRange(0, 5).Draw(rt, "horizon"))*time.Minute)
		}

		data, err := g.EncodeSnapshot()
		if err != nil {
			rt.Fatalf("encode: %v", err)
		}
		dec, err := DecodeSnapshot(data)
		if err != nil {
			rt.Fatalf("decode: %v", err)
		}
		if errs := qc.CheckInvariants(dec); len(errs) != 0 {
			rt.Fatalf("decoded pushoutgraph violates invariants: %v", errs)
		}
		if got, want := snapshotState(dec), snapshotState(g); got != want {
			rt.Fatalf("state diverged across snapshot round-trip:\n got:\n%s\nwant:\n%s", got, want)
		}
		// Idempotence: re-encoding the decoded pushoutgraph is byte-identical.
		again, err := dec.EncodeSnapshot()
		if err != nil {
			rt.Fatalf("re-encode: %v", err)
		}
		if !bytes.Equal(again, data) {
			rt.Fatal("encode∘decode is not byte-idempotent")
		}
	})
}

func FuzzDecodeSnapshot(f *testing.F) {
	g := New()
	seed, _ := g.EncodeSnapshot()
	f.Add(seed)
	gg := goldenPushoutGraph(f)
	rich, _ := gg.EncodeSnapshot()
	f.Add(rich)
	f.Add([]byte("GRG1"))
	f.Add([]byte{})
	f.Fuzz(func(tt *testing.T, data []byte) {
		dec, err := DecodeSnapshot(data)
		if err != nil {
			return // rejected hostile/corrupt bytes are the success case
		}
		// Anything accepted must be structurally consistent and re-encode
		// idempotently. Connectivity is deliberately NOT demanded:
		// orphaned live nodes are representable engine state (reported
		// as "orphan" conflicts, see algo.DetectConflicts), so the
		// decoder must accept snapshots containing them.
		for _, e := range qc.CheckInvariants(dec) {
			if strings.Contains(e.Error(), "unreachable from root") {
				continue
			}
			tt.Fatalf("decoder accepted bytes yielding invariant violation: %v", e)
		}
		enc, err := dec.EncodeSnapshot()
		if err != nil {
			tt.Fatalf("re-encode of accepted snapshot failed: %v", err)
		}
		dec2, err := DecodeSnapshot(enc)
		if err != nil {
			tt.Fatalf("re-decode failed: %v", err)
		}
		enc2, err := dec2.EncodeSnapshot()
		if err != nil {
			tt.Fatal(err)
		}
		if !bytes.Equal(enc, enc2) {
			tt.Fatal("encode not idempotent on accepted input")
		}
	})
}

// Two nodes whose patch hashes share their first 8 bytes, the part
// PatchHash.String prints, keep their own edges through a snapshot.
func TestSnapshot_NodesWithEqualShortHashesKeepTheirEdges(tt *testing.T) {
	long := func(last byte) (h t.PatchHash) {
		h[0], h[31] = 0xab, last
		return
	}
	g := New()
	prev := t.RootNodeID
	for i := range byte(4) {
		id := t.NodeID{Patch: long(i)}
		if err := g.AddNode(id, []byte{'a' + i, '\n'}, id.Patch, []t.NodeID{prev}, nil); err != nil {
			tt.Fatal(err)
		}
		prev = id
	}
	data, err := g.EncodeSnapshot()
	if err != nil {
		tt.Fatal(err)
	}
	back, err := DecodeSnapshot(data)
	if err != nil {
		tt.Fatal(err)
	}
	if got, want := string(back.Render()), "a\nb\nc\nd\n"; got != want {
		tt.Fatalf("after the round trip: %q, want %q", got, want)
	}
}

// A content length past the end of the snapshot is corruption, whatever its
// size: it must not overflow the bounds check.
func TestSnapshot_ContentLengthPastTheEnd(tt *testing.T) {
	for _, n := range []uint64{1, math.MaxInt64 - 40, math.MaxInt64, math.MaxUint64} {
		data := []byte(snapshotMagic)
		data = append(data, 1)                          // one live node:
		data = append(data, make([]byte, 33)...)        // the root,
		data = binary.AppendUvarint(append(data, 1), n) // with content of n bytes
		if _, err := DecodeSnapshot(data); !errors.Is(err, ErrBadSnapshot) {
			tt.Errorf("length %d: err = %v, want ErrBadSnapshot", n, err)
		}
	}
}
