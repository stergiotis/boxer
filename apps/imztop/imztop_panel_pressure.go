package imztop

import (
	"fmt"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// psiRowHeight is the per-row height of the PSI table.
const psiRowHeight float32 = 22.0

// tipPSI is the method behind the table, on the hover of its readout line (A5,
// F3): what a PSI share measures, what some and full mean, and why CPU has no
// full row.
const tipPSI = "Linux PSI (Pressure Stall Information): the share of wall time tasks spent stalled on CPU, memory or IO, averaged over 10, 60 and 300 s windows. some = at least one task stalled; full = every non-idle task stalled, a strong saturation signal. CPU has no meaningful full line, so only its some row is shown."

// renderPressurePanel shows Linux PSI (Pressure Stall Information): the share
// of wall-time tasks spent stalled on CPU / memory / IO, over 10/60/300 s
// windows. "some" = at least one task stalled; "full" = every non-idle task
// stalled (a strong saturation signal). CPU has no meaningful "full" line, so
// only its "some" row is shown.
func (inst *App) renderPressurePanel(snap *PublishedSnapshot) {
	ps := snap.LatestPSI
	if ps == nil || !ps.Available {
		c.Label("This kernel does not report pressure: it was built without CONFIG_PSI or started with psi=0.").Send()
		return
	}

	for range c.Horizontal().KeepIter() {
		for range c.HoverText(tipPSI).KeepIter() {
			c.Label("Share of the time tasks had to wait: some = at least one of them, full = all that had work").Send()
		}
	}
	c.AddSpace(inst.spaceInner())

	rows := []struct {
		label string
		p     sysmsnap.PSIPressure
	}{
		{"CPU · some", ps.CPU.Some},
		{"Memory · some", ps.Memory.Some},
		{"Memory · full", ps.Memory.Full},
		{"Disk · some", ps.IO.Some},
		{"Disk · full", ps.IO.Full},
	}

	// Register-drain table: columns → headers → row-major cells → Table().
	c.TableColumn().Initial(150.0).Resizable(true).Send()
	c.TableColumn().Initial(80.0).Resizable(true).Send()
	c.TableColumn().Initial(80.0).Resizable(true).Send()
	c.TableColumn().Remainder().Send()

	c.TableHeaderText("Waiting for").Send()
	c.TableHeaderText("Last 10 s").Send()
	c.TableHeaderText("Last 60 s").Send()
	c.TableHeaderText("Last 300 s").Send()

	for _, r := range rows {
		c.TableCellText(r.label).Send()
		c.TableCellText(fmt.Sprintf("%.1f%%", r.p.Avg10)).Send()
		c.TableCellText(fmt.Sprintf("%.1f%%", r.p.Avg60)).Send()
		c.TableCellText(fmt.Sprintf("%.1f%%", r.p.Avg300)).Send()
	}

	c.Table(inst.ids.PrepareStr("psi-table"), psiRowHeight, uint64(len(rows))).Striped(true).Send()
}
