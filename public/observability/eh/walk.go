package eh

import (
	"fmt"
)

// Stream is one chain-deduplicated facts stream produced by walking a
// boxer error chain. The Name mirrors the eh.MarshalError zerolog egress:
// "no-stack" for errors built via ErrorfWithDataWithoutStack (or stacks
// dropped for inconsistency), or "stack-N" for the N-th distinct stack trace.
type Stream struct {
	Name  string
	Facts []Fact
}

// Fact is one entry in a Stream. The eh wire treats fact entries
// polymorphically — a fact carries one of {Msg, frame stub, Data} at a
// time. Message facts come from each wrap-chain step; frame stubs come
// from runtime.CallersFrames materialization; data facts carry the CBOR
// bytes produced by eb.Build / ErrorfWithData. Consumers disambiguate by
// checking which fields are set, mirroring the zerolog projection.
//
// Id collisions between frame stubs (Id==0 by zero-value) and the first
// message fact (Id==0 from the nextId counter) are deliberate — the
// zerolog egress emits the same collision and consumers already handle
// it by field-presence discrimination.
type Fact struct {
	Msg      string
	Source   string
	Line     int32
	Func     string
	Data     []byte
	Id       uint64
	ParentId uint64
}

// WalkStreams produces the same logical stream/fact tree that
// eh.MarshalError emits via zerolog, as a plain Go value suitable for
// non-zerolog consumers (CBOR codecs, in-memory inspection, downstream
// shredders such as keelson/runtime/codec/errkind).
//
// Returns nil if err is nil.
func WalkStreams(err error) (streams []Stream) {
	if err == nil {
		return
	}
	g := newGatherFactsAndStacks()
	_ = g.addError(err, 0)
	g.materialize()

	if g.hasStacklessStream() {
		nls := g.stacklessFacts()
		facts := make([]Fact, len(nls))
		for i, f := range nls {
			facts[i] = toFactView(f)
		}
		streams = append(streams, Stream{Name: "no-stack", Facts: facts})
	}
	n := 0
	for _, perPositionFacts := range g.perStackFacts[1:] {
		if !validFrames(perPositionFacts) {
			continue
		}
		total := 0
		for _, fs := range perPositionFacts {
			total += len(fs)
		}
		facts := make([]Fact, 0, total)
		for _, fs := range perPositionFacts {
			for _, f := range fs {
				facts = append(facts, toFactView(f))
			}
		}
		streams = append(streams, Stream{
			Name:  fmt.Sprintf("stack-%d", n),
			Facts: facts,
		})
		n++
	}
	return
}

// toFactView projects an internal errorFact into the public Fact view.
func toFactView(f *errorFact) (fv Fact) {
	fv.Msg = f.Msg
	fv.Data = f.StructuredData
	fv.Id = f.Id
	fv.ParentId = f.ParentId
	if f.Frame != nil {
		fv.Source = f.Frame.File
		fv.Line = f.Frame.Line
		fv.Func = f.Frame.Function
	}
	return
}
