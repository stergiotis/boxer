package tally

import (
	"context"
	"fmt"
	"io/fs"
	"strconv"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/componentsql"
	"github.com/stergiotis/boxer/public/storage/recordstore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// infoRow is one attribute of the selected entry as the store names it.
type infoRow struct {
	name  string
	value string
}

// detailRow is one line of the Details tab. copyAs, when set, offers the
// whole value under that name.
type detailRow struct {
	caption string
	value   string
	hover   string
	copyAs  string
}

// infoSQL is the entry's row through the store's own SQL surface, pinned to
// the pane's snapshot. The macro carries the cutoff and the visibility; the
// snapshot is the Unix-nanosecond spelling, which is the one that does not
// depend on a server time zone.
func infoSQL(mount identifier.TaggedId, snap time.Time, p string) string {
	return fmt.Sprintf(
		"SELECT node_kind, content, size, mtime, mode, link_target, text, blocks, block_size, "+
			"lower(hex(content_hash)) AS content_hash, err, snap, expires_at "+
			"FROM fs(%d, %d) WHERE path = %s",
		mount.Value(), snap.UnixNano(), ladingschema.QuoteLiteral(p))
}

// loadInfo runs the entry query off the render thread and flattens the one
// row into attribute/value pairs. A path with no row (a directory the walker
// never stat'ed, a name that does not exist) is an empty table, not an error.
func loadInfo(ctx context.Context, exec recordstore.ExecutorI, cfg ladingsql.Config, mount identifier.TaggedId, snap time.Time, p string) (rows []infoRow, err error) {
	sql, err := ladingsql.Expand(cfg, infoSQL(mount, snap, p))
	if err != nil {
		return
	}
	for rec, qerr := range exec.QueryArrow(ctx, sql) {
		if qerr != nil {
			err = qerr
			return
		}
		if rec.NumRows() == 0 {
			rec.Release()
			continue
		}
		rows = flattenRow(rec, 0, rows)
		rec.Release()
		break
	}
	if ctx.Err() != nil {
		err = eh.Errorf("%w", ctx.Err())
	}
	return
}

// flattenRow renders every column of one Arrow row as text, in schema order.
func flattenRow(rec arrow.RecordBatch, row int64, dst []infoRow) []infoRow {
	schema := rec.Schema()
	for i, f := range schema.Fields() {
		dst = append(dst, infoRow{name: f.Name, value: gloss.FormatArrowElem(rec.Column(i), row)})
	}
	return dst
}

// hashShown is how much of a digest Details shows; its hover and the copy
// have all of it.
const hashShown = 16

// detailRows words an entry's attributes for a person, leaving out what the
// entry has nothing to say for.
func detailRows(rows []infoRow) (out []detailRow) {
	raw := make(map[string]string, len(rows))
	for _, r := range rows {
		raw[r.name] = r.value
	}
	add := func(caption, value, hover string) {
		if value != "" {
			out = append(out, detailRow{caption: caption, value: value, hover: hover})
		}
	}
	add("Kind", wordOf(raw["node_kind"], map[string]string{"file": "file", "dir": "folder", "symlink": "symbolic link"}), "")
	add("Links to", raw["link_target"], "")
	isFile := raw["node_kind"] == "file"
	if isFile {
		size := raw["size"]
		if v, err := strconv.ParseUint(size, 10, 64); err == nil {
			size = humanfmt.Bytes(v)
			if v >= 1024 {
				size += " (" + grouped(v) + " bytes)"
			}
		}
		add("Size", size, "")
	}
	add("Modified", instantText(raw["mtime"]), raw["mtime"])
	if v, err := strconv.ParseUint(raw["mode"], 10, 32); err == nil {
		add("Permissions", fs.FileMode(v).String(), "")
	}
	if isFile {
		add("Content", contentWord(raw), "")
	}
	if h := raw["content_hash"]; h != "" {
		shown := h
		if len(h) > hashShown {
			shown = h[:hashShown] + "…"
		}
		out = append(out, detailRow{caption: "BLAKE3 hash", value: shown, hover: h, copyAs: "the content hash"})
	}
	add("Not read", raw["err"], "What the walk that took the snapshot was told when it read this entry")
	add("Snapshot", instantText(raw["snap"]), raw["snap"])
	add("Kept until", instantText(raw["expires_at"]), "When this snapshot leaves the store")
	return
}

// contentWord says whether the store has the file's bytes, and whether a
// search of file contents reads them.
func contentWord(raw map[string]string) string {
	switch raw["content"] {
	case "blocks":
		if raw["text"] == "true" || raw["text"] == "1" {
			return "stored, as text"
		}
		return "stored"
	case "ref":
		return "not stored, only where it was"
	case "none":
		return "not stored"
	}
	return raw["content"]
}

func wordOf(raw string, words map[string]string) string {
	if w, ok := words[raw]; ok {
		return w
	}
	return raw
}

// instantText is a stored instant to the second, with its zone.
func instantText(raw string) string {
	if t, ok := parseSnapText(raw); ok {
		return snapLabel(t) + " UTC"
	}
	return raw
}

// renderInfo is the Details tab: what the snapshot recorded about the
// selected file.
func (inst *App) renderInfo(sc *storeConn) {
	p := inst.focusPane()
	if p.selected == "" {
		c.Label("Select a file to see what the snapshot recorded about it.").Wrap().Send()
		return
	}
	snap, has := inst.paneSnapshot(p)
	if !has {
		return
	}
	laneKey := fmt.Sprintf("%x@%d:%s", p.mount.Value(), snap.UnixNano(), p.selected)
	mount, path := p.mount, p.selected
	rows, done, ierr, busy := inst.info.Demand(laneKey, func(ctx context.Context) ([]infoRow, error) {
		return loadInfo(ctx, sc.exec, sc.sql, mount, snap, path)
	})
	if busy {
		inst.waiting(&inst.info, "info", "Reading "+path+"…")
		return
	}
	if !done {
		return
	}
	if ierr != nil {
		inst.laneFailed(&inst.info, "info", "Reading the entry", ierr)
		return
	}
	inst.renderSubject(path, "in "+inst.mountLabel(mount))
	for range c.Grid(inst.ids.PrepareStr("info-grid")).NumColumns(2).KeepIter() {
		for _, r := range detailRows(rows) {
			c.LabelAtoms(c.Atoms().BeginRichText(r.caption).Weak().End().Keep()).Selectable(false).Send()
			inst.renderDetailValue(r)
			c.EndRow()
		}
	}
	for range c.CollapsingHeader(inst.ids.PrepareStr("kinds"), c.WidgetText().Text("Records about this file").Keep()).KeepIter() {
		inst.renderComponents(sc, mount, snap, path, laneKey)
	}
}

func (inst *App) renderDetailValue(r detailRow) {
	value := func() { c.Label(r.value).Send() }
	hovered := func() {
		if r.hover == "" {
			value()
			return
		}
		for range c.HoverText(r.hover).KeepIter() {
			value()
		}
	}
	if r.copyAs == "" {
		hovered()
		return
	}
	for range c.Horizontal().KeepIter() {
		hovered()
		if inst.bus != nil && c.Button(inst.ids.PrepareStr("copy-"+r.caption), c.Atoms().Text(icons.PhCopy).Keep()).Kind(c.ButtonKindGhost).Small().ReserveFrame().
			AccessibleName("Copy "+r.copyAs).HoverText("Copy "+r.copyAs).SendResp().HasPrimaryClicked() {
			inst.copyToClipboard(r.copyAs, r.hover)
		}
	}
}

// renderComponents lists which registered kinds carry this entry (ADR-0200
// M5): the store's own on the entry row (a root row is an entry and a
// snapshot), and any kind another domain formulated over the same key in its
// own table.
func (inst *App) renderComponents(sc *storeConn, mount identifier.TaggedId, snap time.Time, path, laneKey string) {
	hits, done, herr, busy := inst.components.Demand(laneKey, func(ctx context.Context) ([]componentHit, error) {
		return loadComponents(ctx, sc, componentsql.Default, mount, snap, path)
	})
	switch {
	case busy:
		c.RequestRepaint()
		c.Label("Looking them up…").Selectable(false).Send()
	case done && herr != nil:
		c.Label("They could not be looked up: " + herr.Error()).Wrap().Send()
	case done:
		for _, h := range hits {
			c.Label(h.kind + " · " + counted(int(h.rows), "row", "rows") + " in " + h.table).Selectable(false).Wrap().Send()
		}
		probes := len(componentProbes(sc.layout, componentsql.Default, mount, snap, path))
		c.Label(fmt.Sprintf("%d of the %s registered kinds have a record of it.", len(hits), grouped(uint64(probes)))).Selectable(false).Wrap().Send()
	}
}
