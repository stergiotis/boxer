package nanopass

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/google/uuid" //boxer:lint disable=CS009 reason="exported ControlFlow.Sentinel API uses uuid.UUID for fixed compile-time control-flow sentinels"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ControlFlowMarkerPrefix opens a UUID-shaped sentinel inside a SQL block
// comment. The marker shape lives here (rather than in marshalling, which
// depends on nanopass) so the runner can scan for it without a circular
// import; marshalling.ControlFlow renders via MarshalControlFlowMarker.
//
// Block-comment shape ensures any leak past the discard check parses as a
// SQL no-op instead of a syntax error.
const ControlFlowMarkerPrefix = "/*@@nanopass-control:"

// ControlFlowMarkerSuffix closes the UUID-shaped sentinel opened by
// [ControlFlowMarkerPrefix].
const ControlFlowMarkerSuffix = "@@*/"

// PassDiscardOutput, when returned via marshalling.ControlFlow from a
// handler invoked inside an ApplyFunc, instructs the nanopass runner to
// discard the pass's rewritten output and forward the input unchanged to
// the next pass. Used for analytical passes that exist solely to populate
// observation side channels.
var PassDiscardOutput = uuid.MustParse("4c7d9e2f-1b86-4a35-9f0d-3e5c7a18b9d2")

// PassDiscardOutputMarker is the pre-rendered text the runner scans for.
// Equivalent to MarshalControlFlowMarker(PassDiscardOutput).
var PassDiscardOutputMarker = MarshalControlFlowMarker(PassDiscardOutput)

// MarshalControlFlowMarker renders a sentinel UUID into the comment-shaped
// marker format. Pure helper.
func MarshalControlFlowMarker(sentinel uuid.UUID) string {
	return ControlFlowMarkerPrefix + sentinel.String() + ControlFlowMarkerSuffix
}

// IsDiscardOutput reports whether out carries the discard sentinel marker.
// Used by Sequence, runFixedPoint, and Pass.Run to honour the "analytical
// pass" contract: a handler returns
// marshalling.ControlFlow{Sentinel: nanopass.PassDiscardOutput}, the
// marshaller renders it as a comment-shaped marker spliced into the body,
// and consumption sites see the marker and forward the *input* instead of
// the rewritten output.
//
// The scan is quote-aware: marker text inside single-quoted string
// literals, double-quoted identifiers, or backquoted identifiers does NOT
// trigger discard — a query selecting the marker as a string constant is
// processed normally. A quote character inside a `--`, `//`, or `/* */` comment
// opens no quoted span. Marker text inside a comment does trigger: the
// signal itself is a comment, so the two are indistinguishable by
// construction. Don't paste marker-laced debug output into comments.
func IsDiscardOutput(out string) bool {
	marker := PassDiscardOutputMarker
	for i := 0; i+len(marker) <= len(out); {
		c := out[i]
		if c == marker[0] && strings.HasPrefix(out[i:], marker) {
			return true
		}
		switch {
		case c == '\'' || c == '"' || c == '`':
			i = skipQuoted(out, i)
			continue
		case (c == '-' && i+1 < len(out) && out[i+1] == '-') ||
			(c == '/' && i+1 < len(out) && out[i+1] == '/'):
			// A quote inside a line comment opens nothing; the marker
			// inside one still counts (see above).
			end := strings.IndexByte(out[i:], '\n')
			if end < 0 {
				end = len(out) - i
			}
			if strings.Contains(out[i:i+end], marker) {
				return true
			}
			i += end
			continue
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			end := strings.Index(out[i+2:], "*/")
			if end < 0 {
				return strings.Contains(out[i:], marker)
			}
			end += i + 4
			if strings.Contains(out[i:end], marker) {
				return true
			}
			i = end
			continue
		}
		i++
	}
	return false
}

// skipQuoted returns the index just past the quoted token starting at
// out[start] (a quote character). Handles backslash escapes and doubled
// closing quotes. An unterminated quote consumes the rest of the string.
func skipQuoted(out string, start int) int {
	q := out[start]
	i := start + 1
	for i < len(out) {
		switch {
		case out[i] == '\\' && i+1 < len(out):
			i += 2
		case out[i] == q:
			if i+1 < len(out) && out[i+1] == q {
				i += 2 // doubled quote — escaped, still inside
				continue
			}
			return i + 1
		default:
			i++
		}
	}
	return i
}

// DefaultFixedPointMaxIter is the default convergence cap used by the runner
// when auto-wrapping a pass that declares Properties.NeedsFixedPoint.
const DefaultFixedPointMaxIter = 128

