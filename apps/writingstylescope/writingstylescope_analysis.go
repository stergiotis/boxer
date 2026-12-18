package writingstylescope

import (
	"context"
	"iter"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/stergiotis/boxer/public/analytics/similarity/compression"
	"github.com/stergiotis/boxer/public/analytics/similarity/compression/stylometry"
	"github.com/stergiotis/boxer/public/analytics/stats"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Caps (ADR-0175 §SD4). The sweep is quadratic in section count, so it is
// bounded on both axes and refuses rather than stalling a frame. At the
// ceiling — 128 × 128 cells over sections of a few KiB — a measured sweep runs
// in well under a second on a dev box.
const (
	maxPaneBytes      = 1 << 20 // per pasted document
	maxSectionsPerDoc = 128
	maxRankedPairs    = 25 // rows in the ranked-pairs table

	// defaultMinSectionBytes is the section-length floor (§SD1). Below it a
	// compression measurement says more about frame overhead than about
	// content. Adjustable in the app.
	defaultMinSectionBytes = 200
	minMinSectionBytes     = 0
	maxMinSectionBytes     = 4000

	// convWindow / convTolerance configure the streaming convergence detector
	// used by the document-level instance sweep. Mirrors the defaults the
	// stylometry package's own tests use.
	convWindow    = 16
	convTolerance = 1.0e-3
)

// Pair is one cell of the cross-matrix: section I of document A against
// section J of document B.
type Pair struct {
	I   int
	J   int
	Ncd float64
}

// Analysis is one completed sweep. It is immutable once returned and is held
// by the app until either pane's text changes.
type Analysis struct {
	// SecA / SecB are the sections that were actually swept — the ones that
	// cleared MinSectionBytes. DroppedA / DroppedB count those that did not.
	SecA     []Section
	SecB     []Section
	DroppedA int
	DroppedB int

	// Ncd is the cross-matrix, row-major: cell (i, j) is at i*len(SecB)+j.
	Ncd []float64
	// Sorted is Ncd ascending — the ECDF sample and the ranking source.
	Sorted []float64
	// Pairs is the closest maxRankedPairs cells, ascending by Ncd.
	Pairs []Pair

	// Document-level readings from stylometry's own measurement modes, taken
	// with document A (its kept sections, concatenated) as the fixed
	// reference. Profile mode truncates both sides to a common length;
	// instance mode streams B's sections past the reference and may stop
	// early — InstConverged and InstCount say whether it did.
	ProfileNcd    float64
	ProfileCcc    float64
	InstCount     int64
	InstMin       float64
	InstMean      float64
	InstMax       float64
	InstStdDev    float64
	InstConverged bool

	MinSectionBytes int
	Elapsed         time.Duration
}

// Rows and Cols are the matrix dimensions.
func (inst *Analysis) Rows() (n int) { return len(inst.SecA) }
func (inst *Analysis) Cols() (n int) { return len(inst.SecB) }

// At returns the NCD of A-section i against B-section j. Out-of-range
// coordinates return NaN rather than panicking — a hover readout computes
// cell coordinates from cursor position and may briefly be off the grid.
func (inst *Analysis) At(i int, j int) (ncd float64) {
	if i < 0 || j < 0 || i >= inst.Rows() || j >= inst.Cols() {
		return math.NaN()
	}
	return inst.Ncd[i*inst.Cols()+j]
}

// Min and Max bound the matrix. Both are NaN for an empty matrix.
func (inst *Analysis) Min() (v float64) {
	if len(inst.Sorted) == 0 {
		return math.NaN()
	}
	return inst.Sorted[0]
}

func (inst *Analysis) Max() (v float64) {
	if len(inst.Sorted) == 0 {
		return math.NaN()
	}
	return inst.Sorted[len(inst.Sorted)-1]
}

// Quantile returns the fraction of the matrix at or below ncd — where a cell
// sits in this document pair's own background distribution. This is the number
// the app reports instead of a threshold verdict (§SD3): "closer than all but
// 0.1% of pairs" is a statement about these two documents, where "below 0.4"
// would be a statement about a corpus nobody measured.
func (inst *Analysis) Quantile(ncd float64) (q float64) {
	n := len(inst.Sorted)
	if n == 0 || math.IsNaN(ncd) {
		return math.NaN()
	}
	idx := sort.SearchFloat64s(inst.Sorted, math.Nextafter(ncd, math.Inf(1)))
	return float64(idx) / float64(n)
}

// analyze splits both documents, sweeps the section cross-product, and takes
// the two document-level readings. It is pure with respect to the app: no
// widget state, no globals beyond the compressor it allocates and drops.
//
// Errors are the cap refusals and the degenerate inputs; a per-cell
// measurement failure aborts the sweep rather than leaving a hole in the
// matrix, because a hole would be indistinguishable from a low score.
func analyze(srcA string, srcB string, minSectionBytes int) (res *Analysis, err error) {
	return analyzeWith(context.Background(), srcA, srcB, minSectionBytes, nil)
}

// analyzeWith is analyze under a context and with a progress report: report,
// when given, is called after each row of the cross-matrix with the pairs
// measured so far and the total, and a cancelled ctx stops the sweep between
// rows with ctx.Err().
func analyzeWith(ctx context.Context, srcA string, srcB string, minSectionBytes int, report func(done uint64, total uint64)) (res *Analysis, err error) {
	if len(srcA) > maxPaneBytes || len(srcB) > maxPaneBytes {
		err = eb.Build().Int("bytesA", len(srcA)).Int("bytesB", len(srcB)).Int("limit", maxPaneBytes).
			Errorf("document too large")
		return
	}
	secA, dropA := keepAtLeast(splitSections(srcA), minSectionBytes)
	secB, dropB := keepAtLeast(splitSections(srcB), minSectionBytes)
	if len(secA) == 0 || len(secB) == 0 {
		err = eb.Build().Int("sectionsA", len(secA)).Int("sectionsB", len(secB)).Int("floorBytes", minSectionBytes).
			Int("droppedA", dropA).Int("droppedB", dropB).
			Errorf("nothing to compare: too few sections reach the length floor")
		return
	}
	if len(secA) > maxSectionsPerDoc || len(secB) > maxSectionsPerDoc {
		err = eb.Build().Int("sectionsA", len(secA)).Int("sectionsB", len(secB)).Int("limit", maxSectionsPerDoc).
			Errorf("too many sections — raise the section-length floor to merge short sections out of the sweep")
		return
	}

	started := time.Now()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		err = eh.Errorf("unable to create zstd encoder: %w", err)
		return
	}
	defer func() { _ = enc.Close() }()

	res = &Analysis{
		SecA:            secA,
		SecB:            secB,
		DroppedA:        dropA,
		DroppedB:        dropB,
		MinSectionBytes: minSectionBytes,
	}
	err = res.sweep(ctx, enc, report)
	if err != nil {
		res = nil
		return
	}
	err = res.headline(ctx, enc)
	if err != nil {
		res = nil
		return
	}
	res.Elapsed = time.Since(started)
	return
}

