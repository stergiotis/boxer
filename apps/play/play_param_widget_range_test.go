package play

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
)

// stubEvaluator is a minimal timeRangeEvaluatorI used in tests.
// Returns the millis the caller pre-seeded; lets us assert that
// Render's eval-on-change side-effect ran without spinning up a
// real chlocalbroker.
type stubEvaluator struct {
	fromMs, toMs int64
	err          error
	calls        int
}

func (s *stubEvaluator) Eval(_ context.Context, _ time.Time, _ uint16, _, _ string) (int64, int64, error) {
	s.calls++
	return s.fromMs, s.toMs, s.err
}

func TestDateTimeRangeWidgetMatchesGatesOnEvaluator(t *testing.T) {
	slots := []paramSlot{
		{Name: "from", Type: "DateTime"},
		{Name: "to", Type: "DateTime"},
	}
	w := newDateTimeRangeWidget()

	if _, ok := w.Matches(slots); ok {
		t.Error("Matches should return false when evaluator is unwired")
	}

	w.SetTimeRangeEvaluator(&stubEvaluator{})
	idx, ok := w.Matches(slots)
	if !ok {
		t.Fatal("Matches should return true after evaluator is wired")
	}
	if len(idx) != 2 || idx[0] != 0 || idx[1] != 1 {
		t.Errorf("idx = %v, want [0 1]", idx)
	}
}

// The range widget's mirror of the retired adjacency assertion (ADR-0124 §SD5);
// its pair-widget twin is TestDateTimePairWidgetMatchesAcrossInterleavedSlot.
// Both widgets share one matcher, so the pair is what pins them in lockstep on
// what counts as foldable — the point of the shared matcher is that these two
// tests can never disagree.
func TestDateTimeRangeWidgetMatchesAcrossInterleavedSlot(t *testing.T) {
	w := newDateTimeRangeWidget()
	w.SetTimeRangeEvaluator(&stubEvaluator{})
	slots := []paramSlot{
		{Name: "from", Type: "DateTime"},
		{Name: "x", Type: "UInt64"},
		{Name: "to", Type: "DateTime"},
	}
	idx, ok := w.Matches(slots)
	if !ok {
		t.Fatal("expected match on from/to separated by an unrelated slot")
	}
	if len(idx) != 2 || idx[0] != 0 || idx[1] != 2 {
		t.Errorf("idx = %v, want [0 2]", idx)
	}
}

func TestDateTimeRangeWidgetRejectsNonDateTimeTypes(t *testing.T) {
	w := newDateTimeRangeWidget()
	w.SetTimeRangeEvaluator(&stubEvaluator{})
	cases := [][]paramSlot{
		{{Name: "from", Type: "UInt64"}, {Name: "to", Type: "DateTime"}},
		{{Name: "from", Type: "DateTime"}, {Name: "to", Type: "String"}},
	}
	for i, slots := range cases {
		if _, ok := w.Matches(slots); ok {
			t.Errorf("case %d: should not match non-DateTime types: %v", i, slots)
		}
	}
}

func TestDateTimeRangeWidgetIsGroup(t *testing.T) {
	w := newDateTimeRangeWidget()
	if !w.IsGroup() {
		t.Error("dateTimeRangeWidget.IsGroup() should be true (consumes a from/to pair)")
	}
}

func TestDateTimeRangeStateSeedsFromDrafts(t *testing.T) {
	fromDraft := "2026-05-23 00:00:00"
	toDraft := "2026-05-24 00:00:00"
	drafts := map[string]*string{
		"from": &fromDraft,
		"to":   &toDraft,
	}
	st := newDateTimeRangeState("from", "to", drafts)
	if st.fromExpr != "'2026-05-23 00:00:00'" {
		t.Errorf("fromExpr = %q, want quoted literal", st.fromExpr)
	}
	if st.toExpr != "'2026-05-24 00:00:00'" {
		t.Errorf("toExpr = %q, want quoted literal", st.toExpr)
	}
}

func TestDateTimeRangeStateDefaultsWhenDraftsEmpty(t *testing.T) {
	drafts := map[string]*string{}
	st := newDateTimeRangeState("from", "to", drafts)
	if st.fromExpr != "now-1h" {
		t.Errorf("fromExpr = %q, want the last hour", st.fromExpr)
	}
	if st.toExpr != "now" {
		t.Errorf("toExpr = %q, want now", st.toExpr)
	}
}

