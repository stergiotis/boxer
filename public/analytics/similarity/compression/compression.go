// Package compression implements compression-based similarity primitives
// (NCD, CCC, relative compression, and cross-entropy rate) over resettable
// compressors, split into an exact concatenation [Measurer] and an explicit
// opt-in zstd raw-dictionary [DictReference] (ADR-0439 §SD7).
package compression

import (
	"errors"
	"io"
	"math"

	"github.com/klauspost/compress/zstd"
	"github.com/stergiotis/boxer/public/ea"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/unsafeperf"
)

var (
	// ErrNilCompressor is returned when a nil CompressorI is passed.
	ErrNilCompressor = errors.New("compression: nil compressor")
	// ErrNotResettable is returned when a compressor implements neither
	// ResettableErrI nor ResettableVoidI.
	ErrNotResettable = errors.New("compression: compressor is not resettable")
)

// CompressorI is the minimal streaming writer/closer contract for compressors
// used by [Measurer]. Implementations must also satisfy [ResettableVoidI] or
// [ResettableErrI].
type CompressorI interface {
	io.Writer
	io.Closer
}

// ResettableVoidI is implemented by compressors whose Reset method does not
// return an error (e.g. gzip.Writer, zstd.Encoder).
type ResettableVoidI interface {
	Reset(w io.Writer)
}

// ResettableErrI is implemented by compressors whose Reset method returns an
// error.
type ResettableErrI interface {
	Reset(w io.Writer) (err error)
}

// ResetCompressor resets compressor to write into w.
func ResetCompressor(compressor CompressorI, w io.Writer) (err error) {
	if compressor == nil {
		return ErrNilCompressor
	}
	if encR, ok := compressor.(ResettableErrI); ok {
		err = encR.Reset(w)
		if err != nil {
			return eh.Errorf("unable to reset compressor: %w", err)
		}
		return nil
	}
	if encV, ok := compressor.(ResettableVoidI); ok {
		encV.Reset(w)
		return nil
	}
	return ErrNotResettable
}

// Measurer measures exact compressed byte lengths C(p0 || p1 || ...) using a
// resettable compressor. It performs no hidden dictionary approximation and
// emits no logs.
//
// A Measurer is reusable across calls on a single goroutine and is not safe
// for concurrent use. Call [Measurer.Close] when finished to release any
// resources held by the underlying compressor.
type Measurer struct {
	encoder  CompressorI
	szWriter ea.SizeMeasureWriter
}

// NewMeasurer wraps compressor after verifying that it is non-nil and
// resettable.
func NewMeasurer(compressor CompressorI) (inst *Measurer, err error) {
	if compressor == nil {
		return nil, ErrNilCompressor
	}
	inst = &Measurer{
		encoder: compressor,
	}
	if err = ResetCompressor(compressor, &inst.szWriter); err != nil {
		return nil, err
	}
	return inst, nil
}

// MeasureLength returns the exact compressed byte length of the concatenation
// of parts. Passing zero parts or only empty strings measures the compressor's
// empty-stream framing length.
func (inst *Measurer) MeasureLength(parts ...string) (compressedLen uint64, err error) {
	inst.szWriter.Size = 0
	if err = ResetCompressor(inst.encoder, &inst.szWriter); err != nil {
		return 0, err
	}
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		if _, err = inst.encoder.Write(unsafeperf.UnsafeStringToBytes(p)); err != nil {
			return 0, eh.Errorf("unable to write to compressor: %w", err)
		}
	}
	if err = inst.encoder.Close(); err != nil {
		return 0, eh.Errorf("unable to close compressor: %w", err)
	}
	return inst.szWriter.Size, nil
}

// Close releases resources held by the underlying compressor.
func (inst *Measurer) Close() error {
	if inst == nil || inst.encoder == nil {
		return nil
	}
	return inst.encoder.Close()
}

// DictReference preloads a fixed reference text as a raw zstd dictionary so
// many candidates can be scored against it without re-compressing the
// reference on every call.
//
// Both the plain encoder (measuring C(x) and C(y)) and the dictionary encoder
// (measuring C_x(y)) are constructed with identical zstd encoder options so
// their frame headers and compression levels match.
//
// The joint approximation C(x) + C_x(y) is asymmetric in general (x as
// dictionary vs y as dictionary) and differs from exact concatenation C(x||y)
// when x exceeds zstd's window size or dictionary framing overhead matters;
// callers wanting exact symmetric concatenation should use [Measurer].
//
// A DictReference is not safe for concurrent use. Call [DictReference.Close]
// when finished.
type DictReference struct {
	referenceText          string
	referenceCompressedLen uint64
	plainEncoder           *zstd.Encoder
	dictEncoder            *zstd.Encoder
	szWriter               ea.SizeMeasureWriter
}

