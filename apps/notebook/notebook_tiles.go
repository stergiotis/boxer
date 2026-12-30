package notebook

import "github.com/stergiotis/boxer/public/keelson/runtime/app"

// A map's tiles are asked for by their place, so a cell that says where also
// says what is sent to the tile server. Tiles fetched for what an agent wrote,
// opened or ran are therefore its call's work and carry its context to the
// egress wall, as in play (ADR-0269 §SD6, ADR-0312 §SD4): they come where the
// task's grant lists the basemap, and the cell stands over country outlines
// where it does not.

// takeTiles makes the tiles fetched from now on the work of call. An agent's
// call marks them. The person's own run, or a notebook they open, takes them
// back; their edit of one cell does not, since the others are still the
// agent's. A call that is not the person's and names no task, as one through
// a link, leaves them as they are.
func (inst *App) takeTiles(call app.OperationCall) {
	if inst.tiles == nil || (call.OnBehalfOf == nil && writerOf(call).agent) {
		return
	}
	inst.tiles.SetAgentMark(call.OnBehalfOf)
}
