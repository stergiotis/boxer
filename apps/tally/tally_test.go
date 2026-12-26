package tally

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/tally/launchcfg"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/componentsql"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

func TestManifestIsRegistered(t *testing.T) {
	m, ok := app.LookupManifest(ManifestId)
	require.True(t, ok, "init must register the manifest")
	assert.Equal(t, app.SurfaceWindowed, m.Surface)
	assert.NotNil(t, m.Help, "the help book ships with the app")
	assert.NotEmpty(t, m.Caps)
	for _, cap := range m.Caps {
		assert.False(t, strings.HasPrefix(cap.Pattern, "runtime.fs.handle."), "never a standing handle grant (ADR-0026 §SD7)")
	}
}

func TestClassifyByName(t *testing.T) {
	assert.Equal(t, previewKindMarkdown, classifyByName("doc/README.md"))
	assert.Equal(t, previewKindJSON, classifyByName("x.JSON"))
	assert.Equal(t, previewKindSQL, classifyByName("q.sql"))
	assert.Equal(t, previewKindGo, classifyByName("main.go"))
	assert.Equal(t, previewKindImage, classifyByName("a/b.PNG"))
	assert.Equal(t, previewKindNone, classifyByName("Makefile"), "no extension: decide from the bytes")
	assert.Equal(t, previewKindNone, classifyByName("data.bin"))
}

func TestLooksText(t *testing.T) {
	assert.True(t, looksText([]byte("hello\nworld\n")))
	assert.True(t, looksText([]byte("héllo wörld — ünïcödé")))
	assert.False(t, looksText([]byte{0x89, 'P', 'N', 'G', 0, 0}), "a NUL is the binary verdict")
	assert.False(t, looksText([]byte{0xff, 0xfe, 0xfd}), "invalid UTF-8 is binary")
	assert.True(t, looksText(nil), "empty is text, vacuously")
}

func TestHexDump(t *testing.T) {
	out := hexDump([]byte("ABCDEFGHIJKLMNOPQ\x00\x01"))
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	require.Len(t, lines, 2)
	assert.True(t, strings.HasPrefix(lines[0], "00000000  41 42 43 44 45 46 47 48  49 4a 4b 4c 4d 4e 4f 50  |ABCDEFGHIJKLMNOP|"), lines[0])
	assert.True(t, strings.HasPrefix(lines[1], "00000010  51 00 01"), lines[1])
	assert.True(t, strings.HasSuffix(lines[1], "|Q..|"), lines[1])
}

func TestInfoSQLExpands(t *testing.T) {
	mount := identifier.TaggedId(4322952322827452417)
	snap := time.Unix(0, 1755723885967744578)
	sql := infoSQL(mount, snap, "a/it's.txt")
	assert.Contains(t, sql, "fs(4322952322827452417, 1755723885967744578)")
	assert.Contains(t, sql, `WHERE path = 'a/it\'s.txt'`, "the path is a quoted literal")
	out, err := ladingsql.Expand(ladingsql.Config{Visibility: ladingsql.VisibleAll{}}, sql)
	require.NoError(t, err)
	assert.Contains(t, out, "fromUnixTimestamp64Nano", "the snapshot is pinned by nanoseconds, never toDateTime64 on a number")
	assert.Contains(t, out, "boxer.fsmeta")
}

func TestHumanSize(t *testing.T) {
	assert.Equal(t, "512 B", humanSize(512))
	assert.Equal(t, "2.0 KiB", humanSize(2048))
	assert.Equal(t, "6.1 GiB", humanSize(6582979993))
}

