package definition

import (
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
)

// CheckEffects validates the egui2 IDL including that every procedural node
// declares what its apply code reaches (ADR-0281 §SD5).
func CheckEffects(nodes []ir.NodeI) error {
	return ir.Validate(nodes, ir.RequireProceduralEffects(), ir.WithReservedNodeNames("EndFrame"))
}
