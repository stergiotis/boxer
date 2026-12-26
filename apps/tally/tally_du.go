package tally

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/fs/lading/ladingquery"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

// duSQL is the table's statement: every directory's recursive size under dir,
// largest first. The scope's own row is the total, files directly in it
// included.
func duSQL(loc location, dir string) string {
	return "SELECT directory, bytes, files FROM (\n" +
		ladingquery.Usage(ladingquery.Place{Scope: loc.scope(), Under: dir, Limit: duRowCap}) +
		"\n) ORDER BY bytes DESC, directory"
}

// duFilesSQL feeds the treemap: the largest files under the scope, capped —
// the picture is exact below the cap and a top-N approximation above it.
func duFilesSQL(loc location, dir string) string {
	return fmt.Sprintf(`SELECT path, size FROM fs(%d, %d) WHERE NOT is_dir AND %s ORDER BY size DESC LIMIT %d`,
		loc.mount.Value(), loc.snap.UnixNano(), scopePredicate(dir), duFileCap)
}

// buildDuTree turns (path, size) rows into the nested tree the treemap draws,
// rooted at the scope directory.
func buildDuTree(rootName string, res tableResult) (root *layout.Node, files int) {
	root = &layout.Node{Name: rootName}
	pc, sc := columnIndex(res.headers, "path"), columnIndex(res.headers, "size")
	if pc < 0 || sc < 0 {
		return
	}
	under := ""
	if rootName != "" && rootName != "." {
		under = rootName + "/"
	}
	index := map[*layout.Node]map[string]*layout.Node{}
	child := func(parent *layout.Node, name string) *layout.Node {
		m := index[parent]
		if m == nil {
			m = map[string]*layout.Node{}
			index[parent] = m
		}
		if n, ok := m[name]; ok {
			return n
		}
		n := &layout.Node{Name: name}
		m[name] = n
		parent.Children = append(parent.Children, n)
		return n
	}
	for _, row := range res.rows {
		if pc >= len(row) || sc >= len(row) {
			continue
		}
		size, err := strconv.ParseFloat(row[sc], 64)
		if err != nil {
			continue
		}
		segs := strings.Split(strings.TrimPrefix(row[pc], under), "/")
		node := root
		for i, seg := range segs {
			if i == len(segs)-1 {
				leaf := child(node, seg)
				leaf.Size = size
				files++
				break
			}
			node = child(node, seg)
		}
	}
	return
}

// The Disk usage tab: beside each other in a wide pane, the picture over the
// table in a narrow one.
const (
	duTableWidth  float32 = 380
	duSideBySide  float32 = 820
	duHeaderSpace float32 = 112
	duGap         float32 = 12
	duMinTreemapH float32 = 160
	duMinTableH   float32 = 110
	duTableShare  float32 = 0.34
	duFallbackW   float32 = 600
	duFallbackH   float32 = 600
	// duRowCap and duFileCap are the most folders listed and files drawn.
	duRowCap  = 300
	duFileCap = 4000
)

var duColumns = []tableColumn{
	{field: "directory", header: "folder", hover: "click a row to go into the folder", kind: cellPath, width: 160, share: 1},
	{field: "bytes", header: "size", hover: "of the files in it and below it", kind: cellBytes, width: widthBytes},
	{field: "files", header: "files", kind: cellCount, width: widthCount},
}

// duResult is a folder's sums as the tab shows them: the folder's own row,
// which is the total, apart from the folders below it.
type duResult struct {
	tableResult
	bytes  uint64
	files  int
	capped bool
}

func newDuResult(dir string, res tableResult) (out duResult) {
	out.headers, out.capped = res.headers, len(res.rows) >= duRowCap
	dc, bc, fc := columnIndex(res.headers, "directory"), columnIndex(res.headers, "bytes"), columnIndex(res.headers, "files")
	for _, row := range res.rows {
		if cell(row, dc) != dir {
			out.rows = append(out.rows, row)
			continue
		}
		out.bytes, _ = strconv.ParseUint(cell(row, bc), 10, 64)
		out.files, _ = strconv.Atoi(cell(row, fc))
	}
	return
}

// summary is what the folder holds, and what of it the tab leaves out.
func (d duResult) summary(dir string) string {
	where := "The whole snapshot"
	if dir != "." && dir != "" {
		where = dir + "/"
	}
	if d.files == 0 {
		return where + " holds no files."
	}
	text := where + " holds " + humanfmt.Bytes(d.bytes) + " in " + counted(d.files, "file", "files")
	switch {
	case d.capped:
		text += "; the " + strconv.Itoa(duRowCap) + " largest folders are listed"
	case len(d.rows) > 0:
		text += " and " + counted(len(d.rows), "folder", "folders")
	}
	if d.files > duFileCap {
		text += "; the " + grouped(duFileCap) + " largest files are drawn"
	}
	return text + "."
}

