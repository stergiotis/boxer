package sccmap

import (
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"

	"github.com/stergiotis/boxer/public/analytics/stats/tdigest"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/scctree"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

// stat is what scc counted in one file, or the sum over a folder or a
// language.
type stat struct {
	files, code, lines, comments, blanks, bytes, complexity int64
	// gauged is the part of code in languages scc counts complexity for. It
	// is 0 for prose and data, whose complexity of 0 says nothing.
	gauged int64
}

func (s *stat) add(o stat) {
	s.files += o.files
	s.code += o.code
	s.lines += o.lines
	s.comments += o.comments
	s.blanks += o.blanks
	s.bytes += o.bytes
	s.complexity += o.complexity
	s.gauged += o.gauged
}

// density is the complexity per 100 lines of code; ok is false where scc
// counts none.
func (s stat) density() (v float64, ok bool) {
	if s.gauged <= 0 {
		return 0, false
	}
	return 100 * float64(s.complexity) / float64(s.gauged), true
}

// sccMetric is one number a file, a folder or a language has under scc. Of a
// folder it is taken from the folder's sums, so a ratio stays one.
type sccMetric struct {
	Name string
	// Header is the name where there is little room.
	Header string
	Of     func(s stat) (v float64, ok bool)
	// Humanize renders a value for a cell of the map: counts in a terse SI
	// form (1.5k), bytes in decimal units (1.2 MB).
	Humanize func(float64) string
	Hover    string
}

func whole(of func(s stat) int64) func(stat) (float64, bool) {
	return func(s stat) (float64, bool) { return float64(of(s)), true }
}

var (
	metricCode  = sccMetric{"Code lines", "code", whole(func(s stat) int64 { return s.code }), humanizeCount, "Lines that are neither blank nor comment only"}
	metricLines = sccMetric{"All lines", "lines", whole(func(s stat) int64 { return s.lines }), humanizeCount, "Code, comments and blank lines"}
	metricBytes = sccMetric{"Bytes", "size", whole(func(s stat) int64 { return s.bytes }), humanizeBytes, "The size of the files"}
	// metricComplexity is scc's estimate: it counts the words and signs that
	// branch or loop, such as if, for and &&.
	metricComplexity = sccMetric{"Complexity", "complexity", func(s stat) (float64, bool) { return float64(s.complexity), s.gauged > 0 }, humanizeCount,
		"How many branches and loops scc counts; a longer file has more"}
	metricDensity = sccMetric{"Complexity per 100 lines", "per 100", stat.density, humanizeRatio,
		"Branches and loops per 100 lines of code, so that a large file does not stand out for its size alone"}
)

// The choices of the two combo boxes; the first of each is the default.
var (
	sizeMetrics  = []sccMetric{metricCode, metricLines, metricBytes, metricComplexity}
	colorMetrics = []sccMetric{metricDensity, metricComplexity, metricCode, metricLines, metricBytes}
)

// humanizeCount renders a non-negative count compactly for an in-cell
// label: a bare integer below 1000, otherwise one fractional digit with a
// k / M / G suffix (1500 → "1.5k", 12000 → "12k", 2e9 → "2G"). A trailing
// ".0" is trimmed so round values read cleanly. Negatives clamp to "0".
func humanizeCount(v float64) (s string) {
	if v < 1000 {
		if v < 0 {
			v = 0
		}
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	var div float64
	var suffix string
	switch {
	case v < 1e6:
		div, suffix = 1e3, "k"
	case v < 1e9:
		div, suffix = 1e6, "M"
	default:
		div, suffix = 1e9, "G"
	}
	s = strconv.FormatFloat(v/div, 'f', 1, 64)
	s = strings.TrimSuffix(s, ".0")
	return s + suffix
}

// humanizeBytes renders a byte count via dustin/go-humanize (decimal SI:
// "1.2 kB", "3.4 MB"), matching the filepicker's size readout. Negative or
// fractional inputs are floored to a uint64 first.
func humanizeBytes(v float64) string {
	if v < 0 {
		v = 0
	}
	return humanize.Bytes(uint64(v))
}

// humanizeRatio renders a ratio with one digit after the point below 10 and
// none from there.
func humanizeRatio(v float64) string {
	if v >= 9.95 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strings.TrimSuffix(strconv.FormatFloat(max(v, 0), 'f', 1, 64), ".0")
}

// counted is a count with its noun in the right number.
func counted(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return humanfmt.Number(float64(n)) + " " + many
}

// fileEntry is one file of the scan that the filters keep.
type fileEntry struct {
	path     string // slash separated, from the root
	language string
	stat     stat
}

// repoModel is a scan as the window shows it: the files the filters keep and
// the tree the map draws of them. It is built anew when a filter or the size
// metric changes and not changed after.
type repoModel struct {
	files []fileEntry
	total stat
	// left out by the filters
	tests, generated int64

	root   *layout.Node
	stats  map[*layout.Node]stat
	paths  map[*layout.Node]string // of the root ""
	byPath map[string]*layout.Node
	// ungauged says that the map has a cell without a complexity.
	ungauged bool
}

// buildModel applies the filters and sizes the tree by size. A file of size 0
// has no cell and stays in files. root is never nil: without files it is one
// cell that says so.
func buildModel(data *sccData, size sccMetric, includeTests, includeGenerated bool) (m *repoModel) {
	m = &repoModel{root: &layout.Node{Name: "nothing scanned"}, stats: map[*layout.Node]stat{}, paths: map[*layout.Node]string{}, byPath: map[string]*layout.Node{}}
	if data != nil {
		m.root.Name = data.rootName
		for gi := range data.groups {
			m.addLanguage(&data.groups[gi], size, includeTests, includeGenerated)
		}
	}
	m.stats[m.root], m.paths[m.root], m.byPath[""] = m.total, "", m.root
	if len(m.root.Children) == 0 {
		m.root.Size = 1
	}
	return
}

func (m *repoModel) addLanguage(g *scctree.SccGroup, size sccMetric, includeTests, includeGenerated bool) {
	// scc has no list to ask: a language none of whose files has any
	// complexity is one it counts none for.
	gauged := false
	for i := range g.Files {
		gauged = gauged || g.Files[i].Complexity > 0
	}
	for i := range g.Files {
		f := &g.Files[i]
		loc := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(f.Location)), "./")
		switch {
		case loc == "" || loc == ".":
			continue
		case !includeGenerated && scctree.IsGenerated(f):
			m.generated++
			continue
		case !includeTests && scctree.IsTest(f):
			m.tests++
			continue
		}
		st := stat{files: 1, code: f.Code, lines: f.Lines, comments: f.Comment, blanks: f.Blank, bytes: f.Bytes, complexity: f.Complexity}
		if gauged {
			st.gauged = f.Code
		}
		m.files = append(m.files, fileEntry{path: loc, language: g.Name, stat: st})
		m.total.add(st)
		v, _ := size.Of(st)
		if v <= 0 {
			continue
		}
		m.ungauged = m.ungauged || st.gauged == 0
		name := loc[strings.LastIndexByte(loc, '/')+1:]
		leaf := &layout.Node{Name: name, Size: v}
		m.stats[leaf], m.paths[leaf], m.byPath[loc] = st, loc, leaf
		dir := m.dir(strings.TrimSuffix(strings.TrimSuffix(loc, name), "/"))
		dir.Children = append(dir.Children, leaf)
		for d := strings.TrimSuffix(strings.TrimSuffix(loc, name), "/"); d != ""; d = parentOf(d) {
			n := m.byPath[d]
			sum := m.stats[n]
			sum.add(st)
			m.stats[n] = sum
		}
	}
}