// Details words an entry's attributes and leaves out what it has nothing to
// say for.
func TestDetailRows(t *testing.T) {
	find := func(rows []detailRow, caption string) (r detailRow, ok bool) {
		for _, r = range rows {
			if r.caption == caption {
				return r, true
			}
		}
		return detailRow{}, false
	}
	hash := strings.Repeat("ab", 32)
	file := detailRows([]infoRow{{"node_kind", "file"}, {"content", "blocks"}, {"size", "73822"}, {"mtime", "2026-08-20 21:04:45.967744578"},
		{"mode", "420"}, {"link_target", ""}, {"text", "1"}, {"content_hash", hash}, {"err", ""}})
	for caption, want := range map[string]string{"Kind": "file", "Size": "72 KiB (73,822 bytes)", "Modified": "2026-08-20 21:04:45 UTC",
		"Permissions": "-rw-r--r--", "Content": "stored, as text"} {
		r, ok := find(file, caption)
		assert.True(t, ok, caption)
		assert.Equal(t, want, r.value, caption)
	}
	h, ok := find(file, "BLAKE3 hash")
	require.True(t, ok)
	assert.Equal(t, hash, h.hover, "the whole digest is a hover and a copy away")
	assert.Less(t, len(h.value), len(hash))
	for _, absent := range []string{"Links to", "Not read"} {
		_, ok = find(file, absent)
		assert.False(t, ok, absent)
	}

	link := detailRows([]infoRow{{"node_kind", "symlink"}, {"content", "none"}, {"size", "12"}, {"link_target", "../x"}, {"err", "permission denied"}})
	r, _ := find(link, "Links to")
	assert.Equal(t, "../x", r.value)
	r, _ = find(link, "Not read")
	assert.Equal(t, "permission denied", r.value)
	_, ok = find(link, "Size")
	assert.False(t, ok, "a link's size is the length of its target")
}

func TestQueryBuildersExpand(t *testing.T) {
	open := ladingsql.Config{Visibility: ladingsql.VisibleAll{}}
	a := location{mount: identifier.TaggedId(4322952322827452417), snap: time.Unix(0, 1755723885967744578)}
	b := location{mount: identifier.TaggedId(4322952322827452418), snap: time.Unix(0, 1755723894483286742)}
	for name, sql := range map[string]string{
		"diff whole":   diffSQL(b, a, ".", true),
		"diff subtree": diffSQL(b, a, "doc/adr", true),
		"history":      historySQL(a.mount, "adr/0198-fs-snapshot-store.md"),
		"open in play": openInPlaySQL(a, "doc"),
	} {
		out, err := ladingsql.Expand(open, sql)
		require.NoErrorf(t, err, "%s must expand: %s", name, sql)
		assert.Containsf(t, out, "boxer.fsmeta", "%s reads the store", name)
	}
	assert.Contains(t, diffSQL(b, a, "doc/adr", true), "startsWith(path, 'doc/adr/')")
	assert.Contains(t, diffSQL(b, a, ".", true), "WHERE 1)", "the root scope is no predicate")
	assert.Contains(t, historySQL(a.mount, "x"), "fs(4322952322827452417, '*')")
	assert.Contains(t, openInPlaySQL(a, "."), "fs(0x3BFE363BCF148001, 1755723885967744578)")
	refs := ladingsql.References(openInPlaySQL(a, "."))
	require.Len(t, refs, 1)
	assert.Equal(t, a.mount, refs[0].Mount)
}

func TestRcloneMountCommandAndSftpSpelling(t *testing.T) {
	loc := location{mount: identifier.TaggedId(4322952322827452417), snap: time.Date(2026, 8, 20, 21, 4, 45, 967744578, time.UTC)}
	assert.Equal(t, `rclone mount --read-only ':sftp,ssh="boxer fs sftp-stdio --mount 0x3BFE363BCF148001",shell_type=unix:/3bfe363bcf148001/latest' /mnt/tally`,
		rcloneMountCommand(loc, true))
	assert.Contains(t, rcloneMountCommand(loc, false), "/3bfe363bcf148001/20260820T210445.967744578Z'")
}

func TestSmallHelpers(t *testing.T) {
	assert.Equal(t, "1", scopePredicate("."))
	assert.Equal(t, "1", scopePredicate(""))
	assert.Equal(t, "startsWith(path, 'a/b/')", scopePredicate("a/b"))
	assert.Equal(t, 1, columnIndex([]string{"path", "Change"}, "change"))
	assert.Equal(t, -1, columnIndex([]string{"path"}, "size"))
	assert.Equal(t, "A", paneIDA.String())
	assert.Equal(t, "B", paneIDB.String())
	for _, s := range []string{"2026-08-20 21:04:45.967744578", "2026-08-20T21:04:45.967744578Z", "2026-08-20 21:04:45"} {
		_, ok := parseSnapText(s)
		assert.True(t, ok, s)
	}
	_, ok := parseSnapText("yesterday")
	assert.False(t, ok)
}

