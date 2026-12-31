package schemaview

import (
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// TestRenderHeadless renders one frame without a host: the widget must not
// panic, must refuse a nil State, and a State must follow a swapped table by
// resetting its selection while keeping its filter.
func TestRenderHeadless(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	var st State
	if res := Render(Input{Ids: ids, ScopeKey: "t", Table: detailFixture(), State: &st}); res.Err != nil {
		t.Fatalf("render: %v", res.Err)
	}
	if st.sel.kind == selKindNone {
		t.Fatal("the first frame selects a default node")
	}
	if Render(Input{Ids: ids, ScopeKey: "t", Table: detailFixture()}).Err == nil {
		t.Fatal("a nil State must be refused")
	}
	// A different table resets the selection and keeps the filter.
	st.filter = "cel"
	st.sel = selection{kind: selKindSection, section: 1}
	other := detailFixture()
	Render(Input{Ids: ids, ScopeKey: "t", Table: other, State: &st})
	if st.sel != defaultSelection(other) || st.filter != "cel" {
		t.Fatalf("after a table swap sel=%+v filter=%q", st.sel, st.filter)
	}
}

func detailFixture() (t *common.TableDesc) {
	return fixture()
}