// sweep fills the cross-matrix on the exact path (§SD5): one Measurer for
// the whole grid, C(a‖b) measured directly, C(b) cached once per column
// because it does not depend on the row.
func (inst *Analysis) sweep(ctx context.Context, enc compression.CompressorI, report func(done uint64, total uint64)) (err error) {
	measurer, err := compression.NewMeasurer(enc)
	if err != nil {
		err = eh.Errorf("unable to create compression measurer: %w", err)
		return
	}

	rows, cols := inst.Rows(), inst.Cols()
	colLen := make([]uint64, cols)
	for j, sb := range inst.SecB {
		colLen[j], err = measurer.MeasureLength(sb.Text)
		if err != nil {
			err = eb.Build().Int("sectionB", j).Errorf("unable to measure a section of B: %w", err)
			return
		}
	}

	inst.Ncd = make([]float64, rows*cols)
	total := uint64(rows * cols)
	if report != nil {
		report(0, total)
	}
	for i, sa := range inst.SecA {
		if err = ctx.Err(); err != nil {
			return
		}
		var x uint64
		x, err = measurer.MeasureLength(sa.Text)
		if err != nil {
			err = eb.Build().Int("sectionA", i).Errorf("unable to measure a section of A: %w", err)
			return
		}
		for j, sb := range inst.SecB {
			var xy uint64
			xy, err = measurer.MeasureLength(sa.Text, sb.Text)
			if err != nil {
				err = eb.Build().Int("sectionA", i).Int("sectionB", j).Errorf("unable to measure a section pair: %w", err)
				return
			}
			inst.Ncd[i*cols+j] = compression.CalculateNormalizedCompressionDistance(xy, x, colLen[j])
		}
		if report != nil {
			report(uint64((i+1)*cols), total)
		}
	}

	// The ECDF sample keeps only finite cells. NCD's denominator is a
	// compressed length and so is never zero for a section that cleared the
	// length floor, but ecdfbands rejects an unsorted sample and a stray NaN
	// would make slices.Sort produce one — cheaper to exclude than to debug.
	inst.Sorted = make([]float64, 0, len(inst.Ncd))
	for _, v := range inst.Ncd {
		if !math.IsInf(v, 0) && !math.IsNaN(v) {
			inst.Sorted = append(inst.Sorted, v)
		}
	}
	slices.Sort(inst.Sorted)
	inst.Pairs = rankPairs(inst.Ncd, cols, maxRankedPairs)
	return
}