// parentOf is the folder above a path, "" for the root.
func parentOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

func (m *repoModel) dir(p string) (n *layout.Node) {
	if p == "" {
		return m.root
	}
	if n = m.byPath[p]; n != nil {
		return n
	}
	n = &layout.Node{Name: p[strings.LastIndexByte(p, '/')+1:]}
	m.byPath[p], m.paths[n] = n, p
	parent := m.dir(parentOf(p))
	parent.Children = append(parent.Children, n)
	return n
}

// trail is the nodes from the root down to path, or as far as the tree has
// them.
func (m *repoModel) trail(p string) (nodes []*layout.Node) {
	nodes = []*layout.Node{m.root}
	if p == "" {
		return
	}
	for i := 0; i <= len(p); i++ {
		if i < len(p) && p[i] != '/' {
			continue
		}
		n := m.byPath[p[:i]]
		if n == nil || len(n.Children) == 0 {
			return
		}
		nodes = append(nodes, n)
	}
	return
}

// under is the files of a folder and the folders below it, the largest by
// size first.
func (m *repoModel) under(dir string, size sccMetric) (files []fileEntry) {
	for _, f := range m.files {
		if dir == "" || strings.HasPrefix(f.path, dir+"/") {
			files = append(files, f)
		}
	}
	slices.SortStableFunc(files, func(a, b fileEntry) int {
		va, _ := size.Of(a.stat)
		vb, _ := size.Of(b.stat)
		if va != vb {
			if va > vb {
				return -1
			}
			return 1
		}
		return strings.Compare(a.path, b.path)
	})
	return
}

