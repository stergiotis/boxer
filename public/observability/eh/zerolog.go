package eh

import (
	"fmt"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/fxamacker/cbor/v2"
	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/config/env"
)

var detectedGoRoot = sync.OnceValue(func() string {
	// Prefer the env var so users can override the binary's own answer.
	r := env.GoRoot.Get()
	if r != "" {
		return r
	}
	return goRootOfThisBinary()
})

// goRootOfThisBinary reads the GOROOT the binary's standard library was
// compiled from out of the binary itself: a runtime function's file is
// <GOROOT>/src/runtime/<file>. Under -trimpath that path is relative, and
// the answer is empty: the frames then carry no GOROOT to shorten.
// runtime.GOROOT is deprecated, and asking the go tool would run an
// external program at error-formatting time.
func goRootOfThisBinary() (root string) {
	f := runtime.FuncForPC(reflect.ValueOf(runtime.Gosched).Pointer())
	if f == nil {
		return
	}
	file, _ := f.FileLine(f.Entry())
	const marker = "/src/runtime/"
	if i := strings.LastIndex(file, marker); i > 0 {
		root = file[:i]
	}
	return
}

type frameContainer struct {
	File     string
	Line     int32
	Function string
}

// The keys a stack frame is logged under.
const (
	StackSourceFileName     = "source"
	StackSourceLineName     = "line"
	StackSourceFunctionName = "func"
)

func (inst *frameContainer) MarshalZerologObject(e *zerolog.Event) {
	if inst.File != "" {
		e.Str(StackSourceFileName, inst.File)
	}
	if inst.Line != 0 {
		e.Str(StackSourceLineName, strconv.FormatInt(int64(inst.Line), 10))
	}
	if inst.Function != "" {
		e.Str(StackSourceFunctionName, inst.Function)
	}
}

var _ zerolog.LogObjectMarshaler = (*frameContainer)(nil)

type errorFact struct {
	Msg            string
	Frame          *frameContainer
	StructuredData []byte
	Id             uint64
	ParentId       uint64

	framePC uintptr
}

func (inst *errorFact) MarshalZerologObject(e *zerolog.Event) {
	if inst.Msg != "" {
		e.Str("msg", inst.Msg)
	}
	if inst.Frame != nil {
		inst.Frame.MarshalZerologObject(e)
	}
	if inst.StructuredData != nil {
		e.RawCBOR("data", inst.StructuredData)
		diag, err := cbor.Diagnose(inst.StructuredData)
		if err == nil {
			e.Str("dataDiag", diag)
		}
	}

	e.Uint64("id", inst.Id)
	if inst.ParentId != inst.Id {
		e.Uint64("parentId", inst.ParentId)
	}
}

var _ zerolog.LogObjectMarshaler = (*errorFact)(nil)

type errorFactsLogger struct {
	name   string
	facts  []*errorFact
	facts2 [][]*errorFact
}

func (inst *errorFactsLogger) MarshalZerologArray(a *zerolog.Array) {
	if inst.facts != nil {
		for _, f := range inst.facts {
			a.Object(f)
		}
	}
	if inst.facts2 != nil {
		for _, fs := range inst.facts2 {
			for _, f := range fs {
				a.Object(f)
			}
		}
	}
}

func (inst *errorFactsLogger) MarshalZerologObject(e *zerolog.Event) {
	e.Array(inst.name, inst)
}

var _ zerolog.LogObjectMarshaler = (*errorFactsLogger)(nil)
var _ zerolog.LogArrayMarshaler = (*errorFactsLogger)(nil)

type gatherFactsAndStacks struct {
	perStackFacts        [] /*stackIndex*/ [] /*stackPos*/ []*errorFact
	stacks               [] /*stackIndex*/ StackTrace
	stackRepresentations [] /*stackIndex*/ []byte
	seen                 errorSet
	nextId               uint64
	materialized         bool
	droppedStacks        bool
}

func (inst *gatherFactsAndStacks) hasStacklessStream() bool {
	return len(inst.stacklessFacts()) > 0
}
func (inst *gatherFactsAndStacks) stacklessFacts() []*errorFact {
	return inst.perStackFacts[0][0]
}

var _ zerolog.LogObjectMarshaler = (*gatherFactsAndStacks)(nil)
var _ zerolog.LogArrayMarshaler = (*gatherFactsAndStacks)(nil)

func newGatherFactsAndStacks() *gatherFactsAndStacks {
	perStackFacts := make([][][]*errorFact, 0, 4)
	perStackFacts = append(perStackFacts, make([][]*errorFact, 0, 1))
	perStackFacts[0] = append(perStackFacts[0], make([]*errorFact, 0, 8))
	stacks := make([]StackTrace, 0, 4)
	stacks = append(stacks, nil)
	stackRepresentations := make([][]byte, 0, 4)
	stackRepresentations = append(stackRepresentations, nil)
	return &gatherFactsAndStacks{
		perStackFacts:        perStackFacts,
		stacks:               stacks,
		stackRepresentations: stackRepresentations,
		nextId:               0,
	}
}
func (inst *gatherFactsAndStacks) MarshalZerologArray(a *zerolog.Array) {
	inst.materialize()
	if inst.hasStacklessStream() {
		a.Object(&errorFactsLogger{
			facts: inst.stacklessFacts(),
			name:  "no-stack",
		})
	}
	n := 0
	for _, perPositionFacts := range inst.perStackFacts[1:] {
		if !validFrames(perPositionFacts) {
			continue
		}
		a.Object(&errorFactsLogger{
			facts2: perPositionFacts,
			name:   fmt.Sprintf("stack-%d", n),
		})
		n++
	}
}