// ApplyFunc is the body of a Pass — it transforms (env, body) into a new body,
// optionally mutating env. The same env value is observed by subsequent passes
// in a Sequence.
type ApplyFunc func(e *grammarenv.Environment, body string) (newBody string, err error)

// Pass is the first-class unit of nanopass transformation. Apply does the work;
// Properties declares behavioural metadata that the runner and nanopasstest.AssertProperties
// consume.
type Pass struct {
	Name       string
	Apply      ApplyFunc
	Properties PassProperties
	// Children lists a combinator's direct members (Sequence steps; the
	// wrapped body of FixedPoint, Validating, Conditional); nil for leaf
	// passes. Introspection only — Apply closes over the members
	// independently, so editing Children after construction does not change
	// what the pass does.
	Children []Pass
}

// PassProperties declares behavioural metadata for a Pass.
//
// Idempotent and NeedsFixedPoint are mutually exclusive — declaring both is
// caught at nanopasstest.AssertProperties time.
type PassProperties struct {
	// Idempotent: f(f(x)) == f(x) over the corpus.
	Idempotent bool

	// NeedsFixedPoint: the runner wraps Apply in a FixedPoint with
	// DefaultFixedPointMaxIter. Pass authors who need a different cap call
	// FixedPoint(p, n) explicitly.
	NeedsFixedPoint bool

	// Reads/Writes record which env regions the pass touches. Documentation
	// in v1; future schedulers may use these to parallelise independent passes.
	Reads, Writes EnvRegions

	// Requires/Produces are tag strings for ordering hints. v1 carries them
	// as documentation only; nanopasstest.AssertProperties may corpus-check them later.
	Requires []FormTag
	Produces []FormTag
}

// withoutExecutionStrategy returns a copy of the properties with
// NeedsFixedPoint cleared. Combinators that internalise the fixpoint loop
// (by delegating to applyWithProps) use this so the runner does not wrap
// them in a second, redundant fixpoint.
func (inst PassProperties) withoutExecutionStrategy() PassProperties {
	inst.NeedsFixedPoint = false
	return inst
}

// EnvRegions is a bitset of environment regions a pass may read or write.
type EnvRegions uint8

const (
	RegionBody EnvRegions = 1 << iota
	RegionSessionSettings
	RegionStatementSettings
	RegionParams
	RegionFormat
)

// FormTag is a tag describing a body's normalisation state, used for
// Requires/Produces ordering hints.
type FormTag string

// Grammar identifies which ClickHouse grammar variant a Validating pass
// expects.
type Grammar uint8

const (
	GrammarG1 Grammar = iota
	GrammarG2
)

// Run applies the pass to a complete SQL string by extracting the env,
// applying, and integrating back. Most external callers use Run; passes
// invoked from another pass's Apply use Apply directly.
//
// If newBody carries the discard-output marker (analytical-pass contract),
// the body rewrite is dropped and the original body is re-integrated.
// Environment mutations made by the pass persist — discard drops the body
// rewrite only, matching Sequence semantics so that
// Sequence(p).Run(x) == p.Run(x).
//
// Extraction, and the parses the passes run, are memoised by text
// (ADR-0306); the environment a pass receives is still its own.
func (p Pass) Run(sql string) (result string, err error) {
	result, _, err = p.run(sql, false)
	return
}

func (p Pass) run(sql string, profiled bool) (result string, cost StepCost, err error) {
	label := "Run"
	if profiled {
		label = "RunProfiled"
	}
	e, body, err := extractEnv(sql)
	if err != nil {
		err = eb.Build().Str("name", p.Name).Str("entry", label).Errorf("pass: %w", err)
		return
	}
	var rec *costRecorder
	if profiled {
		rec = &costRecorder{}
		attachRecorder(e, rec)
		defer detachRecorder(e)
	}
	newBody, applyErr := p.applyWithProps(e, body)
	if profiled {
		cost = rec.root
	}
	if applyErr != nil {
		err = applyErr
		return
	}
	if IsDiscardOutput(newBody) {
		newBody = body
	}
	result, err = e.Integrate(newBody)
	if err != nil {
		err = eb.Build().Str("name", p.Name).Str("entry", label).Errorf("pass: %w", err)
	}
	return
}

// callApply invokes fn, converting panics (from the ANTLR rewriter's
// conflicting-edit checks, nil bound tokens, or buggy pass code) into
// errors so one faulty pass fails its Run instead of crashing the process.
func callApply(name string, fn ApplyFunc, e *grammarenv.Environment, body string) (newBody string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = eb.Build().
				Str("pass", name).
				Str("panic", fmt.Sprint(r)).
				Str("stack", string(debug.Stack())).
				Errorf("pass panicked")
		}
	}()
	return fn(e, body)
}

