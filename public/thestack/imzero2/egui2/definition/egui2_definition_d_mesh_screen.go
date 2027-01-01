package definition

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

// definitionsMeshScreen — another host's screen, drawn from the messages of
// its mesh lane. `data` holds them, each behind a u32 length, and brings the
// screen from revision `baseRevision` to `revision`; a base of 0 replaces
// everything. A screen that does not hold the base says so on the
// starved-textures register, and the sender ships everything again.
func definitionsMeshScreen() (nodes []*ir.BuilderFactoryNode) {
	nodes = append(nodes, idl.NewBuilderFactoryNode("meshScreen").
		WithIdentityId(true).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg("widthPt", ctabb.F32).
			PlainArg("heightPt", ctabb.F32).
			PlainArg("baseRevision", ctabb.U64).
			PlainArg("revision", ctabb.U64).
			PlainArg("opacity", ctabb.F32).
			PlainArg("data", ctabb.U8h).
			Build()).
		WithConstructionCodeClientRust(rustClientCode(`0u8;`)).
		WithApplyCodeClientRust(rustClientCode(`
if {{EguiUiOptionalOuter}}.is_some() {
    let ui = {{EguiUiOptionalOuter}}.as_mut().unwrap();
    let (resp, starved) = self.mesh_screens.show(
        ui,
        c,
        {{Id}}.value(),
        egui::vec2(width_pt, height_pt),
        base_revision,
        revision,
        opacity,
        &data,
    );
    if starved {
        self.r22_starved_texture_ids.push({{Id}}.value());
    }
    if self.r8_response_flags_filter.match_response_any(&resp) {
        let mut res = ResponseFlags::empty();
        res.populate(&resp);
        self.r7_push({{Id}}.value(), res);
    }
}
`)).
		WithSettingImmediate(true).
		WithReturnType(structMeshScreen()).
		Build())
	return nodes
}
