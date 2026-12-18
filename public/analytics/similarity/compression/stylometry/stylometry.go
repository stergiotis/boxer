// Package stylometry performs compression-based authorship and text-similarity
// analysis in streaming Instance mode and equal-length Profile mode on top of
// [github.com/stergiotis/boxer/public/analytics/similarity/compression]
// (ADR-0430 §SD7).
package stylometry

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"math"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/analytics/similarity/compression"
	"github.com/stergiotis/boxer/public/analytics/stats"
	"github.com/stergiotis/boxer/public/observability/eh"
)

var (
	// ErrEmptyInput is returned when the reference text or candidate sequence
	// contains no non-empty content to measure.
	ErrEmptyInput = errors.New("stylometry: empty input")
	// ErrInvalidOptions is returned when Analyzer options are missing required
	// dependencies or inconsistent.
	ErrInvalidOptions = errors.New("stylometry: invalid options")
)

// Options configures an [Analyzer].
type Options struct {
	// Compressor supplies the exact compressor used for Profile mode and for
	// Instance mode when DictReference is nil. At least one of Compressor or
	// DictReference must be provided; Profile mode requires Compressor.
	Compressor compression.CompressorI

	// DictReference enables the opt-in zstd raw-dictionary approximation in
	// Instance mode. When set, its ReferenceText must match the referenceText
	// passed to [NewAnalyzer]. Ownership stays with the caller.
	DictReference *compression.DictReference

	// ConvergenceDetector enables early stopping in Instance mode once the
	// metric's variance CI converges. When nil, Instance mode consumes the
	// entire sequence (or until ctx is cancelled).
	ConvergenceDetector *stats.ConvergenceDetector

	// Separator is written between consecutive candidate texts when
	// concatenating them in Profile mode so adjacent texts do not fuse across
	// boundaries. Empty defaults to "\n" unless DisableSeparator is set.
	Separator        string
	DisableSeparator bool
}

// InstanceResult summarizes an Instance-mode sweep over a sequence of texts.
type InstanceResult struct {
	TotalLength uint64
	Count       int64
	Min         float64
	Mean        float64
	Max         float64
	StdDev      float64
	Converged   bool
	Truncated   bool
}

// ProfileResult summarizes an equal-length Profile-mode comparison.
type ProfileResult struct {
	// TotalLength is the common byte length (aligned to a UTF-8 rune boundary)
	// compared between the reference and the concatenated candidates.
	TotalLength uint64
	// Count is the number of candidate texts consumed to fill the profile.
	Count int64
	// Value is the primary metric computed by the called method (NCD or CCC).
	Value float64
	// CrossEntropyRate is conditional compressed bytes per uncompressed byte:
	// (C(xy) - C(x)) / TotalLength.
	CrossEntropyRate float64
	// RelativeCompression is (C(xy) - C(x)) / C(y), or NaN when C(y) was not
	// measured (e.g. MeasureCccProfile).
	RelativeCompression float64
}

// Analyzer measures compression-based similarity between a fixed reference
// text and candidate text streams in Profile and Instance modes.
//
// An Analyzer is not safe for concurrent use.
type Analyzer struct {
	referenceText string
	refCompLen    uint64
	measurer      *compression.Measurer
	dictRef       *compression.DictReference
	conv          *stats.ConvergenceDetector
	separator     string
	buf           bytes.Buffer
}

// NewAnalyzer constructs an Analyzer for referenceText using opts.
func NewAnalyzer(referenceText string, opts Options) (inst *Analyzer, err error) {
	if len(referenceText) == 0 {
		return nil, eh.Errorf("reference text must not be empty: %w", ErrEmptyInput)
	}
	if opts.Compressor == nil && opts.DictReference == nil {
		return nil, eh.Errorf("either Compressor or DictReference must be provided: %w", ErrInvalidOptions)
	}
	if opts.DictReference != nil && opts.DictReference.ReferenceText() != referenceText {
		return nil, eh.Errorf("DictReference text does not match referenceText: %w", ErrInvalidOptions)
	}

	var measurer *compression.Measurer
	var refCompLen uint64
	if opts.Compressor != nil {
		measurer, err = compression.NewMeasurer(opts.Compressor)
		if err != nil {
			return nil, eh.Errorf("unable to initialize measurer: %w", err)
		}
		refCompLen, err = measurer.MeasureLength(referenceText)
		if err != nil {
			return nil, eh.Errorf("unable to measure reference text: %w", err)
		}
	} else {
		refCompLen = opts.DictReference.ReferenceCompressedLen()
	}

	sep := opts.Separator
	if !opts.DisableSeparator && sep == "" {
		sep = "\n"
	}

	inst = &Analyzer{
		referenceText: referenceText,
		refCompLen:    refCompLen,
		measurer:      measurer,
		dictRef:       opts.DictReference,
		conv:          opts.ConvergenceDetector,
		separator:     sep,
	}
	return inst, nil
}