// applyWithProps invokes Apply, honouring NeedsFixedPoint by wrapping in a
// fixpoint loop with DefaultFixedPointMaxIter.
//
// It is also where a profiled run (ADR-0192) opens and closes one node of its
// cost tree, because it is the single point every combinator recurses through:
// Sequence calls it per child, Validating and Conditional call it on their
// body. An unprofiled run finds no recorder and takes the same path it always
// did.
func (p Pass) applyWithProps(e *grammarenv.Environment, body string) (newBody string, err error) {
	rec := recorderFor(e)
	if rec == nil {
		return p.applyUnrecorded(e, body)
	}
	rec.enter(p.Name)
	newBody, err = p.applyUnrecorded(e, body)
	rec.leave(body, newBody, err)
	return
}

// applyUnrecorded is applyWithProps' actual work, split out so the recording
// wrapper adds no branch to the body it measures.
func (p Pass) applyUnrecorded(e *grammarenv.Environment, body string) (newBody string, err error) {
	if p.Apply == nil {
		err = eb.Build().Str("pass", p.Name).Errorf("pass has nil Apply")
		return
	}
	if !p.Properties.NeedsFixedPoint {
		newBody, err = callApply(p.Name, p.Apply, e, body)
		if err != nil {
			err = eb.Build().Str("pass", p.Name).Errorf("apply failed: %w", err)
		}
		return
	}
	newBody, err = runFixedPoint(p.Name, p.Apply, e, body, DefaultFixedPointMaxIter)
	return
}

// runFixedPoint repeats fn until convergence or maxIter. Used both by
// applyWithProps for auto-wrapping and by the FixedPoint combinator.
//
// A discard marker in next short-circuits the loop: the rewritten output is
// dropped and the current accumulator is returned. This makes analytical
// passes safe to wrap in fixed-point — they observe once and exit instead
// of producing a stream of marker-laced outputs.
// A profiled run (ADR-0192) counts the iterations against the frame
// applyWithProps opened for the looping pass — the loop calls fn directly
// rather than recursing through applyWithProps, so iterations are a count on
// that node, not children of it.
func runFixedPoint(name string, fn ApplyFunc, e *grammarenv.Environment, body string, maxIter int) (result string, err error) {
	result = body
	rec := recorderFor(e)
	for i := range maxIter {
		if rec != nil {
			rec.countIteration()
		}
		next, applyErr := callApply(name, fn, e, result)
		if applyErr != nil {
			err = eb.Build().Str("pass", name).Int("iter", i).Errorf("apply failed: %w", applyErr)
			return
		}
		if IsDiscardOutput(next) {
			return
		}
		if next == result {
			return
		}
		result = next
	}
	err = eb.Build().Str("pass", name).Int("maxIter", maxIter).Errorf("fixpoint did not converge: %w", ErrNoFixPointReached)
	return
}

// ErrNoFixPointReached is returned by FixedPoint when maxIter is exhausted.
// Sentinel — created without a stack trace; the wrapping error at the
// failure site carries the useful one.
var ErrNoFixPointReached = eh.ErrorfWithDataWithoutStack(nil, "did not converge, no fix point reached")

// Sequence composes passes left-to-right under a single name. The returned
// Pass calls each child's applyWithProps in turn, sharing the same env.
//
// A child returning the discard marker has its body rewrite dropped; cur is
// forwarded to the next child unchanged, and the marker does not propagate.
// Env mutations made by the discarded child persist (same semantics as
// Pass.Run). This keeps analytical passes (which exist to populate
// observation side channels) composable with normal rewriters.
func Sequence(name string, ps ...Pass) Pass {
	var reads, writes EnvRegions
	for _, child := range ps {
		reads |= child.Properties.Reads
		writes |= child.Properties.Writes
	}
	return Pass{
		Name:     name,
		Children: ps,
		Properties: PassProperties{
			Reads:  reads,
			Writes: writes,
		},
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			cur := body
			for _, child := range ps {
				next, err := child.applyWithProps(e, cur)
				if err != nil {
					return "", err
				}
				if IsDiscardOutput(next) {
					continue
				}
				cur = next
			}
			return cur, nil
		},
	}
}

