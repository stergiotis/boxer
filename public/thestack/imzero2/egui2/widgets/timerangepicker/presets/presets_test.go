package presets_test

import (
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker/presets"
)

func TestDefaultGrafana75NotEmpty(t *testing.T) {
	r := presets.DefaultGrafana75()
	if r.Len() == 0 {
		t.Fatal("expected non-empty default registry")
	}
}

func TestDefaultGrafana75ContainsExpectedLabels(t *testing.T) {
	r := presets.DefaultGrafana75()
	want := []string{
		"Last 5 minutes",
		"Last 24 hours",
		"Today so far",
		"Yesterday",
		"This week",
	}
	have := make(map[string]bool)
	for _, p := range r.All() {
		have[p.Label()] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("missing default preset: %q", w)
		}
	}
}

func TestDefaultGrafana75AllReferenceAnchorNow(t *testing.T) {
	r := presets.DefaultGrafana75()
	for _, p := range r.All() {
		if !strings.Contains(p.FromSQL(), "anchor_now") {
			t.Errorf("%q FromSQL %q does not reference anchor_now", p.Label(), p.FromSQL())
		}
		if !strings.Contains(p.ToSQL(), "anchor_now") {
			t.Errorf("%q ToSQL %q does not reference anchor_now", p.Label(), p.ToSQL())
		}
	}
}

func TestRegistryAddAll(t *testing.T) {
	r := presets.NewRegistry()
	if r.Len() != 0 {
		t.Fatal("expected empty registry")
	}
	r.Add(presets.NewPreset("Custom 5m", "anchor_now - INTERVAL 5 MINUTE", "anchor_now"))
	if r.Len() != 1 {
		t.Fatalf("expected len 1, got %d", r.Len())
	}
	p := r.All()[0]
	if p.Label() != "Custom 5m" {
		t.Fatalf("expected 'Custom 5m', got %q", p.Label())
	}
	if p.FromSQL() != "anchor_now - INTERVAL 5 MINUTE" {
		t.Errorf("unexpected FromSQL: %q", p.FromSQL())
	}
}

func TestRegistryInsertionOrder(t *testing.T) {
	r := presets.NewRegistry()
	r.Add(presets.NewPreset("a", "anchor_now", "anchor_now"))
	r.Add(presets.NewPreset("b", "anchor_now", "anchor_now"))
	r.Add(presets.NewPreset("c", "anchor_now", "anchor_now"))
	got := []string{}
	for _, p := range r.All() {
		got = append(got, p.Label())
	}
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("len mismatch: got %d, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("position %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// The two registries offer the same ranges under the same labels. The end of a
// past period is spelt as the period's own end, where the SQL names the start
// of the one after it.
func TestDefaultWordsMeansTheSameRanges(t *testing.T) {
	sameEnd := map[string]string{
		"addDays(toStartOfDay(anchor_now - INTERVAL 1 DAY), 1)":       "toStartOfDay(anchor_now)",
		"addDays(toStartOfDay(anchor_now - INTERVAL 2 DAY), 1)":       "toStartOfDay(anchor_now - INTERVAL 1 DAY)",
		"addDays(toStartOfDay(anchor_now - INTERVAL 7 DAY), 1)":       "toStartOfDay(anchor_now - INTERVAL 6 DAY)",
		"addDays(toStartOfWeek(anchor_now - INTERVAL 7 DAY), 7)":      "toStartOfWeek(anchor_now)",
		"addMonths(toStartOfMonth(anchor_now - INTERVAL 1 MONTH), 1)": "toStartOfMonth(anchor_now)",
		"addYears(toStartOfYear(anchor_now - INTERVAL 1 YEAR), 1)":    "toStartOfYear(anchor_now)",
	}
	sql, words := presets.DefaultGrafana75().All(), presets.DefaultWords().All()
	if len(sql) != len(words) {
		t.Fatalf("%d SQL presets, %d in words", len(sql), len(words))
	}
	for i, p := range words {
		if p.Label() != sql[i].Label() {
			t.Fatalf("preset %d is %q and %q", i, sql[i].Label(), p.Label())
		}
		from, ok := timerangepicker.ReadBound(p.FromSQL(), false)
		if !ok || from != sql[i].FromSQL() {
			t.Errorf("%s: from %q reads as %q, want %q", p.Label(), p.FromSQL(), from, sql[i].FromSQL())
		}
		to, ok := timerangepicker.ReadBound(p.ToSQL(), true)
		if same, found := sameEnd[to]; found {
			to = same
		}
		if !ok || to != sql[i].ToSQL() {
			t.Errorf("%s: to %q reads as %q, want %q", p.Label(), p.ToSQL(), to, sql[i].ToSQL())
		}
	}
}