// headline takes the two document-level readings on the opt-in dictionary
// path (§SD5), where the reference is fixed and the candidates stream past it
// — the shape stylometry's Analyzer is built for. The reference is A's kept
// sections concatenated, so both readings see the same text the matrix did.
func (inst *Analysis) headline(ctx context.Context, enc compression.CompressorI) (err error) {
	conv, err := stats.NewConvergenceDetector(convWindow, convTolerance)
	if err != nil {
		err = eh.Errorf("unable to create convergence detector: %w", err)
		return
	}
	refText := concatSections(inst.SecA)
	dictRef, err := compression.NewDictReference(refText, zstd.WithEncoderConcurrency(1))
	if err != nil {
		err = eh.Errorf("unable to create zstd dict reference: %w", err)
		return
	}
	defer func() { _ = dictRef.Close() }()

	an, err := stylometry.NewAnalyzer(refText, stylometry.Options{
		Compressor:          enc,
		DictReference:       dictRef,
		ConvergenceDetector: conv,
	})
	if err != nil {
		err = eh.Errorf("unable to create stylometry analyzer: %w", err)
		return
	}
	texts := sectionTexts(inst.SecB)

	profNcd, err := an.MeasureNcdProfile(ctx, texts)
	if err != nil {
		err = eh.Errorf("profile NCD: %w", err)
		return
	}
	inst.ProfileNcd = profNcd.Value

	profCcc, err := an.MeasureCccProfile(ctx, texts)
	if err != nil {
		err = eh.Errorf("profile CCC: %w", err)
		return
	}
	inst.ProfileCcc = profCcc.Value

	instRes, err := an.MeasureNcdInstance(ctx, texts)
	if err != nil {
		err = eh.Errorf("instance NCD: %w", err)
		return
	}
	inst.InstCount = instRes.Count
	inst.InstMin = instRes.Min
	inst.InstMean = instRes.Mean
	inst.InstMax = instRes.Max
	inst.InstStdDev = instRes.StdDev
	inst.InstConverged = instRes.Converged
	return
}

// rankPairs returns the keep closest cells, ascending by NCD. Ties keep
// row-major order, so the ranking is deterministic across runs.
func rankPairs(ncd []float64, cols int, keep int) (pairs []Pair) {
	if cols <= 0 {
		return
	}
	pairs = make([]Pair, 0, len(ncd))
	for k, v := range ncd {
		pairs = append(pairs, Pair{I: k / cols, J: k % cols, Ncd: v})
	}
	sort.SliceStable(pairs, func(a int, b int) bool { return pairs[a].Ncd < pairs[b].Ncd })
	if len(pairs) > keep {
		pairs = pairs[:keep]
	}
	return
}

// sectionTexts adapts a section slice to the iterator the stylometry
// measurement modes consume. The sequence is re-iterable — each mode ranges
// over it independently.
func sectionTexts(secs []Section) (seq iter.Seq[string]) {
	return func(yield func(string) bool) {
		for _, s := range secs {
			if !yield(s.Text) {
				return
			}
		}
	}
}

// concatSections joins the kept sections back into one document-shaped text.
func concatSections(secs []Section) (out string) {
	var sb strings.Builder
	for _, s := range secs {
		sb.WriteString(s.Text)
	}
	return sb.String()
}
