// Package nanopasstest checks a nanopass pass's declared properties from a
// test. It is apart from nanopass so that a binary running passes does not
// link the testing package.
package nanopasstest

import (
	"reflect"
	"testing"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// AssertProperties verifies the declared PassProperties of p against a
// corpus of input SQL statements.
//
// The check enforces:
//
//   - p.Apply is non-nil and corpus is non-empty.
//   - Idempotent and NeedsFixedPoint are mutually exclusive.
//   - Every pass mutation to body or environment regions is declared in
//     p.Properties.Writes.
//   - When Idempotent is true, p.Apply(e1.Clone(), out1) == (e1, out1) for
//     every entry the pass accepts (unless it returns a discard sentinel) — and
//     the pass must accept at least one corpus entry.
//   - When NeedsFixedPoint is true, at least one corpus entry exhibits
//     non-fixed-point behaviour on a single Apply and nanopass.FixedPoint(p, 32)
//     converges on every such entry.
//
// Pass authors call this from a corpus-backed unit test. AssertProperties
// only fails the test on contract violations; it does not check semantic
// correctness of the pass output.
func AssertProperties(t testing.TB, p nanopass.Pass, corpus []string) {
	t.Helper()

	if p.Apply == nil {
		t.Fatalf("pass %q has nil Apply", p.Name)
	}
	if len(corpus) == 0 {
		t.Fatalf("pass %q: AssertProperties called with empty corpus", p.Name)
	}
	if p.Properties.Idempotent && p.Properties.NeedsFixedPoint {
		t.Fatalf("pass %q declares both Idempotent and NeedsFixedPoint, which are mutually exclusive", p.Name)
	}

	if p.Properties.Idempotent {
		successes := 0
		for _, entry := range corpus {
			e0, body := extractEnv(entry)
			e1 := e0.Clone()
			out1, err := p.Apply(e1, body)
			if err != nil {
				continue
			}
			successes++
			assertDeclaredWrites(t, p.Name, p.Properties.Writes, entry, body, out1, e0, e1)
			if nanopass.IsDiscardOutput(out1) {
				continue
			}
			e2 := e1.Clone()
			out2, err := p.Apply(e2, out1)
			if err != nil {
				t.Errorf("pass %q: second Apply failed for body %q: %v", p.Name, entry, err)
				continue
			}
			assertDeclaredWrites(t, p.Name, p.Properties.Writes, entry, out1, out2, e1, e2)
			if out1 != out2 {
				t.Errorf("pass %q declares Idempotent=true but is not idempotent on body %q\n first: %q\nsecond: %q", p.Name, entry, out1, out2)
			}
			if !envsEqual(e1, e2) {
				t.Errorf("pass %q declares Idempotent=true but environment changed on second Apply for %q\n first: %+v\nsecond: %+v", p.Name, entry, e1, e2)
			}
		}
		if successes == 0 {
			t.Errorf("pass %q declares Idempotent=true but Apply failed on every corpus entry — the property was never exercised", p.Name)
		}
		return
	}

	if p.Properties.NeedsFixedPoint {
		successes := 0
		anyDiffers := false
		fp := nanopass.FixedPoint(p, 32)
		for _, entry := range corpus {
			e0, body := extractEnv(entry)
			e1 := e0.Clone()
			out1, err := p.Apply(e1, body)
			if err != nil {
				continue
			}
			assertDeclaredWrites(t, p.Name, p.Properties.Writes, entry, body, out1, e0, e1)
			if nanopass.IsDiscardOutput(out1) {
				successes++
				continue
			}
			e2 := e1.Clone()
			out2, err := p.Apply(e2, out1)
			if err != nil {
				continue
			}
			assertDeclaredWrites(t, p.Name, p.Properties.Writes, entry, out1, out2, e1, e2)
			successes++
			if out1 != out2 {
				anyDiffers = true
				if _, fpErr := fp.Apply(e0.Clone(), body); fpErr != nil {
					t.Errorf("pass %q declares NeedsFixedPoint=true but FixedPoint(p, 32) failed to converge on %q: %v", p.Name, entry, fpErr)
				}
			}
		}
		if successes == 0 {
			t.Errorf("pass %q declares NeedsFixedPoint=true but Apply failed on every corpus entry — the property was never exercised", p.Name)
		} else if !anyDiffers {
			t.Errorf("pass %q declares NeedsFixedPoint=true but converged in one Apply on every corpus entry — flag is unjustified or corpus is too narrow", p.Name)
		}
		return
	}

	// Non-idempotent, non-fixpoint pass: still verify declared writes and
	// that at least one corpus entry succeeded.
	successes := 0
	for _, entry := range corpus {
		e0, body := extractEnv(entry)
		e1 := e0.Clone()
		out1, err := p.Apply(e1, body)
		if err != nil {
			continue
		}
		successes++
		assertDeclaredWrites(t, p.Name, p.Properties.Writes, entry, body, out1, e0, e1)
	}
	if successes == 0 {
		t.Errorf("pass %q: Apply failed on every corpus entry — properties were never exercised", p.Name)
	}
}

func extractEnv(entry string) (e *grammarenv.Environment, body string) {
	e, body, err := grammarenv.Extract(entry)
	if err != nil || e == nil {
		return grammarenv.NewEnvironment(), entry
	}
	return e, body
}

func envsEqual(a, b *grammarenv.Environment) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Format == b.Format &&
		a.PreludeComments == b.PreludeComments &&
		reflect.DeepEqual(a.SessionSettings, b.SessionSettings) &&
		reflect.DeepEqual(a.StatementSettings, b.StatementSettings) &&
		reflect.DeepEqual(a.Params, b.Params)
}

func assertDeclaredWrites(t testing.TB, passName string, writes nanopass.EnvRegions, entry, bodyIn, bodyOut string, before, after *grammarenv.Environment) {
	t.Helper()
	if bodyOut != bodyIn && !nanopass.IsDiscardOutput(bodyOut) && writes&nanopass.RegionBody == 0 {
		t.Errorf("pass %q mutated Body on %q without declaring RegionBody in Writes", passName, entry)
	}
	if !reflect.DeepEqual(before.Params, after.Params) && writes&nanopass.RegionParams == 0 {
		t.Errorf("pass %q mutated Params on %q without declaring RegionParams in Writes", passName, entry)
	}
	if !reflect.DeepEqual(before.SessionSettings, after.SessionSettings) && writes&nanopass.RegionSessionSettings == 0 {
		t.Errorf("pass %q mutated SessionSettings on %q without declaring RegionSessionSettings in Writes", passName, entry)
	}
	if !reflect.DeepEqual(before.StatementSettings, after.StatementSettings) && writes&nanopass.RegionStatementSettings == 0 {
		t.Errorf("pass %q mutated StatementSettings on %q without declaring RegionStatementSettings in Writes", passName, entry)
	}
	if before.Format != after.Format && writes&nanopass.RegionFormat == 0 {
		t.Errorf("pass %q mutated Format on %q without declaring RegionFormat in Writes", passName, entry)
	}
	if before.PreludeComments != after.PreludeComments {
		t.Errorf("pass %q unexpectedly mutated PreludeComments on %q", passName, entry)
	}
}
