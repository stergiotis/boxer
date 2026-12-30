package play

import (
	"github.com/apache/arrow-go/v18/arrow"
)

// play_timeline_panel.go is slice 2 of ADR-0097: the Timeline as the first
// PanelI — an observer bound to the `main` node. Accept is the existing
// resolveContract (Mode/Reject) lifted to the typed accept/reject negotiation;
// Render delegates to TimelineDriver. Selection is published as a param
// mutation through SignalEmitterI into the signal store (slice 5b).
// See doc/adr/0097-play-reactive-query-graph.md.

// mainNodeID is the canonical id of the shared result node — today's single
// QueryStore result, i.e. the degenerate single-node graph of slice 1.
const mainNodeID NodeID = "main"

// signalSelection is the param a panel writes to publish the selected row
// (ADR-0097 SD8: selection is just a panel-written signal, shared by name).
const signalSelection SignalID = "selection"

// signalTimelineMin / signalTimelineMax carry the events extent the Timeline
// publishes after each rebuild (slice 5d): UTC-formatted DateTime64(3) raw
// values that the bands node — or any other node — reads as
// `{tl_min:DateTime64(3, 'UTC')}` / `{tl_max:DateTime64(3, 'UTC')}` params.
// They replace the retired `_time_data_*` textual substitution.
const (
	signalTimelineMin SignalID = "tl_min"
	signalTimelineMax SignalID = "tl_max"
)

// signalTimelineFrom / signalTimelineTo carry the window brushed on the
// Timeline (ADR-0043 §SD16's brush), for any query to filter on as
// `{tl_from:DateTime64(3, 'UTC')}` / `{tl_to:DateTime64(3, 'UTC')}`. With no
// window brushed they span every instant DateTime64 holds, so a filter on
// them keeps everything and a query reading them runs before any brush.
const (
	signalTimelineFrom SignalID = "tl_from"
	signalTimelineTo   SignalID = "tl_to"
)

// timelineWindowFloor / timelineWindowCeil are the unbrushed window: the
// first and last instants DateTime64 represents.
const (
	timelineWindowFloor = "1900-01-01 00:00:00.000"
	timelineWindowCeil  = "2299-12-31 23:59:59.999"
)

// bandsNodeID is the id of the Timeline's bands node — the bands-editor SQL run
// on the driver's bands lane (4b). It is the chBands channel's fixed source
// (option a): a panel-authored node, not one of the split-graph nodes.
const bandsNodeID NodeID = "timeline-bands"

// timelineClaim is what the events channel claims: the column contract, and
// the row of the shared selection to mark (-1 ⇒ none).
type timelineClaim struct {
	timelineContract
	selRow int64
}

// timelinePanel adapts the Timeline to PanelI. It is a thin value over the
// existing *TimelineDriver, constructed per frame in renderTimelineTab.
type timelinePanel struct {
	driver *TimelineDriver
}

func (inst timelinePanel) ID() PanelID { return "timeline" }

// Channels: the required "events" channel (foreground marks) + the optional
// "bands" channel (background shaded ranges), filled by the bands node (4b-2).
func (inst timelinePanel) Channels() []ChannelSpec {
	return []ChannelSpec{
		{ID: chEvents, Required: true, Label: "events"},
		{ID: chBands, Required: false, Label: "bands"},
	}
}

// AcceptForChannel lifts resolveContract for the events channel (Mode/Reject);
// for chBands it accepts any bands-node result — the _tl_band_* contract is
// validated in mapBandsRecord (setBands), which reports column errors via the
// bands status line rather than as a channel reject. Pure (schema-only).
func (inst timelinePanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	if ch == chBands {
		if schema == nil {
			reason = "no bands result"
			return
		}
		claim = true
		return
	}
	ct := resolveContract(schema)
	if ct.Mode == timelineModeNone {
		reason = ct.Reject
		return
	}
	row, _ := readSelection(sig)
	claim = timelineClaim{timelineContract: ct, selRow: row}
	return
}

// Render sets the bands (mapped by the driver) before the events render — the
// band producer reads inst.bands during renderContract — then paints the events.
func (inst timelinePanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	if b, ok := filled[chBands]; ok {
		inst.driver.setBands(b.Rec)
	} else {
		inst.driver.clearBands()
	}
	ev := filled[chEvents]
	ct, ok := ev.Claim.(timelineClaim)
	if !ok {
		return
	}
	inst.driver.renderContract(ev.Rec, ct.timelineContract, ct.selRow, emit)
}