func TestM4BuildersExpand(t *testing.T) {
	open := ladingsql.Config{Visibility: ladingsql.VisibleAll{}}
	loc := location{mount: identifier.TaggedId(4322952322827452417), snap: time.Unix(0, 1755723885967744578)}
	for name, sql := range map[string]string{
		"find dir":     findSQL(loc, findScopeDir, "doc/adr", `\.md$`, ".md", 1024),
		"find mount":   findSQL(loc, findScopeMount, "doc", "", "", 0),
		"find all":     findSQL(loc, findScopeAll, "doc", "x", "", 0),
		"grep dir":     grepSQL(loc, findScopeDir, "doc", "TODO", 1000),
		"grep all":     grepSQL(loc, findScopeAll, "doc", "it's", 1000),
		"du root":      duSQL(loc, "."),
		"du subtree":   duSQL(loc, "doc/adr"),
		"du files":     duFilesSQL(loc, "doc"),
		"problems":     problemsSQL(loc),
		"history root": historySQL(loc.mount, "."),
	} {
		out, err := ladingsql.Expand(open, sql)
		require.NoErrorf(t, err, "%s must expand: %s", name, sql)
		assert.Containsf(t, out, "boxer.fs", "%s reads the store", name)
	}
	assert.Contains(t, findSQL(loc, findScopeAll, "d", "", "", 0), "fs('*')", "all mounts is the wildcard")
	assert.Contains(t, grepSQL(loc, findScopeDir, "doc", "TODO", 1000), "startsWith(path, 'doc/')")
	assert.Contains(t, grepSQL(loc, findScopeAll, "doc", "x", 1000), "fsdata('*')")
	assert.Contains(t, duSQL(loc, "doc/adr"), "HAVING directory = 'doc/adr' OR startsWith(directory, 'doc/adr/')")
	assert.Contains(t, duSQL(loc, "."), "HAVING 1")
}

func TestBuildDuTree(t *testing.T) {
	res := tableResult{headers: []string{"path", "size"}, rows: [][]string{
		{"a/b/c.txt", "10"}, {"a/b/d.txt", "5"}, {"a/e.txt", "7"}, {"f.bin", "100"}, {"bad", "x"},
	}}
	root, files := buildDuTree(".", res)
	assert.Equal(t, 4, files, "the unparsable size is skipped")
	require.Len(t, root.Children, 2, "a/ and f.bin")
	var a *layout.Node
	for _, ch := range root.Children {
		if ch.Name == "a" {
			a = ch
		}
	}
	require.NotNil(t, a)
	require.Len(t, a.Children, 2, "b/ and e.txt")
	for _, ch := range a.Children {
		if ch.Name == "b" {
			assert.Len(t, ch.Children, 2)
			assert.Equal(t, float64(0), ch.Size, "an interior node carries no own size")
		}
		if ch.Name == "e.txt" {
			assert.Equal(t, float64(7), ch.Size)
		}
	}
}

// A folder's tree starts at the folder, not at the snapshot's root.
func TestBuildDuTreeOfAFolder(t *testing.T) {
	root, files := buildDuTree("doc/adr", tableResult{headers: []string{"path", "size"}, rows: [][]string{{"doc/adr/a.md", "10"}, {"doc/adr/img/b.png", "5"}}})
	assert.Equal(t, 2, files)
	require.Len(t, root.Children, 2)
	assert.Equal(t, "a.md", root.Children[0].Name)
}

