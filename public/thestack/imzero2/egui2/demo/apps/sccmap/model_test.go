package sccmap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/scctree"
)

func sample() *sccData {
	file := func(loc string, code, complexity int64) scctree.SccFile {
		return scctree.SccFile{Filename: loc[len(parentOf(loc)):], Location: loc, Code: code, Lines: code + 10, Comment: 6, Blank: 4, Bytes: 30 * code, Complexity: complexity}
	}
	gen := file("pkg/x.out.go", 5000, 900)
	return &sccData{rootName: "repo", resolvedRoot: "/r", groups: []scctree.SccGroup{
		{Name: "Go", Files: []scctree.SccFile{file("main.go", 100, 10), file("pkg/a.go", 200, 60), file("pkg/sub/b.go", 100, 0), file("pkg/a_test.go", 50, 5), gen}},
		{Name: "Markdown", Files: []scctree.SccFile{file("doc/x.md", 400, 0), file("empty.md", 0, 0)}},
	}}
}

func TestModelSumsFoldersAndAppliesTheFilters(t *testing.T) {
	m := buildModel(sample(), metricCode, false, false)
	assert.Equal(t, int64(1), m.tests)
	assert.Equal(t, int64(1), m.generated)
	assert.Equal(t, int64(800), m.total.code)
	assert.Equal(t, int64(5), m.total.files, "a file without code is counted")
	assert.Nil(t, m.byPath["empty.md"], "and has no cell")
	pkg := m.stats[m.byPath["pkg"]]
	assert.Equal(t, int64(300), pkg.code, "with the folders below it")
	assert.Equal(t, int64(60), pkg.complexity)
	assert.Equal(t, m.total, m.stats[m.root])
	assert.Equal(t, 800.0, m.root.TotalSize())
	assert.Equal(t, "5 files, 800 lines of code · 1 test and 1 generated left out", m.summary())
	assert.Equal(t, int64(5850), buildModel(sample(), metricCode, true, true).total.code)
}

// The ratio of a folder is that of its sums, over the languages that have a
// complexity; prose has none rather than 0.
func TestDensityIsTheRatioOfTheSums(t *testing.T) {
	m := buildModel(sample(), metricCode, false, false)
	v, ok := metricDensity.Of(m.stats[m.byPath["pkg"]])
	require.True(t, ok)
	assert.Equal(t, 20.0, v)
	_, ok = metricDensity.Of(m.stats[m.byPath["doc"]])
	assert.False(t, ok)
	v, _ = metricDensity.Of(m.total)
	assert.Equal(t, 17.5, v, "prose does not thin the code out")
	v, ok = metricDensity.Of(m.stats[m.byPath["pkg/sub/b.go"]])
	assert.True(t, ok, "code without a branch has a complexity of 0")
	assert.Zero(t, v)
	assert.True(t, m.ungauged)
}

func TestTrailStopsWhereTheTreeDoes(t *testing.T) {
	m := buildModel(sample(), metricCode, false, false)
	assert.Len(t, m.trail(""), 1)
	assert.Equal(t, m.byPath["pkg/sub"], m.trail("pkg/sub")[2])
	assert.Len(t, m.trail("pkg/gone/deeper"), 2)
	assert.Len(t, m.trail("main.go"), 1, "a file is no folder to stand in")
}

func TestUnderAndLanguages(t *testing.T) {
	m := buildModel(sample(), metricCode, false, false)
	files := m.under("pkg", metricCode)
	require.Len(t, files, 2)
	assert.Equal(t, "pkg/a.go", files[0].path, "the largest first")
	assert.Empty(t, m.under("pk", metricCode), "a folder and not a prefix")
	langs := languagesOf(m.files)
	assert.Equal(t, "Go", langs[0].name)
	assert.Equal(t, int64(3), langs[0].stat.files)
}

// A colour scale needs its ends apart, which holds without data, for an empty
// scan and for one where nothing has the measure.
func TestColormapsOfDegenerateScans(t *testing.T) {
	prose := &sccData{rootName: "r", groups: []scctree.SccGroup{{Name: "Markdown", Files: []scctree.SccFile{{Location: "a.md", Code: 1}}}}}
	for _, data := range []*sccData{nil, {rootName: "r"}, prose, sample()} {
		m := buildModel(data, metricCode, false, false)
		require.NotNil(t, m.root)
		for _, metric := range colorMetrics {
			lo, hi := m.colormapFor(metric).Range()
			assert.Less(t, lo, hi, metric.Name)
		}
	}
	_, hi := buildModel(sample(), metricCode, false, false).colormapFor(metricDensity).Range()
	assert.Equal(t, 30.0, hi, "the top is what one file in twenty exceeds")
}

func mounted(data *sccData) *App {
	inst := newApp()
	inst.data = data
	inst.rebuild()
	return inst
}

// Another measure keeps the reader in the folder they went into.
func TestRebuildKeepsTheFolder(t *testing.T) {
	inst := mounted(sample())
	require.NoError(t, inst.tm.NavigateTo(inst.model.trail("pkg/sub")))
	inst.sizeMetricIdx = 2
	inst.rebuild()
	assert.Equal(t, "pkg/sub", inst.model.paths[inst.tm.Focused()])
	assert.Equal(t, "pkg/sub", inst.folder().dir)
	assert.Len(t, inst.folder().files, 1)
	inst.view.release()
}

func TestSpreadLine(t *testing.T) {
	m := buildModel(sample(), metricCode, false, false)
	assert.Contains(t, spreadLine(metricCode, digestOf(m.files, metricCode)), "Half of 5 files have ")
	assert.EqualValues(t, 3, digestOf(m.files, metricDensity).Count(), "prose has no density to spread")
}

// The window draws headless without a scan, with one, with one that keeps no
// file, and with a file selected.
func TestFrameRenders(t *testing.T) {
	t.Cleanup(egui2test.Install())
	onlyTests := &sccData{rootName: "r", groups: []scctree.SccGroup{{Name: "Go", Files: []scctree.SccFile{{Filename: "a_test.go", Location: "a_test.go", Code: 3}}}}}
	for _, data := range []*sccData{nil, sample(), onlyTests} {
		inst := newApp()
		if data != nil {
			inst = mounted(data)
			inst.selected = "pkg/a.go"
		}
		for range 2 {
			require.NoError(t, inst.Frame(nil))
			c.CurrentApplicationState.StateManager.ScriptReset()
		}
		if data == onlyTests {
			assert.Contains(t, inst.whyEmpty(), "Include them")
		}
		inst.view.release()
	}
}

func TestHelpCorpus(t *testing.T) {
	help.SyncFromRegistry()
	apptest.HelpCorpus(t, manifest.Id)
}