// languageRow is one language's share of a folder.
type languageRow struct {
	name string
	stat stat
}

func languagesOf(files []fileEntry) (rows []languageRow) {
	at := map[string]int{}
	for _, f := range files {
		i, ok := at[f.language]
		if !ok {
			i = len(rows)
			at[f.language] = i
			rows = append(rows, languageRow{name: f.language})
		}
		rows[i].stat.add(f.stat)
	}
	slices.SortStableFunc(rows, func(a, b languageRow) int {
		if a.stat.code != b.stat.code {
			return int(b.stat.code - a.stat.code)
		}
		return strings.Compare(a.name, b.name)
	})
	return
}

// digestOf is how a metric spreads over the files that have it.
func digestOf(files []fileEntry, m sccMetric) (d *tdigest.TDigest) {
	d = tdigest.NewTDigest()
	for _, f := range files {
		if v, ok := m.Of(f.stat); ok {
			d.Push(v)
		}
	}
	return
}

const (
	// densityScaleFloor is the least the top of the density scale stands
	// for, so a repository of plain code is not drawn as an alarm.
	densityScaleFloor = 20
	// densityMinLines is the shortest file that counts for the scale: a
	// file of three lines with one if has 33.
	densityMinLines = 20
)

// colormapFor is the scale the map is coloured on. The density runs from 0 to
// what one file in twenty exceeds, in steps of 5; a sum runs over orders of
// magnitude up to the whole tree's.
func (m *repoModel) colormapFor(metric sccMetric) *treemap.Colormap {
	if metric.Name == metricDensity.Name {
		d := tdigest.NewTDigest()
		for _, f := range m.files {
			if v, ok := f.stat.density(); ok && f.stat.gauged >= densityMinLines {
				d.Push(v)
			}
		}
		top := float64(densityScaleFloor)
		if d.Count() > 0 {
			top = max(top, 5*math.Ceil(d.Quantile(0.95)/5))
		}
		return treemap.NewColormap(scctree.ComplexityPalette, 0, top)
	}
	palette := treemap.Batlow8
	if metric.Name == metricComplexity.Name {
		palette = scctree.ComplexityPalette
	}
	v, _ := metric.Of(m.total)
	// NewLogColormap needs min < max, also of an empty scan.
	return treemap.NewLogColormap(palette, 1, max(v, 2))
}