func TestDuResultKeepsTheTotalApart(t *testing.T) {
	res := newDuResult("doc", tableResult{headers: []string{"directory", "bytes", "files"},
		rows: [][]string{{"doc", "2048", "3"}, {"doc/adr", "1024", "1"}}})
	assert.Equal(t, [][]string{{"doc/adr", "1024", "1"}}, res.rows)
	assert.Equal(t, "doc/ holds 2 KiB in 3 files and 1 folder.", res.summary("doc"))
	assert.Equal(t, "The whole snapshot holds no files.", duResult{}.summary("."))
}

func TestFindScopeStrings(t *testing.T) {
	assert.Equal(t, "this folder", findScopeDir.String())
	assert.Equal(t, "this snapshot", findScopeMount.String())
	assert.Equal(t, "all mounts", findScopeAll.String())
	f := findState{what: findContents, needle: " TODO "}
	assert.Contains(t, f.armedSQL(location{mount: 4322952322827452417, snap: time.Unix(0, 1)}, "."), "match(data, 'TODO')", "a content search takes the needle, trimmed")
	f = findState{pattern: "x", minSize: "12"}
	assert.Contains(t, f.armedSQL(location{mount: 4322952322827452417, snap: time.Unix(0, 1)}, "."), "size >= 12")
	f = findState{minSize: "2 KiB", ext: ".MD"}
	sql := f.armedSQL(location{mount: 4322952322827452417, snap: time.Unix(0, 1)}, ".")
	assert.Contains(t, sql, "size >= 2048")
	assert.Contains(t, sql, "ext = '.md'", "the store has extensions in lower case")
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"": 0, "12": 12, " 10 KiB": 10240, "1.5m": 1572864, "2GB": 2 << 30} {
		got, ok := parseSize(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"big", "-1", "KiB"} {
		_, ok := parseSize(in)
		assert.False(t, ok, in)
	}
}

// A search of the whole snapshot is the same search wherever the files stand,
// so opening one of its hits does not make the next press run it again.
func TestSearchKeyIgnoresTheFolderItDoesNotUse(t *testing.T) {
	inst := newApp()
	loc := location{mount: 1, snap: time.Unix(0, 1)}
	assert.Equal(t, inst.findKey(loc, "doc"), inst.findKey(loc, "src"))
	inst.find.scope = findScopeDir
	assert.NotEqual(t, inst.findKey(loc, "doc"), inst.findKey(loc, "src"))
}

func TestFindNoteCountsAndSaysWhatWasCut(t *testing.T) {
	names := tableResult{headers: []string{"path"}}
	assert.Equal(t, "Nothing found in doc/.", findNote(names, "doc/"))
	names.rows = make([][]string, 1)
	assert.Equal(t, "1 file in this snapshot", findNote(names, "this snapshot"))
	names.rows = make([][]string, findRowCap)
	assert.Contains(t, findNote(names, "all mounts"), "500 files in all mounts: the largest")
	lines := tableResult{headers: []string{"path", "lineno"}, rows: make([][]string, 2)}
	assert.Equal(t, "2 lines in doc/", findNote(lines, "doc/"))
}

// History turns the store's order round and says where the content changed.
func TestWithVersions(t *testing.T) {
	res := withVersions(tableResult{headers: []string{"snap", "node_kind", "size", "content_hash"}, rows: [][]string{
		{"s1", "file", "10", "aa"}, {"s2", "file", "10", "aa"}, {"s3", "file", "11", "bb"},
	}})
	v := columnIndex(res.headers, versionField)
	assert.Equal(t, "s3", res.rows[0][0], "newest first")
	assert.Equal(t, []string{"changed", "unchanged", "first seen"}, []string{res.rows[0][v], res.rows[1][v], res.rows[2][v]})
	folder := withVersions(tableResult{headers: []string{"snap", "node_kind", "size", "content_hash"}, rows: [][]string{
		{"s1", "dir", "4096", ""}, {"s2", "dir", "8192", ""}}})
	assert.Equal(t, "", folder.rows[0][v], "a folder's size is bookkeeping and says nothing of its content")
}

