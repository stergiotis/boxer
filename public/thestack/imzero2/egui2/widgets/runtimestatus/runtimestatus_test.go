package runtimestatus

import (
	"testing"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stretchr/testify/assert"
)

// TestRenderNilSnapshotNoPanic covers the nil-safety guard: no snapshot,
// nothing drawn, nothing reported.
func TestRenderNilSnapshotNoPanic(t *testing.T) {
	assert.NotPanics(t, func() {
		res := Render(Input{})
		assert.Equal(t, "", res.Clicked)
	})
}

// TestRenderOneFrameHeadless draws a zero-value Snapshot (every backend
// inactive) plain and clickable under the discard channel (ADR-0267 W19).
func TestRenderOneFrameHeadless(t *testing.T) {
	t.Cleanup(egui2test.Install())
	s := &Snapshot{}
	assert.NotPanics(t, func() {
		_ = Render(Input{Snapshot: s})
		res := Render(Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Snapshot: s, Clickable: true})
		assert.Equal(t, "", res.Clicked, "nothing is clicked without input")
	})
}

// A trail that is not durable warns with its reason, and the words carry the
// state without the tone.
func TestRenderTrailNotDurable(t *testing.T) {
	t.Cleanup(egui2test.Install())
	s := &Snapshot{RunIdShort: "standalone", FactsBackend: "mem", TrailNotDurable: "this host has no durable backend for boxer.facts"}
	assert.NotPanics(t, func() {
		_ = Render(Input{Snapshot: s})
		res := Render(Input{Ids: c.NewWidgetIdStack(), ScopeKey: "t", Snapshot: s, Clickable: true})
		assert.Equal(t, "", res.Clicked)
	})
	assert.Contains(t, trailWarning(s.TrailNotDurable), "audit trail not durable: this host has no durable backend for boxer.facts")
}

// A reason read each frame wins over the one captured at boot, and an
// empty one clears the row.
func TestTrailWhyIsReadEachFrame(t *testing.T) {
	why := "held"
	s := &Snapshot{TrailNotDurable: "at boot", TrailWhy: func() string { return why }}
	assert.Equal(t, "held", s.trailNotDurable())
	why = ""
	assert.Empty(t, s.trailNotDurable())
	assert.Equal(t, "at boot", (&Snapshot{TrailNotDurable: "at boot"}).trailNotDurable())
}

// The items say each service in words; a warning is not among them, since the
// host keeps those in sight.
func TestItemsAndWarnings(t *testing.T) {
	s := &Snapshot{RunIdShort: "abcd1234", FactsBackend: "ch", PersistBackend: "mem", BusActive: true, Unattended: UnattendedOn}
	texts := make([]string, 0, 8)
	for _, it := range s.items() {
		texts = append(texts, it.text)
	}
	assert.Equal(t, []string{"Run abcd1234", "Facts: ClickHouse", "App state: in memory only", "Message bus: on",
		"File access: off", "Data sets: off", "Unattended mode: on"}, texts)
	assert.Len(t, s.Warnings(), 1)
	assert.Contains(t, s.Warnings()[0], "agents act without asking")

	s.Unattended = UnattendedOff
	assert.Empty(t, s.Warnings(), "nothing to warn of")
	s.TrailNotDurable = "no run id"
	assert.Len(t, s.Warnings(), 1)
	assert.Empty(t, (*Snapshot)(nil).Warnings())
}