// renderDu is the Disk usage tab: folder totals as a table, the files as a
// treemap, both for the browse pane's folder and both sized to the tab.
func (inst *App) renderDu(sc *storeConn) {
	paneW, paneH := inst.paneSize("du")
	p := inst.activePane()
	loc, ok := inst.locationOf(p)
	if !ok {
		c.Label(whyNoPlace).Wrap().Send()
		return
	}
	if paneW <= 0 {
		paneW, paneH = duFallbackW, duFallbackH
	}
	dir := p.st.Dir()
	key := loc.key() + "|" + dir
	res, done, derr, busy := inst.duLane.Demand(key, func(ctx context.Context) (duResult, error) {
		rows, err := runTable(ctx, sc.exec, sc.sql, duSQL(loc, dir))
		return newDuResult(dir, rows), err
	})
	files, fdone, ferr, fbusy := inst.duFilesLane.Demand(key, func(ctx context.Context) (tableResult, error) {
		return runTable(ctx, sc.exec, sc.sql, duFilesSQL(loc, dir))
	})
	if busy || fbusy {
		// One row at a time: the sums first, then the file list.
		note := "Adding up " + inst.placeText(p) + "…"
		if !inst.waiting(&inst.duLane, "duLane", note) {
			inst.waiting(&inst.duFilesLane, "duFilesLane", note)
		}
		return
	}
	if !done || !fdone {
		return
	}
	if derr != nil {
		inst.laneFailed(&inst.duLane, "duLane", "Adding up the folder", derr)
		return
	}
	if ferr != nil {
		inst.laneFailed(&inst.duFilesLane, "duFilesLane", "Listing the files", ferr)
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		if dir != "." {
			if c.Button(inst.ids.PrepareStr("du-up"), c.Atoms().Text(icons.PhArrowUp+" Up").Keep()).Extend().
				AccessibleName("Up one folder").HoverText("Go to the folder above").SendResp().HasPrimaryClicked() {
				p.st.SetDir(path.Dir(dir))
				p.navigated = true
			}
		}
		c.Label(res.summary(dir)).Selectable(false).Wrap().Send()
	}
	if len(files.rows) == 0 {
		return
	}
	inst.syncDuTree(key, dir, files)
	bodyH := max(paneH-duHeaderSpace, duMinTreemapH+duMinTableH+duGap)
	if paneW >= duSideBySide && len(res.rows) > 0 {
		for range c.HorizontalTop().KeepIter() {
			for range c.Vertical().KeepIter() {
				c.UiSetMinWidth(duTableWidth)
				c.UiSetMaxWidth(duTableWidth)
				inst.renderDuTable(p, key, res.tableResult, duTableWidth, bodyH)
			}
			c.AddSpace(duGap)
			for range c.Vertical().KeepIter() {
				inst.duTree.Render(paneW-duTableWidth-2*duGap, bodyH)
			}
		}
		return
	}
	if len(res.rows) == 0 {
		inst.duTree.Render(paneW, bodyH)
		return
	}
	tableH := max(bodyH*duTableShare, duMinTableH)
	inst.duTree.Render(paneW, bodyH-tableH-duGap)
	c.AddSpace(duGap / 2)
	inst.renderDuTable(p, key, res.tableResult, paneW, tableH)
}

// syncDuTree gives the treemap the folder's files when they changed.
func (inst *App) syncDuTree(key, dir string, files tableResult) {
	if inst.duTreeKey == key && inst.duTree != nil {
		return
	}
	inst.duTreeKey = key
	root, _ := buildDuTree(dir, files)
	if inst.duTree != nil {
		inst.duTree.SetRoot(root)
		return
	}
	inst.duTree = treemap.New(inst.ids, "tally-du-treemap", root,
		treemap.Options{FormatValue: func(v float64) string {
			return humanfmt.Bytes(uint64(max(v, 0)))
		}})
}

func (inst *App) renderDuTable(p *pane, key string, res tableResult, w, h float32) {
	t := &inst.duTable
	t.show(key, res)
	t.columns, t.paneW, t.maxHeight = duColumns, w, h
	if clicked := t.render(inst.ids); clicked >= 0 {
		if dir := cell(res.rows[clicked], columnIndex(res.headers, "directory")); dir != "" {
			p.st.SetDir(dir)
			p.navigated = true
		}
	}
}

// placeText names a browse pane's folder.
func (inst *App) placeText(p *pane) string {
	if dir := p.st.Dir(); dir != "." {
		return dir + "/"
	}
	return inst.mountLabel(p.mount)
}