// Shown with the times, an entry that the comparison without them leaves out
// is said to differ in its time only; a folder is such an entry too.
func TestNewDiffResultTellsTouchedFromModified(t *testing.T) {
	headers := []string{"path", "change"}
	all := func() tableResult {
		return tableResult{headers: headers, rows: [][]string{{"a", "modified"}, {"b", "modified"}, {"dir", "modified"}, {"c", "added"}}}
	}
	d := newDiffResult(all(), &tableResult{headers: headers, rows: [][]string{{"b", "modified"}, {"c", "added"}}})
	assert.Equal(t, []string{changeTouched, changeModified, changeTouched, changeAdded}, []string{d.rows[0][1], d.rows[1][1], d.rows[2][1], d.rows[3][1]})
	assert.Equal(t, "1 added · 1 modified · 2 with only a new time", d.summary())
	d = newDiffResult(all(), nil)
	assert.Equal(t, "1 added · 3 modified", d.summary(), "asked for without the times, every row differs in more")
}

func TestComponentProbes(t *testing.T) {
	reg := componentsql.NewRegistry()
	require.NoError(t, reg.Register(componentsql.Set{Store: "X", Table: "boxer.facts", Kinds: map[string]componentsql.Artefacts{
		"Thing": {Presence: "has(lr, 42)", Filter: "has(lr, 42) AND countEqual(lr, 42) = 1", Projection: "tuple(1)"},
	}}))
	mount := identifier.TaggedId(4322952322827452417)
	snap := time.Unix(0, 1755723885967744578)
	probes := componentProbes(ladingschema.Layout{}, reg, mount, snap, "a/b.txt")
	kinds := make([]string, 0, len(probes))
	for _, p := range probes {
		kinds = append(kinds, p.kind)
		assert.Contains(t, p.sql, "fromUnixTimestamp64Nano(toInt64(1755723885967744578), 'UTC')", "the snapshot pins by nanoseconds")
		assert.Contains(t, p.sql, "'a/b.txt'")
		assert.Contains(t, p.sql, "SELECT count() FROM ")
	}
	assert.Contains(t, kinds, "LadingEntry", "the store's own entry kind is probed first")
	assert.Contains(t, kinds, "LadingSnapshot")
	assert.Contains(t, kinds, "Thing", "and every registered kind after it")
	assert.Equal(t, "boxer.fsmeta", probes[0].table)
	for _, p := range probes {
		if p.kind == "Thing" {
			assert.Equal(t, "boxer.facts", p.table)
			assert.Contains(t, p.sql, "(has(lr, 42)) AND")
		}
	}
}

func TestLaunchConfigRoundTripThroughTheApp(t *testing.T) {
	inst := newApp()
	inst.applyLaunch(launchcfg.TallyLaunch{
		MountA: "3bfe363bcf148002", SnapA: "", DirA: "doc/adr",
		MountB: "0x3BFE363BCF148003", SnapB: "2026-08-20T21:04:54.483286742Z", DirB: "public",
		Sync: true, Target: "B",
	})
	assert.Equal(t, identifier.TaggedId(4322952322827452418), inst.panes[paneIDA].mount)
	assert.True(t, inst.panes[paneIDA].followLatest)
	assert.Equal(t, "doc/adr", inst.panes[paneIDA].st.Dir())
	assert.Equal(t, identifier.TaggedId(4322952322827452419), inst.panes[paneIDB].mount)
	assert.False(t, inst.panes[paneIDB].followLatest)
	assert.Equal(t, "public", inst.panes[paneIDB].st.Dir())
	assert.True(t, inst.syncBrowse)
	assert.Equal(t, paneIDB, inst.target)

	cfg := inst.composeLaunch()
	assert.Equal(t, "3bfe363bcf148002", cfg.MountA)
	assert.Equal(t, "", cfg.SnapA, "following latest records no snapshot")
	assert.Equal(t, "2026-08-20T21:04:54.483286742Z", cfg.SnapB)
	assert.Equal(t, "B", cfg.Target)
	assert.True(t, cfg.Sync)

	// Nothing done since mount: not dirty, nothing to write.
	inst.mountsSeen = true
	inst.syncWorkingsetDirty()
	b, dirty, err := inst.ComposeWorkingset()
	require.NoError(t, err)
	assert.False(t, dirty)
	assert.Nil(t, b)
	// The reader moves: dirty, and the bytes decode to what was composed.
	inst.panes[paneIDA].st.SetDir("doc")
	inst.syncWorkingsetDirty()
	b, dirty, err = inst.ComposeWorkingset()
	require.NoError(t, err)
	assert.True(t, dirty)
	out, err := buscodec.Decode[launchcfg.TallyLaunch](b)
	require.NoError(t, err)
	assert.Equal(t, "doc", out.DirA)
}