// ReferenceText returns the fixed reference text.
func (inst *Analyzer) ReferenceText() string { return inst.referenceText }

// ReferenceCompressedLen returns C(referenceText).
func (inst *Analyzer) ReferenceCompressedLen() uint64 { return inst.refCompLen }

func (inst *Analyzer) measureInstanceJoint(candidate string) (xy uint64, refLen uint64, err error) {
	if inst.dictRef != nil {
		xy, err = inst.dictRef.MeasureJointLength(candidate)
		return xy, inst.dictRef.ReferenceCompressedLen(), err
	}
	xy, err = inst.measurer.MeasureLength(inst.referenceText, candidate)
	return xy, inst.refCompLen, err
}

func (inst *Analyzer) measureInstanceCandidate(candidate string) (y uint64, err error) {
	if inst.dictRef != nil {
		return inst.dictRef.MeasureCandidateLength(candidate)
	}
	return inst.measurer.MeasureLength(candidate)
}

func (inst *Analyzer) runInstance(
	ctx context.Context,
	texts iter.Seq[string],
	score func(candidate string) (float64, error),
) (res InstanceResult, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var st *stats.StreamStats
	if inst.conv != nil {
		inst.conv.Reset()
	} else {
		st = stats.NewStreamStats()
	}

	for t2 := range texts {
		if cErr := ctx.Err(); cErr != nil {
			res.Truncated = true
			inst.fillInstanceStats(&res, st)
			return res, cErr
		}
		if len(t2) == 0 {
			continue
		}
		v, sErr := score(t2)
		if sErr != nil {
			return res, sErr
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		res.TotalLength += uint64(len(t2))
		if inst.conv != nil {
			res.Converged = inst.conv.Push(v)
			if res.Converged {
				break
			}
		} else {
			st.Push(v)
		}
	}

	inst.fillInstanceStats(&res, st)
	if res.Count == 0 {
		return res, ErrEmptyInput
	}
	return res, nil
}

func (inst *Analyzer) fillInstanceStats(res *InstanceResult, st *stats.StreamStats) {
	if inst.conv != nil {
		st = inst.conv.Stats()
	}
	res.Count = st.Count()
	res.Min = st.Min()
	res.Mean = st.Mean()
	res.Max = st.Max()
	res.StdDev = st.StdDev()
}

// MeasureNcdInstance streams candidate texts against the reference text and
// summarizes their per-text NCD distribution, stopping early if ctx is
// cancelled or the configured ConvergenceDetector converges.
func (inst *Analyzer) MeasureNcdInstance(ctx context.Context, texts iter.Seq[string]) (InstanceResult, error) {
	return inst.runInstance(ctx, texts, func(t2 string) (float64, error) {
		xy, x, err := inst.measureInstanceJoint(t2)
		if err != nil {
			return 0, err
		}
		y, err := inst.measureInstanceCandidate(t2)
		if err != nil {
			return 0, err
		}
		return compression.CalculateNormalizedCompressionDistance(xy, x, y), nil
	})
}

// MeasureCrossEntropyInstance streams candidate texts against the reference
// text and summarizes their length-normalized conditional cross-entropy rate
// (C(xy) - C(x)) / len(t2) (compressed bytes per uncompressed byte).
func (inst *Analyzer) MeasureCrossEntropyInstance(ctx context.Context, texts iter.Seq[string]) (InstanceResult, error) {
	return inst.runInstance(ctx, texts, func(t2 string) (float64, error) {
		xy, x, err := inst.measureInstanceJoint(t2)
		if err != nil {
			return 0, err
		}
		ccc := compression.CalculateConditionalComplexityOfCompression(xy, x)
		return compression.CalculateCrossEntropyRate(ccc, uint64(len(t2))), nil
	})
}

// MeasureRelativeCompressionInstance streams candidate texts against the
// reference text and summarizes their length-normalized relative compression
// (C(xy) - C(x)) / C(y).
func (inst *Analyzer) MeasureRelativeCompressionInstance(ctx context.Context, texts iter.Seq[string]) (InstanceResult, error) {
	return inst.runInstance(ctx, texts, func(t2 string) (float64, error) {
		xy, x, err := inst.measureInstanceJoint(t2)
		if err != nil {
			return 0, err
		}
		y, err := inst.measureInstanceCandidate(t2)
		if err != nil {
			return 0, err
		}
		ccc := compression.CalculateConditionalComplexityOfCompression(xy, x)
		return compression.CalculateRelativeCompression(ccc, y), nil
	})
}

// truncateUTF8 returns the longest prefix of s whose byte length is at most
// maxBytes without splitting a multi-byte UTF-8 rune.
func truncateUTF8(s string, maxBytes int) string {
	if maxBytes >= len(s) {
		return s
	}
	if maxBytes <= 0 {
		return ""
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (inst *Analyzer) gatherEqualLengthProfile(ctx context.Context, texts iter.Seq[string]) (t1Trunc string, t2Trunc string, count int64, totalLength uint64, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	t1 := inst.referenceText
	inst.buf.Reset()
	limit := len(t1)
	for t := range texts {
		if err = ctx.Err(); err != nil {
			return "", "", 0, 0, err
		}
		if len(t) == 0 {
			continue
		}
		if count > 0 && inst.separator != "" {
			_, _ = inst.buf.WriteString(inst.separator)
		}
		count++
		_, _ = inst.buf.WriteString(t)
		if inst.buf.Len() >= limit {
			break
		}
	}
	if count == 0 || inst.buf.Len() == 0 {
		return "", "", 0, 0, ErrEmptyInput
	}
	rawCap := min(limit, inst.buf.Len())
	t1Trunc = truncateUTF8(t1, rawCap)
	t2Trunc = truncateUTF8(inst.buf.String(), rawCap)
	// Align both to the shorter rune-safe length so both profiles have equal
	// (or near-equal, within at most 3 bytes for differing trailing multi-byte
	// runes) byte length without ever splitting a UTF-8 code point.
	common := min(len(t1Trunc), len(t2Trunc))
	if common == 0 {
		return "", "", 0, 0, ErrEmptyInput
	}
	if len(t1Trunc) > common {
		t1Trunc = truncateUTF8(t1Trunc, common)
	}
	if len(t2Trunc) > common {
		t2Trunc = truncateUTF8(t2Trunc, common)
	}
	totalLength = uint64(min(len(t1Trunc), len(t2Trunc)))
	if totalLength == 0 {
		return "", "", 0, 0, ErrEmptyInput
	}
	return t1Trunc, t2Trunc, count, totalLength, nil
}

func (inst *Analyzer) requireProfileMeasurer() error {
	if inst.measurer == nil {
		return eh.Errorf("profile mode requires Options.Compressor: %w", ErrInvalidOptions)
	}
	return nil
}

// MeasureCccProfile concatenates candidate texts (separated by Separator) up
// to the reference text's length on a UTF-8 rune boundary and measures exact
// conditional complexity of compression C(t1||t2) - C(t1) along with its
// length-normalized cross-entropy rate.
func (inst *Analyzer) MeasureCccProfile(ctx context.Context, texts iter.Seq[string]) (res ProfileResult, err error) {
	if err = inst.requireProfileMeasurer(); err != nil {
		return res, err
	}
	t1Trunc, t2Trunc, count, totalLength, err := inst.gatherEqualLengthProfile(ctx, texts)
	if err != nil {
		return res, err
	}
	x := inst.refCompLen
	if len(t1Trunc) != len(inst.referenceText) {
		x, err = inst.measurer.MeasureLength(t1Trunc)
		if err != nil {
			return res, err
		}
	}
	xy, err := inst.measurer.MeasureLength(t1Trunc, t2Trunc)
	if err != nil {
		return res, err
	}
	ccc := compression.CalculateConditionalComplexityOfCompression(xy, x)
	return ProfileResult{
		TotalLength:         totalLength,
		Count:               count,
		Value:               ccc,
		CrossEntropyRate:    compression.CalculateCrossEntropyRate(ccc, uint64(len(t2Trunc))),
		RelativeCompression: math.NaN(),
	}, nil
}

// MeasureNcdProfile concatenates candidate texts (separated by Separator) up
// to the reference text's length on a UTF-8 rune boundary and measures exact
// NCD, cross-entropy rate, and relative compression.
func (inst *Analyzer) MeasureNcdProfile(ctx context.Context, texts iter.Seq[string]) (res ProfileResult, err error) {
	if err = inst.requireProfileMeasurer(); err != nil {
		return res, err
	}
	t1Trunc, t2Trunc, count, totalLength, err := inst.gatherEqualLengthProfile(ctx, texts)
	if err != nil {
		return res, err
	}
	x := inst.refCompLen
	if len(t1Trunc) != len(inst.referenceText) {
		x, err = inst.measurer.MeasureLength(t1Trunc)
		if err != nil {
			return res, err
		}
	}
	xy, err := inst.measurer.MeasureLength(t1Trunc, t2Trunc)
	if err != nil {
		return res, err
	}
	y, err := inst.measurer.MeasureLength(t2Trunc)
	if err != nil {
		return res, err
	}
	ccc := compression.CalculateConditionalComplexityOfCompression(xy, x)
	return ProfileResult{
		TotalLength:         totalLength,
		Count:               count,
		Value:               compression.CalculateNormalizedCompressionDistance(xy, x, y),
		CrossEntropyRate:    compression.CalculateCrossEntropyRate(ccc, uint64(len(t2Trunc))),
		RelativeCompression: compression.CalculateRelativeCompression(ccc, y),
	}, nil
}