// validFrames says whether every fact at one stack position names the same
// frame function. A stack that fails it is inconsistent: its facts are logged
// without it, in the stackless stream, and the error carries
// StackDroppedFieldName.
func validFrames(facts2 [][]*errorFact) (valid bool) {
	for _, facts := range facts2 {
		var s uintptr
		for _, fact := range facts {
			f := fact.framePC
			if f != 0 {
				if s == 0 {
					s = f
				} else if s != f {
					return false
				}
			}
		}
	}
	return true
}

// StackDroppedFieldName marks an error logged without a stack it carried,
// because that stack's frames were inconsistent. The error's messages and
// data are still there, in the stackless stream.
var StackDroppedFieldName = "stackDropped"

func (inst *gatherFactsAndStacks) MarshalZerologObject(e *zerolog.Event) {
	inst.materialize()
	if inst.droppedStacks {
		e.Bool(StackDroppedFieldName, true)
	}
	e.Array("streams", inst)
}

func (inst *gatherFactsAndStacks) materialize() {
	if inst.materialized {
		return
	}
	for stackIndex, st := range inst.stacks {
		facts := inst.perStackFacts[stackIndex]
		l := len(st)
		for inStackPos, frame := range st {
			fc := frameContainer{
				File:     frame.File,
				Line:     int32(frame.Line),
				Function: frame.ShortFunction(),
			}
			fact := &errorFact{
				Frame: &fc,
			}
			p := l - 1 - inStackPos
			if facts[p] == nil {
				facts[p] = []*errorFact{
					fact,
				}
			} else {
				facts[p] = append(facts[p], fact)
			}
		}
	}

	inst.materialized = true
	for _, perPositionFacts := range inst.perStackFacts[1:] {
		if validFrames(perPositionFacts) {
			continue
		}
		inst.droppedStacks = true
		for _, facts := range perPositionFacts {
			for _, fact := range facts {
				if fact.Frame == nil {
					inst.perStackFacts[0][0] = append(inst.perStackFacts[0][0], fact)
				}
			}
		}
	}
}

func (inst *gatherFactsAndStacks) addError(err error, parentId uint64) error {
	if inst.materialized {
		return Errorf("unable to add error: object is in materialized state")
	}
	if err == nil || !inst.seen.add(err) {
		return nil
	}
	stackIndex := uint32(0)
	inStackPos := uint32(0)

	var framePC uintptr
	if et, ok := err.(stackTracerI); ok {
		st := et.StackTrace()
		if len(st) > 0 {
			stackIndex, inStackPos = inst.findStack(st)
			if st[0].FuncEntry != 0 {
				framePC = st[0].FuncEntry
			} else {
				framePC = st[0].PC
			}
		}
	}

	id := inst.nextId
	inst.nextId++
	facts := inst.perStackFacts[stackIndex][inStackPos]
	if facts == nil {
		facts = make([]*errorFact, 0, 2)
	}
	facts = append(facts, &errorFact{
		Msg:      err.Error(),
		Id:       id,
		ParentId: parentId,
		framePC:  framePC,
	})

	if et, ok := err.(ErrorWithStructuredDataI); ok {
		data := et.GetCBORStructuredData()
		if len(data) > 0 {
			facts = append(facts, &errorFact{
				StructuredData: data,
				Id:             id,
				ParentId:       parentId,
				framePC:        framePC,
			})
		}
	}

	inst.perStackFacts[stackIndex][inStackPos] = facts

	for _, se := range unwrapChildren(err) {
		if subErr := inst.addError(se, id); subErr != nil {
			return subErr
		}
	}
	return nil
}

// findStack places st in the stream whose stack it is a strict prefix of, or
// the other way round. Two stacks that differ in their last call site stay two
// streams (ADR-0041): a stream holds one frame per depth, so merging them
// would report one error at the other's line.
func (inst *gatherFactsAndStacks) findStack(st StackTrace) (stackIndex uint32, inStackPos uint32) {
	rep := toBinaryRepresentation(st)
	inStackPos = uint32(len(st))
	for i := 1; i < len(inst.stackRepresentations); i++ {
		rep2 := inst.stackRepresentations[i]
		if isSubStack(rep, rep2) {
			if inst.perStackFacts[i][inStackPos] == nil {
				inst.perStackFacts[i][inStackPos] = make([]*errorFact, 0, 2)
			}
			stackIndex = uint32(i)
			return
		}
		if isSubStack(rep2, rep) {
			inst.stackRepresentations[i] = rep
			inst.stacks[i] = st
			stackIndex = uint32(i)
			gap := int(inStackPos) - len(inst.perStackFacts[i]) + 1
			if gap > 0 {
				inst.perStackFacts[i] = append(inst.perStackFacts[i], make([][]*errorFact, gap)...)
			}
			return
		}
	}

	stackIndex = uint32(len(inst.stackRepresentations))
	inst.stacks = append(inst.stacks, st)
	inst.stackRepresentations = append(inst.stackRepresentations, rep)
	inst.perStackFacts = append(inst.perStackFacts, make([][]*errorFact, inStackPos+1))
	return
}

func MarshalError(err error) any {
	if err == nil {
		return nil
	}
	g := newGatherFactsAndStacks()
	_ = g.addError(err, 0)
	return g
}
