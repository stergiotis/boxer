package imztop

import (
	"fmt"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// Aggregate Σ-rx / Σ-tx series colors come from the IDS qualitative
// cycle (qualitativeColor in imztop_theme.go) — slots 0/1 give a
// CVD-distinct pair from Okabe-Ito (ADR-0156), replacing the pre-IDS
// 0x44cc88 / 0xcc4488 ad-hoc duo.

// renderNetPanel is an App method because the selected-interface
// state (inst.netSelectedIfaceIdx) is per-window: clicking an entry
// in window 1's ComboBox must not flip window 2's selection.
func (inst *App) renderNetPanel(snap *PublishedSnapshot) {
	if snap.LatestNet == nil {
		inst.noFigures(snap, sysmsnap.DomainNet, "network")
		return
	}
	netSnap := snap.LatestNet

	if len(netSnap.Interfaces) == 0 {
		c.Label("No network interface was found.").Send()
		return
	}

	if inst.netSelectedIfaceIdx >= len(netSnap.Interfaces) {
		inst.netSelectedIfaceIdx = 0
	}
	current := netSnap.Interfaces[inst.netSelectedIfaceIdx]

	state := "down"
	switch {
	case current.Up && current.Running:
		state = "up"
	case current.Up:
		state = "up, no carrier"
	}
	for range c.Horizontal().KeepIter() {
		c.Label("Interface").Send()
		for range c.ComboBox(
			inst.ids.PrepareStr("net-iface-cb"),
			c.WidgetText().Text("").Keep(),
			c.WidgetText().Text(current.Name).Keep(),
		).KeepIter() {
			for i, ifc := range netSnap.Interfaces {
				selected := i == inst.netSelectedIfaceIdx
				if c.Button(inst.ids.PrepareSeq(uint64(0x200+i)), c.Atoms().Text(ifc.Name).Keep()).
					Selected(selected).
					FrameWhenInactive(!selected).
					Frame(true).
					SendResp().HasPrimaryClicked() {
					gestureOr(inst, opSelectInterface, SelectInterfaceArgs{Name: ifc.Name}, func() { inst.netSelectedIfaceIdx = i })
				}
			}
		}
		c.Label(fmt.Sprintf("%s · %s/s received · %s/s sent", state,
			humanBytes(current.RxBytesPerSec), humanBytes(current.TxBytesPerSec))).Send()
	}

	if times := snap.HistoryTimeUnixSec; len(times) >= 2 {
		inst.renderRateHistoryPlot(times, ratePlotSpec{
			plotID:            "net-io-plot",
			primaryByDev:      snap.HistoryNetRxByIface,
			secondaryByDev:    snap.HistoryNetTxByIface,
			primaryDevLabel:   "received",
			secondaryDevLabel: "sent",
			primarySum:        snap.HistoryNetRx,
			secondarySum:      snap.HistoryNetTx,
			primarySumLabel:   "All received",
			secondarySumLabel: "All sent",
		})
	}

	// No summary across interfaces: a share of capacity needs the link speed,
	// which sysmsnap.NetInterface does not carry, and one of throughputs would
	// mix a loopback with a cable.
	sectionhead.New("Addresses of " + current.Name).Send()
	addresses := 0
	for _, row := range []struct{ name, value string }{
		{"IPv4", joinShort(current.IPv4)}, {"IPv6", joinShort(current.IPv6)}, {"MAC", current.HardwareAddr},
	} {
		if row.value != "" {
			c.Label(row.name + " " + row.value).Send()
			addresses++
		}
	}
	if addresses == 0 {
		c.Label("It has none.").Send()
	}
}

func joinShort(items []string) (out string) {
	const max = 3
	if len(items) <= max {
		for i, s := range items {
			if i > 0 {
				out += ", "
			}
			out += s
		}
		return
	}
	for i := range max {
		if i > 0 {
			out += ", "
		}
		out += items[i]
	}
	out += fmt.Sprintf(", …+%d", len(items)-max)
	return
}
