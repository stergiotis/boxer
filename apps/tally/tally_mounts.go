package tally

import (
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// snapLabel is a snapshot's instant as the window writes it: to the second,
// since that is what tells two of them apart, in UTC.
func snapLabel(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

// renderMounts is the Mounts pane: every mount, and under them the snapshots
// of the mount the browse pane is on.
func (inst *App) renderMounts() {
	if inst.layout.Database != "" {
		// Which store: only said when it is not the default one, because
		// that is when a reader could be surprised by what is listed.
		c.Label("In the store " + inst.layout.DatabaseName()).Selectable(false).Wrap().Send()
	}
	if len(inst.mountRows) == 0 {
		if !inst.mountsSeen {
			c.Label("Reading the mounts…").Selectable(false).Send()
			return
		}
		c.Label("The store holds no snapshots yet. Take one with `boxer fs snapshot`, then choose Refresh the mounts in the Location menu.").Wrap().Send()
		return
	}
	if inst.paneBOpen {
		for range c.Horizontal().KeepIter() {
			c.Label("Open in pane").Selectable(false).Send()
			if selector.Segmented(inst.ids, "mounts-target", &inst.target).
				OptionIcon(paneIDA, "", "A", "A mount or snapshot chosen here opens in the first pane").
				OptionIcon(paneIDB, "", "B", "A mount or snapshot chosen here opens in the second pane").
				SendResp() {
				inst.focus = inst.target
			}
		}
		c.AddSpace(styletokens.GapInline(inst.density))
	}
	p := inst.activePane()
	var open *mountRow
	for range c.IdScope(inst.ids.PrepareStr("mounts")) {
		for i := range inst.mountRows {
			m := &inst.mountRows[i]
			sel := m.id == p.mount
			if sel {
				open = m
			}
			if c.Button(inst.ids.PrepareStr(hexID(m.id)), c.Atoms().Text(m.label()).Keep()).
				Kind(c.ButtonKindGhost).ReserveFrame().Selected(sel).Truncate().
				AccessibleName(m.label()+", "+counted(len(m.snapshots), "snapshot", "snapshots")).
				HoverText(mountTip(*m)).SendResp().HasPrimaryClicked() && !sel {
				inst.selectMountGesture(inst.target, m.id)
			}
		}
	}
	if open != nil {
		inst.renderSnapshots(p, *open)
	}
}

func mountTip(m mountRow) (tip string) {
	tip = counted(len(m.snapshots), "snapshot", "snapshots")
	if s, ok := m.latest(); ok {
		tip += ", the newest of " + snapLabel(s.Snap) + " UTC"
	}
	tip += "\nmount id " + hexID(m.id)
	if m.store != "" {
		tip += "\nstore " + m.store
	}
	return
}

// renderSnapshots lists a mount's snapshots, newest first, under the choice
// of following the newest.
func (inst *App) renderSnapshots(p *pane, m mountRow) {
	sectionhead.New("Snapshots of " + m.label()).Tip("Newest first; the times are UTC. The folder and the selection stay when you change the snapshot.").Send()
	if len(m.snapshots) == 0 {
		c.Label("None of them is complete yet.").Selectable(false).Wrap().Send()
		return
	}
	for range c.IdScope(inst.ids.PrepareStr("snaps")) {
		if c.Button(inst.ids.PrepareStr("follow"), c.Atoms().Text("Always the newest").Keep()).
			Kind(c.ButtonKindGhost).ReserveFrame().Selected(p.followLatest).
			HoverText("Move on to a newer snapshot when one arrives").SendResp().HasPrimaryClicked() && !p.followLatest {
			inst.followLatestGesture(inst.target)
		}
		for i := range m.snapshots {
			s := m.snapshots[i]
			if c.Button(inst.ids.PrepareHighEntropy(uint64(s.Snap.UnixNano())), c.Atoms().Text(snapLabel(s.Snap)).Keep()).
				Kind(c.ButtonKindGhost).ReserveFrame().Selected(!p.followLatest && p.snap.Equal(s.Snap)).
				HoverText(snapTip(s)).SendResp().HasPrimaryClicked() {
				inst.pinSnapshotGesture(inst.target, s.Snap)
			}
		}
	}
}

func snapTip(s ladingadapter.Snapshot) string {
	return counted(int(s.Entries), "entry", "entries") + ", " + humanfmt.Bytes(s.Bytes) +
		"\nkept until " + s.ExpiresAt.UTC().Format("2006-01-02")
}