// FixedPoint wraps p in a fixpoint loop bounded by maxIter. Use this when a
// pass needs a non-default convergence cap, or to wrap a Sequence.
//
// The returned pass declares Idempotent — a converged fixpoint is a
// fixpoint of itself — and clears NeedsFixedPoint (the loop is already
// inside). Other declared properties are preserved.
func FixedPoint(p Pass, maxIter int) Pass {
	props := p.Properties.withoutExecutionStrategy()
	props.Idempotent = true
	return Pass{
		Name:       "FixedPoint(" + p.Name + ")",
		Properties: props,
		Children:   []Pass{p},
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			if p.Apply == nil {
				return "", eb.Build().Str("pass", p.Name).Errorf("pass has nil Apply")
			}
			if maxIter <= 0 {
				return "", eb.Build().Str("pass", p.Name).Int("maxIter", maxIter).Errorf("FixedPoint requires maxIter > 0")
			}
			return runFixedPoint(p.Name, p.Apply, e, body, maxIter)
		},
	}
}

// Validating wraps p so that p's output body is validated against grammar g
// after Apply. Pre-validation is achieved by inserting ValidateGrammar1 (or
// ValidateGrammar2) as a prior step in a Sequence.
//
// The wrapper delegates to p.applyWithProps (which executes p's declared
// fixpoint, if any), so the returned pass clears NeedsFixedPoint to keep
// the runner from adding a second loop around it. When p signals discard
// (analytical-pass contract), validation is skipped and the discard output
// propagates so the caller drops the body rewrite cleanly.
func Validating(g Grammar, p Pass) Pass {
	return Pass{
		Name:       "Validating(" + p.Name + ")",
		Properties: p.Properties.withoutExecutionStrategy(),
		Children:   []Pass{p},
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			out, err := p.applyWithProps(e, body)
			if err != nil {
				return "", err
			}
			if IsDiscardOutput(out) {
				return out, nil
			}
			validator := validatorFor(g)
			if _, vErr := validator(e, out); vErr != nil {
				return "", eb.Build().Str("pass", p.Name).Errorf("output failed validation: %w", vErr)
			}
			return out, nil
		},
	}
}

// Conditional runs p only when pred(env) returns true; otherwise body passes
// through unchanged. Useful for pipelines that want optional steps based on
// environment shape (e.g. only run a param-binding pass when params exist).
//
// Like Validating, the wrapper delegates to p.applyWithProps and therefore
// clears NeedsFixedPoint on the returned pass.
func Conditional(name string, pred func(*grammarenv.Environment) bool, p Pass) Pass {
	return Pass{
		Name:       name,
		Properties: p.Properties.withoutExecutionStrategy(),
		Children:   []Pass{p},
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			if !pred(e) {
				return body, nil
			}
			return p.applyWithProps(e, body)
		},
	}
}

// LiftBodyPass wraps a body-only function (no env interaction) as a Pass.
// Use it for pure CST rewriters that have no business with settings, params,
// or format.
func LiftBodyPass(name string, fn func(sql string) (string, error), props PassProperties) Pass {
	return Pass{
		Name: name,
		Apply: func(_ *grammarenv.Environment, body string) (string, error) {
			return fn(body)
		},
		Properties: props,
	}
}

// ValidateGrammar1 is a Pass that parses body with Grammar1 (the full
// ClickHouse SELECT surface) and returns the body unchanged on success. Use
// this as a pipeline step to verify that a preceding pass produced valid
// Grammar1 SQL.
var ValidateGrammar1 = Pass{
	Name: "ValidateGrammar1",
	Apply: func(_ *grammarenv.Environment, body string) (string, error) {
		_, err := Parse(body)
		if err != nil {
			return "", eh.Errorf("ValidateGrammar1: %w", err)
		}
		return body, nil
	},
	Properties: PassProperties{
		Idempotent: true,
		Reads:      RegionBody,
	},
}

// ValidateGrammar2 is a Pass that parses body with Grammar2 (canonical-only
// surface) and returns the body unchanged on success. Use this as the final
// step of a normalisation pipeline to verify that the output conforms to
// Grammar2's canonical form.
var ValidateGrammar2 = Pass{
	Name: "ValidateGrammar2",
	Apply: func(_ *grammarenv.Environment, body string) (string, error) {
		_, err := ParseCanonical(body)
		if err != nil {
			return "", eh.Errorf("ValidateGrammar2: %w", err)
		}
		return body, nil
	},
	Properties: PassProperties{
		Idempotent: true,
		Reads:      RegionBody,
	},
}

// validatorFor maps a Grammar selector to its ValidateGrammar* Apply func.
// Unknown selectors yield a validator that always errors — better a loud
// failure than validating against a grammar the caller didn't ask for.
func validatorFor(g Grammar) ApplyFunc {
	switch g {
	case GrammarG1:
		return ValidateGrammar1.Apply
	case GrammarG2:
		return ValidateGrammar2.Apply
	default:
		return func(_ *grammarenv.Environment, _ string) (string, error) {
			return "", eb.Build().Int("grammar", int(g)).Errorf("unknown grammar selector")
		}
	}
}