// NewDictReference constructs a DictReference for referenceText using opts for
// both the plain and dictionary-preloaded zstd encoders.
func NewDictReference(referenceText string, opts ...zstd.EOption) (inst *DictReference, err error) {
	plainEnc, err := zstd.NewWriter(nil, opts...)
	if err != nil {
		return nil, eh.Errorf("unable to create plain zstd encoder: %w", err)
	}
	dictOpts := make([]zstd.EOption, len(opts)+1)
	copy(dictOpts, opts)
	dictOpts[len(opts)] = zstd.WithEncoderDictRaw(0, unsafeperf.UnsafeStringToBytes(referenceText))
	dictEnc, err := zstd.NewWriter(nil, dictOpts...)
	if err != nil {
		_ = plainEnc.Close()
		return nil, eh.Errorf("unable to create dict zstd encoder: %w", err)
	}
	inst = &DictReference{
		referenceText: referenceText,
		plainEncoder:  plainEnc,
		dictEncoder:   dictEnc,
	}
	refLen, err := inst.measureWith(inst.plainEncoder, referenceText)
	if err != nil {
		_ = inst.Close()
		return nil, eh.Errorf("unable to measure reference text: %w", err)
	}
	inst.referenceCompressedLen = refLen
	return inst, nil
}

// ReferenceText returns the fixed reference text preloaded into this reference.
func (inst *DictReference) ReferenceText() string { return inst.referenceText }

// ReferenceCompressedLen returns C(referenceText) measured by the matching
// plain zstd encoder.
func (inst *DictReference) ReferenceCompressedLen() uint64 { return inst.referenceCompressedLen }

// MeasureCandidateLength returns C(text) using the matching plain encoder.
func (inst *DictReference) MeasureCandidateLength(text string) (compressedLen uint64, err error) {
	return inst.measureWith(inst.plainEncoder, text)
}

// MeasureConditionalLength returns C_ref(text), the compressed byte length of
// text alone with referenceText preloaded as raw zstd history.
func (inst *DictReference) MeasureConditionalLength(text string) (compressedLen uint64, err error) {
	return inst.measureWith(inst.dictEncoder, text)
}

// MeasureJointLength approximates C(referenceText || text) as
// C(referenceText) + C_ref(text).
func (inst *DictReference) MeasureJointLength(text string) (compressedLen uint64, err error) {
	condLen, err := inst.MeasureConditionalLength(text)
	if err != nil {
		return 0, err
	}
	return inst.referenceCompressedLen + condLen, nil
}

func (inst *DictReference) measureWith(enc *zstd.Encoder, text string) (compressedLen uint64, err error) {
	inst.szWriter.Size = 0
	enc.Reset(&inst.szWriter)
	if len(text) > 0 {
		if _, err = enc.Write(unsafeperf.UnsafeStringToBytes(text)); err != nil {
			return 0, eh.Errorf("unable to write to zstd encoder: %w", err)
		}
	}
	if err = enc.Close(); err != nil {
		return 0, eh.Errorf("unable to close zstd encoder: %w", err)
	}
	return inst.szWriter.Size, nil
}

// Close releases both internal zstd encoders.
func (inst *DictReference) Close() error {
	if inst == nil {
		return nil
	}
	var errPlain, errDict error
	if inst.plainEncoder != nil {
		errPlain = inst.plainEncoder.Close()
	}
	if inst.dictEncoder != nil {
		errDict = inst.dictEncoder.Close()
	}
	return errors.Join(errPlain, errDict)
}

// CalculateNormalizedCompressionDistance returns the Cilibrasi-Vitanyi
// Normalized Compression Distance:
//
//	NCD(x, y) = (C(xy) - min(C(x), C(y))) / max(C(x), C(y))
//
// Returns NaN when max(x, y) == 0. Real compressors can violate ideal
// monotonicity slightly due to framing or block boundaries, so values may dip
// marginally below 0 or exceed 1; no silent clamping is applied so callers can
// observe compressor overhead directly.
func CalculateNormalizedCompressionDistance(xy, x, y uint64) float64 {
	denom := max(x, y)
	if denom == 0 {
		return math.NaN()
	}
	return (float64(xy) - float64(min(x, y))) / float64(denom)
}

// CalculateConditionalComplexityOfCompression returns the unnormalized
// conditional compression length C(xy) - C(x) in bytes. Because this value
// scales with the length of y, compare values only across equal-length
// candidates (or use [CalculateCrossEntropyRate] /
// [CalculateRelativeCompression]).
func CalculateConditionalComplexityOfCompression(xy, x uint64) float64 {
	return float64(xy) - float64(x)
}

// CalculateRelativeCompression returns the length-normalized conditional
// compression ratio (C(xy) - C(x)) / C(y), or conditionalBytes / C(y).
// Values near 0 indicate y is almost entirely explained by x; values near 1
// indicate x shares little redundancy with y. Returns NaN when
// candidateCompressedLen == 0.
func CalculateRelativeCompression(conditionalBytes float64, candidateCompressedLen uint64) float64 {
	if candidateCompressedLen == 0 {
		return math.NaN()
	}
	return conditionalBytes / float64(candidateCompressedLen)
}

// CalculateCrossEntropyRate returns the conditional compressed bytes per
// uncompressed byte of the candidate text: conditionalBytes / uncompressedBytes
// (multiply by 8 for bits per byte). Returns NaN when uncompressedBytes == 0.
func CalculateCrossEntropyRate(conditionalBytes float64, uncompressedBytes uint64) float64 {
	if uncompressedBytes == 0 {
		return math.NaN()
	}
	return conditionalBytes / float64(uncompressedBytes)
}
