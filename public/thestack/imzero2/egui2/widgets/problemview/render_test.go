package problemview

import (
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

const sceneKey = "scene"

type scene struct {
	sm    *c.StateManager
	board *problems.Board
	state State
	ids   *c.WidgetIdStack
}

func newScene(t *testing.T) (s *scene) {
	t.Cleanup(egui2test.Install())
	s = &scene{sm: c.CurrentApplicationState.StateManager, board: problems.NewBoard("test", 1, zerolog.Nop()), ids: c.NewWidgetIdStack()}
	return
}

func (s *scene) input() Input {
	return Input{Ids: s.ids, ScopeKey: sceneKey, Problems: s.board.Snapshot(), State: &s.state}
}

// under derives a handle inside the part's scope, then inside each nested
// scope named by path: a string pushes PrepareStr, a uint64 PrepareSeq.
func (s *scene) under(last string, path ...any) (h widgethandle.WidgetHandle) {
	var walk func(rest []any)
	walk = func(rest []any) {
		if len(rest) == 0 {
			h = widgethandle.Make(s.ids.PrepareStr(last).Derive())
			return
		}
		var id c.WidgetIdCreatorI
		switch v := rest[0].(type) {
		case string:
			id = s.ids.PrepareStr(v)
		case uint64:
			id = s.ids.PrepareSeq(v)
		}
		for range c.IdScope(id) {
			walk(rest[1:])
		}
	}
	walk(append([]any{sceneKey}, path...))
	return
}

func (s *scene) click(hs ...widgethandle.WidgetHandle) {
	s.sm.ScriptReset()
	for _, h := range hs {
		s.sm.ScriptResponse(h, c.PrimaryClickedResponseFlags)
	}
}

func TestAnEmptyBoardDrawsNoChipAndNoBadge(t *testing.T) {
	s := newScene(t)
	s.state.Open = true
	assert.False(t, RenderChip(s.input()).Drawn)
	assert.False(t, s.state.Open, "an empty board closes the window")
	assert.False(t, RenderBadge(s.input()).Drawn)
	assert.True(t, Render(s.input()).Drawn, "the list says the board is empty")
	in := s.input()
	in.HideEmpty = true
	assert.False(t, Render(in).Drawn)
}

func TestAClickOnTheChipOpensTheList(t *testing.T) {
	s := newScene(t)
	s.board.Set("conn", problems.Problem{Code: "down", Message: "The server does not answer."})
	s.board.Report("export", problems.Problem{Code: "failed", Severity: problems.SeverityWarning, Message: "The export did not finish."})
	s.click()
	res := RenderChip(s.input())
	assert.True(t, res.Drawn)
	assert.False(t, s.state.Open)
	s.click(s.under("chip"))
	RenderChip(s.input())
	assert.True(t, s.state.Open)
	s.click(s.under("more"))
	RenderChip(s.input())
	assert.False(t, s.state.Open, "the named button toggles it too")
}

func TestDismissAndActionComeBackAsData(t *testing.T) {
	s := newScene(t)
	s.board.Report("export", problems.Problem{Code: "failed", Message: "The export did not finish.",
		Cause: errors.New("disk full"), Action: problems.Action{Label: "Export again", Op: "export"}})
	e, ok := s.board.Snapshot().Worst()
	require.True(t, ok)

	s.click(s.under("dismiss", e.Id, "frame"))
	res := Render(s.input())
	assert.Equal(t, e.Id, res.Dismiss)
	assert.False(t, res.Invoked)

	s.click(s.under("action", e.Id, "frame"))
	res = Render(s.input())
	assert.True(t, res.Invoked)
	assert.Equal(t, "export", res.Action.Op)
	assert.Equal(t, e.Id, res.ActionId)
	assert.Zero(t, res.Dismiss)
}

func TestTheBadgeCountsOneAnchor(t *testing.T) {
	s := newScene(t)
	s.board.Set("grid", problems.Problem{Code: "bad_rows", Severity: problems.SeverityWarning, Message: "3 rows did not parse.", Anchor: "grid"})
	s.board.Set("conn", problems.Problem{Code: "down", Message: "The server does not answer."})
	in := s.input()
	in.Anchor = "plot"
	assert.False(t, RenderBadge(in).Drawn, "nothing about the plot")
	in.Anchor = "grid"
	assert.True(t, RenderBadge(in).Drawn)
}

func TestACauseIsWalkedOncePerRecord(t *testing.T) {
	s := newScene(t)
	s.board.Set("load", problems.Problem{Code: "load", Message: "The file did not open.", Cause: errors.New("open x: denied")})
	e, _ := s.board.Snapshot().Worst()
	first := s.state.captured(e, 1)
	require.False(t, first.IsEmpty())
	assert.Len(t, s.state.causes, 1)
	again := s.state.captured(e, 1)
	assert.Equal(t, first.Err(), again.Err())
	var none *State
	assert.False(t, none.captured(e, 1).IsEmpty(), "no state walks every time")
}

func TestToneAndIconFollowSeverity(t *testing.T) {
	sevs := []problems.SeverityE{problems.SeverityInfo, problems.SeverityWarning, problems.SeverityError}
	tones, glyphs := map[any]bool{}, map[string]bool{}
	for _, sev := range sevs {
		tones[ToneOf(sev)], glyphs[IconOf(sev)] = true, true
	}
	assert.Len(t, tones, 3, "each severity has a tone of its own")
	assert.Len(t, glyphs, 3, "and an icon of its own")
	assert.Equal(t, ToneOf(problems.SeverityError), ToneOf(problems.SeverityUnspecified))
}

func TestTheNoteFollowsTheChipWhenNewer(t *testing.T) {
	s := newScene(t)
	in := s.input()
	in.Note = "Saved as a.csv."
	assert.True(t, RenderChip(in).Drawn, "an empty board draws the note")
	s.board.Report("export", problems.Problem{Code: "failed", Message: "The export did not finish."})
	in = s.input()
	in.Note = "Saved as a.csv."
	in.NoteAt = s.board.Snapshot().Newest().Add(time.Second)
	assert.True(t, RenderChip(in).Drawn)
}
