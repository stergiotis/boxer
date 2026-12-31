package selector

import (
	"testing"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestDropdownClosedText(t *testing.T) {
	cur := perAttr
	d := Dropdown(nil, "k", &cur).Option(perRow, "per row").Option(perAttr, "per attribute").Placeholder("Pick one")
	if got := d.shownText(); got != "per attribute" {
		t.Errorf("closed text = %q, want the current option's label", got)
	}
	if got := d.ClosedText("attr").shownText(); got != "attr" {
		t.Errorf("closed text = %q, want the text of ClosedText", got)
	}
	cur = perCell
	if got := d.shownText(); got != "Pick one" {
		t.Errorf("closed text = %q, want the placeholder", got)
	}
}

// optionHandle is the handle of the option of a dropdown under scope whose
// place is i.
func optionHandle(ids *c.WidgetIdStack, scope string, d DropdownFluid[gran], i int) (h widgethandle.WidgetHandle) {
	for range c.IdScope(ids.PrepareStr(scope)) {
		for range c.IdScope(ids.PrepareStr("box")) {
			for range c.IdScope(ids.PrepareStr("options")) {
				h = widgethandle.Make(d.idFor(i).Derive())
			}
		}
	}
	return
}

func TestDropdownClickCommitsUnlessGreyed(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	ids := c.NewWidgetIdStack()
	cur := perRow
	base := func() DropdownFluid[gran] {
		return Dropdown(ids, "g", &cur).AccessibleName("Granularity").
			Option(perRow, "per row").OptionTip(perAttr, "per attribute", "un-pivoted")
	}
	for _, tc := range []struct {
		name string
		d    DropdownFluid[gran]
		opt  int
		want bool
	}{
		{"another option", base(), 1, true},
		{"the current option", base(), 0, false},
		{"with a tooltip", base().Tip("How a row is counted"), 1, true},
		{"a greyed box", base().Why("", "Nothing is open."), 1, false},
		{"a greyed option", base().OptionWhy(perCell, "per cell", "No cells here."), 2, false},
		{"an option whose reason is empty", base().OptionWhy(perCell, "per cell", ""), 2, true},
		{"sized", base().Width(80).Truncate().Caption("counted"), 1, true},
	} {
		cur = perRow
		sm.ScriptReset()
		if tc.d.SendResp() || cur != perRow {
			t.Errorf("%s: a frame with no click changed the choice", tc.name)
		}
		sm.ScriptReset()
		sm.ScriptResponse(optionHandle(ids, "g", tc.d, tc.opt), c.PrimaryClickedResponseFlags)
		got := tc.d.SendResp()
		if got != tc.want || (cur == tc.d.opts[tc.opt].value) != (tc.want || tc.opt == 0) {
			t.Errorf("%s: changed = %v, choice = %v", tc.name, got, cur)
		}
	}
}

func TestDropdownIdFollowsTheValue(t *testing.T) {
	var cur gran
	ids := c.NewWidgetIdStack()
	without := Dropdown(ids, "k", &cur).Option(perAttr, "b")
	with := Dropdown(ids, "k", &cur).Options([]gran{perRow, perAttr}, func(gran) string { return "x" })
	if optionHandle(ids, "k", without, 0) != optionHandle(ids, "k", with, 1) {
		t.Error("an option's id moved with its place")
	}
}
