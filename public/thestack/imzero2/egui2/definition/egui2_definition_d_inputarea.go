package definition

// =============================================================================
// input area binding — see doc/adr/0446-operating-a-headless-host-from-a-window.md
// =============================================================================
//
// A block that hands the input over its body to Go instead of to egui's
// widgets: keys, text, pastes, the pointer and the wheel, in the order they
// happened. It is for a body that stands for something elsewhere, as the
// picture of a remote screen does.
//
// Opcodes:
//   - inputArea             — the block; its body is what the area lies over
//   - fetchR33InputAreas    — the rows: (widget id, kind, payload)
//
// The Rust side is the hand-written module rust/imzero2/src/imzero2/input_area.rs.

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

func definitionsInputArea() (nodes []ir.NodeI) {
	nodes = append(nodes, idl.NewBuilderFactoryNode("inputArea").
		WithIdentityId(true).
		AddArguments(idl.NewArgumentsBuilder().
			// The area's name in the accessibility tree.
			PlainArg("name", ctabb.S).
			// The cursor over the area, a shape code of the carrier
			// (CursorShape in input.proto); zero is the default cursor.
			PlainArg("cursor", ctabb.U32).
			Build()).
		WithSettingImmediate(true).
		WithSettingBlockIterator(true).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithApplyCodeClientRust(rustClientCode(`
if {{EguiUiOptionalOuter}}.is_some() {
    let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
    let rect = ui.scope(|ui| {
        let _ = self.interpret_outer_logged({{EguiContext}}, &mut Some(ui));
    }).response.rect;
    self.input_areas.show(ui, {{Id}}.value(), &name, rect, cursor);
} else {
    self.interpret_outer({{EguiContext}}, &mut None)?;
}
`)).
		Build())

	// Drains the rows of every area since the last call, in order: ids and
	// kinds per row, the payload lengths per row, and the payloads
	// concatenated. Go splits them per widget in StateManager.Sync.
	nodes = append(nodes, idl.NewFetcherNode("fetchR33InputAreas").
		WithApplyCodeClientRust(rustClientCode(`
let rows = self.input_areas.take_rows();
let len = rows.len();
let data: Vec<u8> = rows.iter().flat_map(|r| r.payload.iter().copied()).collect();
self.io.write_plain_u64h(len, rows.iter().map(|r| r.id))?;
self.io.write_plain_u8h(len, rows.iter().map(|r| r.kind))?;
self.io.write_plain_u32h(len, rows.iter().map(|r| r.payload.len() as u32))?;
self.io.write_plain_u8_slice(&data)?;
{{SendMessage}}
`)).
		AddReturnValue("ids", ctabb.U64h).
		AddReturnValue("kinds", ctabb.U8h).
		AddReturnValue("lens", ctabb.U32h).
		AddReturnValue("data", ctabb.U8h).
		Build())
	return
}