func TestQuoteForCH(t *testing.T) {
	cases := map[string]string{
		"":                             "",
		"2026-05-24 12:00:00":          "'2026-05-24 12:00:00'",
		"'already quoted'":             "'already quoted'",
		"(expression)":                 "(expression)",
		"anchor_now":                   "anchor_now",
		"anchor_now - INTERVAL 1 HOUR": "anchor_now - INTERVAL 1 HOUR",
	}
	for in, want := range cases {
		if got := quoteForCH(in); got != want {
			t.Errorf("quoteForCH(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatChDateTimeMilli(t *testing.T) {
	// 2026-05-24 12:34:56.789 UTC in epoch millis.
	ts := time.Date(2026, 5, 24, 12, 34, 56, 789_000_000, time.UTC)
	if got, want := formatChDateTimeMilli(ts), "2026-05-24 12:34:56.789"; got != want {
		t.Errorf("formatChDateTimeMilli = %q, want %q", got, want)
	}
}

func TestDateTimeRangeWidgetEvalErrorSurfaces(t *testing.T) {
	// runEval with a stub that errors leaves lastEval zero and
	// lastEvalErr populated — the status line would render the
	// message; drafts stay untouched.
	w := newDateTimeRangeWidget()
	stub := &stubEvaluator{err: errors.New("broker offline")}
	w.SetTimeRangeEvaluator(stub)
	w.state = newDateTimeRangeState("from", "to", nil)
	w.runEval()
	if w.state.lastEvalErr == nil {
		t.Fatal("expected lastEvalErr populated")
	}
	// EvaluatedRange{} (struct zero), not epoch-zero: AsFromTime
	// would happily return 1970-01-01 on the latter, which IS a
	// real instant.
	if w.state.lastEval.FromEpochMS != 0 || w.state.lastEval.ToEpochMS != 0 {
		t.Errorf("lastEval should be struct-zero on error, got %+v", w.state.lastEval)
	}
	if stub.calls != 1 {
		t.Errorf("stub called %d times, want 1", stub.calls)
	}
}

func TestDateTimeRangeWidgetEvalSuccessSetsFlag(t *testing.T) {
	w := newDateTimeRangeWidget()
	stub := &stubEvaluator{fromMs: 1_700_000_000_000, toMs: 1_700_003_600_000}
	w.SetTimeRangeEvaluator(stub)
	w.state = newDateTimeRangeState("from", "to", nil)
	w.runEval()
	if w.state.lastEvalErr != nil {
		t.Fatalf("unexpected eval error: %v", w.state.lastEvalErr)
	}
	if !w.state.lastEvalSet {
		t.Error("lastEvalSet should be true after a successful Eval")
	}
	if got := w.state.lastEval.FromEpochMS; got != 1_700_000_000_000 {
		t.Errorf("FromEpochMS = %d, want 1700000000000", got)
	}
}

func TestDateTimeRangeWidgetResyncDetectsExternalDraftChange(t *testing.T) {
	w := newDateTimeRangeWidget()
	w.SetTimeRangeEvaluator(&stubEvaluator{})

	fromDraft := "2026-05-01 00:00:00.000"
	toDraft := "2026-05-02 00:00:00.000"
	drafts := map[string]*string{"from": &fromDraft, "to": &toDraft}
	w.state = newDateTimeRangeState("from", "to", drafts)
	startGen := w.state.idGeneration

	// First call: drafts match what newDateTimeRangeState seeded.
	if w.resyncFromDrafts(drafts) {
		t.Error("resync should be a no-op when drafts equal lastMirrored*")
	}
	if w.state.idGeneration != startGen {
		t.Error("idGeneration should not bump without a change")
	}

	// Simulate external SQL edit: drafts change behind the picker's back.
	fromDraft = "2026-06-01 00:00:00.000"
	if !w.resyncFromDrafts(drafts) {
		t.Fatal("resync should return true on external change")
	}
	if w.state.fromExpr != "'2026-06-01 00:00:00.000'" {
		t.Errorf("fromExpr = %q, want quoted CH literal", w.state.fromExpr)
	}
	if w.state.lastMirroredFrom != fromDraft {
		t.Errorf("lastMirroredFrom = %q, want %q", w.state.lastMirroredFrom, fromDraft)
	}
	if w.state.idGeneration != startGen+1 {
		t.Errorf("idGeneration = %d, want %d (bump on resync)", w.state.idGeneration, startGen+1)
	}
	if w.state.lastEvalSet {
		t.Error("lastEvalSet should be cleared on resync")
	}
	if w.state.packedRange != "" {
		t.Error("packedRange should be cleared on resync")
	}
}

func TestDateTimeRangeWidgetResyncEmptyDraftsNoChange(t *testing.T) {
	// Drafts both empty + lastMirrored both empty → no resync.
	w := newDateTimeRangeWidget()
	w.state = &dateTimeRangeState{fromName: "from", toName: "to"}
	drafts := map[string]*string{}
	if w.resyncFromDrafts(drafts) {
		t.Error("empty drafts should not trigger resync when lastMirrored is also empty")
	}
}

func TestParseChDateTimeAcceptsMillisForm(t *testing.T) {
	cases := []string{
		"2026-05-24 12:34:56",
		"2026-05-24 12:34:56.789",
		"'2026-05-24 12:34:56.000'",
		"2026-05-24T12:34:56Z",
	}
	for _, in := range cases {
		if _, ok := parseChDateTime(in); !ok {
			t.Errorf("parseChDateTime(%q) returned ok=false; want parsed", in)
		}
	}
}

func TestDateTimeRangeWidgetClearStateForAbsent(t *testing.T) {
	w := newDateTimeRangeWidget()
	w.state = &dateTimeRangeState{fromName: "from", toName: "to"}
	w.ClearStateForAbsent(map[string]struct{}{"from": {}, "to": {}})
	if w.state == nil {
		t.Error("state cleared even though both slots still present")
	}
	w.ClearStateForAbsent(map[string]struct{}{"from": {}})
	if w.state != nil {
		t.Error("state should be cleared when one of the pair disappears")
	}
}

// The regression behind ADR-0016's picker: an apply whose expressions
// equal the ones already held is still an apply. The presets are
// relative, so `Today` (and the `Last 1 hour` the state seeds itself
// with) must re-resolve against the moved anchor rather than be
// swallowed as "no change".
func TestDateTimeRangeWidgetReapplyingSameRangeReEvaluates(t *testing.T) {
	w := newDateTimeRangeWidget()
	stub := &stubEvaluator{fromMs: 1_700_000_000_000, toMs: 1_700_003_600_000}
	w.SetTimeRangeEvaluator(stub)
	w.state = newDateTimeRangeState("from", "to", nil)

	// The picker pushes exactly what the state already carries.
	w.state.packedRange = timerangepicker.PackRange("UTC", w.state.fromExpr, w.state.toExpr)

	if !w.consumePickerApply(true) {
		t.Fatal("an apply carrying the active range should still evaluate")
	}
	if stub.calls != 1 {
		t.Errorf("stub called %d times, want 1", stub.calls)
	}
	if !w.state.lastEvalSet {
		t.Error("lastEvalSet should be true after the re-apply")
	}

	// A second apply of the same payload evaluates again — the anchor
	// moves under a relative expression between clicks.
	if !w.consumePickerApply(true) {
		t.Fatal("a repeated apply should evaluate again")
	}
	if stub.calls != 2 {
		t.Errorf("stub called %d times, want 2", stub.calls)
	}
}

func TestDateTimeRangeWidgetConsumePickerApplyNeedsAnEdge(t *testing.T) {
	w := newDateTimeRangeWidget()
	stub := &stubEvaluator{}
	w.SetTimeRangeEvaluator(stub)
	w.state = newDateTimeRangeState("from", "to", nil)
	w.state.packedRange = timerangepicker.PackRange("UTC", "anchor_now - INTERVAL 5 MINUTE", "anchor_now")

	// No Changed flag: the payload is last frame's, already consumed.
	if w.consumePickerApply(false) {
		t.Error("consumePickerApply should be a no-op without the Changed flag")
	}
	if stub.calls != 0 {
		t.Errorf("stub called %d times, want 0", stub.calls)
	}
	if w.state.fromExpr != "now-1h" {
		t.Errorf("fromExpr = %q, want the seeded default untouched", w.state.fromExpr)
	}

	// Changed with an empty payload: the binding has never been
	// written (pre-first-interaction), so there is nothing to apply.
	w.state.packedRange = ""
	if w.consumePickerApply(true) {
		t.Error("consumePickerApply should be a no-op on an empty payload")
	}
	if stub.calls != 0 {
		t.Errorf("stub called %d times, want 0", stub.calls)
	}
}

func TestDateTimeRangeWidgetConsumePickerApplyAdoptsTz(t *testing.T) {
	w := newDateTimeRangeWidget()
	stub := &stubEvaluator{fromMs: 1, toMs: 2}
	w.SetTimeRangeEvaluator(stub)
	w.state = newDateTimeRangeState("from", "to", nil)
	w.state.packedRange = timerangepicker.PackRange("Asia/Tokyo", "toStartOfDay(anchor_now)", "anchor_now")

	if !w.consumePickerApply(true) {
		t.Fatal("expected the apply to be consumed")
	}
	if w.state.tzName != "Asia/Tokyo" {
		t.Errorf("tzName = %q, want Asia/Tokyo", w.state.tzName)
	}
	if w.state.tzID == timerangepicker.TzIDUTC {
		t.Error("tzID should have moved off UTC")
	}
	if w.state.fromExpr != "toStartOfDay(anchor_now)" {
		t.Errorf("fromExpr = %q, want the pushed expression", w.state.fromExpr)
	}
}

// A range that runs backwards sets nothing: the query keeps the bounds it had
// and the pane says why.
func TestDateTimeRangeWidgetRefusesAnInvertedRange(t *testing.T) {
	w := newDateTimeRangeWidget()
	w.SetTimeRangeEvaluator(&stubEvaluator{fromMs: 1_700_003_600_000, toMs: 1_700_000_000_000})
	w.state = newDateTimeRangeState("from", "to", nil)
	w.runEval()
	if w.state.lastEvalSet || w.state.lastEvalErr == nil {
		t.Fatalf("an inverted range was taken: %+v", w.state.lastEval)
	}
	note, detail := rangeErrorText(w.state.lastEvalErr)
	if !strings.Contains(note, "2023-11-14 23:13:20 UTC) is not before To") || detail != "" {
		t.Errorf("note = %q, detail = %q", note, detail)
	}
	note, detail = rangeErrorText(errors.New("Code: 62.\n  Syntax error"))
	if !strings.Contains(note, timerangepicker.InputHint) || detail != "Code: 62. Syntax error" {
		t.Errorf("note = %q, detail = %q", note, detail)
	}
}

func TestServerSentence(t *testing.T) {
	const in = "evaluator: worker exit (stderr: Code: 47. DB::Exception: Unknown identifier `soon`. In scope WITH x AS y SELECT 1)"
	if got := serverSentence(in); got != "Unknown identifier `soon`." {
		t.Errorf("got %q", got)
	}
	if got := serverSentence("broker offline"); got != "broker offline" {
		t.Errorf("got %q", got)
	}
}

// The bounds shown come from the evaluation, else from the query's SET lines,
// and a SET line changed under a picker in another zone is written in that
// zone's clock: the literal in the query is UTC.
func TestDateTimeRangeStateBoundsAndZone(t *testing.T) {
	tokyo, err := timerangepicker.LookupTz("Asia/Tokyo")
	if err != nil {
		t.Skip("no zone database")
	}
	from, to := "2026-05-01 00:00:00.000", "2026-05-01 02:00:00.000"
	drafts := map[string]*string{"from": &from, "to": &to}
	w := newDateTimeRangeWidget()
	w.state = newDateTimeRangeState("from", "to", drafts)
	r, ok := w.state.bounds()
	if !ok || r.Words() != "2026-05-01 00:00:00 – 02:00:00 UTC · 2 h" {
		t.Fatalf("bounds = %v, %q", ok, r.Words())
	}
	w.state.tzID, w.state.tzName = tokyo, "Asia/Tokyo"
	from = "2026-05-01 01:00:00.000"
	if !w.resyncFromDrafts(drafts) {
		t.Fatal("the change was not noticed")
	}
	if w.state.fromExpr != "'2026-05-01 10:00:00.000'" {
		t.Errorf("fromExpr = %q, want Tokyo's clock", w.state.fromExpr)
	}
	if r, _ = w.state.bounds(); r.Words() != "2026-05-01 10:00:00 – 11:00:00 JST · 1 h" {
		t.Errorf("bounds = %q", r.Words())
	}
}