func TestParseMountText(t *testing.T) {
	id, ok := parseMountText("0x3BFE363BCF148001")
	assert.True(t, ok)
	assert.Equal(t, identifier.TaggedId(4322952322827452417), id)
	_, ok = parseMountText("")
	assert.False(t, ok)
	_, ok = parseMountText("zz")
	assert.False(t, ok)
}

// A width belongs to the result's field and to the table: the same field in
// two tables is two columns, and a field the result lacks is none.
func TestStringTableWidthColumns(t *testing.T) {
	columns := []tableColumn{{field: "path", header: "file", width: 360}, {field: "change", header: "change"}, {field: "gone", header: "gone"}}
	tb := stringTable{scopeKey: "diff-table", headers: []string{"path", "change"}, columns: columns}
	cols := tb.widthColumns()
	assert.Equal(t, []colwidth.Column{{Name: "path", Type: "text;view=diff-table"}, {Name: "change", Type: "text;view=diff-table"}}, cols)
	specs := tb.gridColumns()
	assert.Equal(t, float32(360), specs[0].Width)
	assert.Equal(t, tableDefaultWidth, specs[1].Width)
	other := stringTable{scopeKey: "find-table", headers: []string{"path"}, columns: columns}
	assert.NotEqual(t, cols[0], other.widthColumns()[0], "the same field in another table is another column")
}

// The first cell carries the row's tone; the record is rebuilt only when the
// rows change.
func TestStringTableCellsAndRecord(t *testing.T) {
	tb := stringTable{scopeKey: "diff-table", headers: []string{"path", "change"}, columns: []tableColumn{{field: "path", header: "file"}, {field: "change", header: "change"}},
		rows: [][]string{{"/a", "added"}, {"/b"}}, tone: []color.Color{color.Hex(0xff0000ff)}}
	specs := tb.gridColumns()
	first := specs[0].Cell(0)
	assert.Equal(t, "/a", first.Text)
	assert.True(t, first.Toned)
	assert.False(t, specs[1].Cell(0).Toned, "only the first cell is toned")
	assert.Equal(t, "", specs[1].Cell(1).Text, "a short row shows an empty cell")
	rec := tb.record()
	assert.Same(t, rec, tb.record(), "unchanged rows reuse the record")
	tb.rows = [][]string{{"/c", "removed"}}
	assert.NotSame(t, rec, tb.record(), "new rows rebuild it")
	tb.rec.Release()
}

// Sizes read as sizes and sort as numbers; a value that is no number sorts
// as none.
func TestStringTableSortsByTheValue(t *testing.T) {
	tb := stringTable{scopeKey: "find-table", headers: []string{"path", "size", "mtime"},
		columns: []tableColumn{{field: "size", header: "size", kind: cellBytes}, {field: "mtime", header: "modified", kind: cellTime}},
		rows:    [][]string{{"/a", "9", "2026-08-20 21:04:45.5"}, {"/b", "2048", "x"}, {"/c", "", ""}}}
	specs := tb.gridColumns()
	assert.Equal(t, "2 KiB", specs[0].Cell(1).Text)
	assert.Equal(t, "2,048 bytes", specs[0].Cell(1).Hover)
	assert.True(t, specs[0].Cell(1).RightAlign)
	assert.Equal(t, "2026-08-20 21:04", specs[1].Cell(0).Text)
	rec := tb.record()
	defer tb.rec.Release()
	tb.sort.Active, tb.sort.Col = true, 0
	assert.Equal(t, []int64{0, 1, 2}, tb.sort.OrderFor(rec, rec.NumRows()), "9 before 2048")
	assert.True(t, rec.Column(0).IsNull(2))
}

// A populated table renders headless, a click on nothing reports nothing,
// and a ceiling or none both draw.
func TestStringTableRenders(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	tb := stringTable{scopeKey: "find-table", selected: -1, headers: []string{"path", "size"}, columns: findColumns, paneW: 400,
		rows: [][]string{{"/a", "1024"}, {"/b", "2048"}}}
	for _, ceiling := range []float32{0, 120} {
		tb.maxHeight = ceiling
		assert.Equal(t, -1, tb.render(ids))
		c.CurrentApplicationState.StateManager.ScriptReset()
	}
	tb.rec.Release()
}

// Until somebody chooses it, the place Compare holds against the files is the
// snapshot before theirs, and it follows them.
func TestOtherSideFollowsUntilChosen(t *testing.T) {
	inst := newApp()
	t0 := time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)
	m := mountRow{id: identifier.TaggedId(0x3BFE363BCF148002), name: "doc", snapshots: []ladingadapter.Snapshot{{Snap: t0}, {Snap: t0.Add(-time.Hour)}, {Snap: t0.Add(-2 * time.Hour)}}}
	single := mountRow{id: identifier.TaggedId(0x3BFE363BCF148003), name: "src", snapshots: []ladingadapter.Snapshot{{Snap: t0}}}
	inst.mountRows, inst.mountsSeen = []mountRow{m, single}, true
	a, b := &inst.panes[paneIDA], &inst.panes[paneIDB]
	a.mount = m.id
	inst.followOther()
	assert.Equal(t, m.id, b.mount)
	assert.True(t, b.snap.Equal(t0.Add(-time.Hour)), "the one before the newest")
	assert.Empty(t, inst.composeLaunch().MountB, "nobody chose it, so it is not the window's to keep")

	inst.pinSnapshot(a, t0.Add(-2*time.Hour))
	inst.followOther()
	assert.True(t, b.snap.Equal(t0.Add(-time.Hour)), "the oldest is compared with the one after it")
	older, newer := compareOrder(location{a.mount, a.snap}, location{b.mount, b.snap})
	assert.True(t, older.snap.Before(newer.snap))

	inst.selectMount(a, single.id)
	inst.followOther()
	assert.Zero(t, b.mount, "one snapshot has nothing to be compared with")

	inst.chooseOther(m)
	inst.followOther()
	assert.Equal(t, m.id, b.mount, "a chosen side stays")
	cfg := inst.composeLaunch()
	assert.NotEmpty(t, cfg.MountB)
	assert.Empty(t, cfg.DirB, "the pane is not on screen")
	again := newApp()
	again.applyLaunch(cfg)
	assert.False(t, again.paneBOpen)
	assert.True(t, again.otherChosen)
}

func TestTheSecondPaneOpensAndCloses(t *testing.T) {
	inst := newApp()
	inst.applyLaunch(launchcfg.TallyLaunch{MountA: "3bfe363bcf148002", DirA: "doc", Tab: launchcfg.TabPaneB, Target: "A"})
	assert.True(t, inst.paneBOpen, "raising its tab opens it")
	assert.Equal(t, inst.panes[paneIDA].mount, inst.panes[paneIDB].mount)
	assert.Equal(t, "doc", inst.panes[paneIDB].st.Dir())
	inst.target, inst.focus, inst.syncBrowse = paneIDB, paneIDB, true
	inst.closePaneB()
	assert.Equal(t, paneIDA, inst.target, "no click goes to a pane off the screen")
	assert.Equal(t, paneIDA, inst.focus)
	cfg := inst.composeLaunch()
	assert.False(t, cfg.Sync)
	assert.Empty(t, cfg.Tab, "a restore does not open it again")
}

func TestTablesAreWiredToTheResolver(t *testing.T) {
	inst := newApp()
	assert.Len(t, inst.tables(), 6)
	for _, tb := range inst.tables() {
		assert.Nil(t, tb.res, "no host store: no resolver")
	}
}
