package compression

import (
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var corpus string

func TestMain(m *testing.M) {
	corpus = generateCorpus(1_100_000)
	os.Exit(m.Run())
}

func generateCorpus(minSize int) (text string) {
	phrases := []string{
		"The architecture of modern distributed systems demands careful consideration of trade-offs between consistency and availability.",
		"In practice, most engineering teams optimize for latency at the expense of strict serializability.",
		"Functional programming enables compositional reasoning about complex state transformations.",
		"Immutable data structures prevent whole classes of concurrency bugs in shared-memory environments.",
		"Type systems serve as a form of lightweight formal verification for everyday software engineering.",
		"The CAP theorem places fundamental limits on the guarantees a distributed database can provide.",
		"Event sourcing captures every state change as an immutable sequence of domain events.",
		"Consensus protocols like Raft and Paxos form the backbone of replicated state machines.",
		"Garbage collection trades deterministic latency for programmer productivity and memory safety.",
		"Property-based testing explores the input space far more thoroughly than hand-written examples.",
		"Microservices introduce operational complexity that monoliths avoid but struggle to scale past.",
		"Content-addressable storage enables efficient deduplication and integrity verification.",
		"The normalized compression distance approximates Kolmogorov complexity for practical similarity measurement.",
		"Stylometric analysis leverages statistical patterns in text to attribute authorship with high confidence.",
		"Compression algorithms exploit redundancy in data, making them natural proxies for information content.",
		"Language models capture distributional semantics but lack the causal reasoning of symbolic systems.",
		"Cache coherence protocols ensure that multiple processors observe a consistent view of shared memory.",
		"Write-ahead logging guarantees durability without requiring synchronous writes to the main data file.",
		"Bloom filters provide space-efficient probabilistic set membership queries with controllable false-positive rates.",
		"Lock-free data structures avoid the overhead of mutual exclusion at the cost of algorithmic complexity.",
	}
	rng := rand.New(rand.NewSource(12345))
	var sb strings.Builder
	sb.Grow(minSize + 256)
	for sb.Len() < minSize {
		sb.WriteString(phrases[rng.Intn(len(phrases))])
		sb.WriteString(" ")
		if rng.Intn(8) == 0 {
			sb.WriteString("\n\n")
		}
	}
	text = sb.String()
	return
}

func newGzipMeasurer(t testing.TB) *Measurer {
	t.Helper()
	m, err := NewMeasurer(gzip.NewWriter(nil))
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func newZstdMeasurer(t testing.TB) *Measurer {
	t.Helper()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	require.NoError(t, err)
	m, err := NewMeasurer(enc)
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

type nonResettableCompressor struct{}

func (nonResettableCompressor) Write(p []byte) (int, error) { return len(p), nil }
func (nonResettableCompressor) Close() error                { return nil }

var _ CompressorI = nonResettableCompressor{}

func TestMeasurerValidation(t *testing.T) {
	_, err := NewMeasurer(nil)
	require.ErrorIs(t, err, ErrNilCompressor)

	_, err = NewMeasurer(nonResettableCompressor{})
	require.ErrorIs(t, err, ErrNotResettable)

	err = ResetCompressor(nil, io.Discard)
	require.ErrorIs(t, err, ErrNilCompressor)
}

func TestNcdIdenticalTexts(t *testing.T) {
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 100)
	m := newGzipMeasurer(t)

	x, err := m.MeasureLength(text)
	require.NoError(t, err)
	xy, err := m.MeasureLength(text, text)
	require.NoError(t, err)

	ncd := CalculateNormalizedCompressionDistance(xy, x, x)
	assert.GreaterOrEqual(t, ncd, 0.0)
	assert.Less(t, ncd, 0.3)
}

func TestNcdDifferentTexts(t *testing.T) {
	text1 := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 100)
	text2 := strings.Repeat("Lorem ipsum dolor sit amet consectetur adipiscing elit. ", 100)

	m := newGzipMeasurer(t)

	x, err := m.MeasureLength(text1)
	require.NoError(t, err)
	y, err := m.MeasureLength(text2)
	require.NoError(t, err)
	xy, err := m.MeasureLength(text1, text2)
	require.NoError(t, err)

	ncd := CalculateNormalizedCompressionDistance(xy, x, y)
	assert.GreaterOrEqual(t, ncd, 0.5)
}

func TestNcdOrdering(t *testing.T) {
	ref := strings.Repeat("I think this is an interesting approach to the problem. ", 100)
	similar := strings.Repeat("I believe this is a fascinating method for solving issues. ", 100)
	different := strings.Repeat("01onal 9xf2 zzq17 ab8 kk plm!! 42 @# $% ^& *() += {}[] ", 100)

	m := newGzipMeasurer(t)
	x, err := m.MeasureLength(ref)
	require.NoError(t, err)

	xy12, err := m.MeasureLength(ref, similar)
	require.NoError(t, err)
	y2, err := m.MeasureLength(similar)
	require.NoError(t, err)
	ncd12 := CalculateNormalizedCompressionDistance(xy12, x, y2)

	xy13, err := m.MeasureLength(ref, different)
	require.NoError(t, err)
	y3, err := m.MeasureLength(different)
	require.NoError(t, err)
	ncd13 := CalculateNormalizedCompressionDistance(xy13, x, y3)

	assert.Less(t, ncd12, ncd13)
}

func TestMetricEdgeCases(t *testing.T) {
	// Zero denominator returns NaN (not +Inf or panic).
	assert.True(t, math.IsNaN(CalculateNormalizedCompressionDistance(0, 0, 0)))
	assert.True(t, math.IsNaN(CalculateRelativeCompression(10, 0)))
	assert.True(t, math.IsNaN(CalculateCrossEntropyRate(10, 0)))

	// Uint64 underflow safety when xy < min(x, y).
	ncd := CalculateNormalizedCompressionDistance(100, 102, 105)
	assert.LessOrEqual(t, ncd, 1.0)
	assert.InDelta(t, -2.0/105.0, ncd, 1e-12)

	assert.InDelta(t, 0.5, CalculateRelativeCompression(50, 100), 1e-12)
	assert.InDelta(t, 0.25, CalculateCrossEntropyRate(25, 100), 1e-12)
}

func TestNcdStabilityAcrossCompressors(t *testing.T) {
	refText := strings.Repeat("the architecture of modern systems requires careful consideration of trade-offs between consistency availability and partition tolerance. ", 50)
	levels := []int{gzip.BestSpeed, gzip.DefaultCompression, gzip.BestCompression}
	sameText := strings.Repeat("the design of contemporary systems demands thoughtful evaluation of trade-offs between reliability performance and fault tolerance. ", 50)
	diffText := strings.Repeat("!! 42 xyz @#$ pqr 999 banana orange!! helicopter zoom vroom 17!! ", 50)

	for _, level := range levels {
		t.Run(fmt.Sprintf("level=%d", level), func(t *testing.T) {
			gz, err := gzip.NewWriterLevel(nil, level)
			require.NoError(t, err)
			m, err := NewMeasurer(gz)
			require.NoError(t, err)
			defer func() { _ = m.Close() }()

			x, err := m.MeasureLength(refText)
			require.NoError(t, err)
			xySame, err := m.MeasureLength(refText, sameText)
			require.NoError(t, err)
			ySame, err := m.MeasureLength(sameText)
			require.NoError(t, err)
			ncdSame := CalculateNormalizedCompressionDistance(xySame, x, ySame)

			xyDiff, err := m.MeasureLength(refText, diffText)
			require.NoError(t, err)
			yDiff, err := m.MeasureLength(diffText)
			require.NoError(t, err)
			ncdDiff := CalculateNormalizedCompressionDistance(xyDiff, x, yDiff)

			assert.Less(t, ncdSame, ncdDiff)
		})
	}
}

func TestDictReferenceMatchesOptionsAndOrdering(t *testing.T) {
	ref := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 100)
	similar := strings.Repeat("The quick brown fox leaps over the sleepy dog. ", 100)
	different := strings.Repeat("Lorem ipsum dolor sit amet consectetur adipiscing elit. ", 100)

	opts := []zstd.EOption{
		zstd.WithEncoderLevel(zstd.SpeedDefault),
		zstd.WithEncoderConcurrency(1),
		zstd.WithLowerEncoderMem(true),
	}
	dictRef, err := NewDictReference(ref, opts...)
	require.NoError(t, err)
	defer func() { _ = dictRef.Close() }()

	assert.Equal(t, ref, dictRef.ReferenceText())
	assert.Greater(t, dictRef.ReferenceCompressedLen(), uint64(0))

	// Plain measurement in DictReference matches a standalone Measurer with identical options.
	enc, err := zstd.NewWriter(nil, opts...)
	require.NoError(t, err)
	m, err := NewMeasurer(enc)
	require.NoError(t, err)
	defer func() { _ = m.Close() }()

	exactRefLen, err := m.MeasureLength(ref)
	require.NoError(t, err)
	assert.Equal(t, exactRefLen, dictRef.ReferenceCompressedLen())

	exactSimLen, err := m.MeasureLength(similar)
	require.NoError(t, err)
	dictSimPlainLen, err := dictRef.MeasureCandidateLength(similar)
	require.NoError(t, err)
	assert.Equal(t, exactSimLen, dictSimPlainLen)

	condSim, err := dictRef.MeasureConditionalLength(similar)
	require.NoError(t, err)
	condDiff, err := dictRef.MeasureConditionalLength(different)
	require.NoError(t, err)
	assert.Less(t, condSim, condDiff)

	jointSim, err := dictRef.MeasureJointLength(similar)
	require.NoError(t, err)
	assert.Equal(t, dictRef.ReferenceCompressedLen()+condSim, jointSim)
}

var benchSizes = []struct {
	name string
	size int
}{
	{"200B", 200},
	{"1KB", 1_000},
	{"10KB", 10_000},
	{"100KB", 100_000},
	{"1MB", 1_000_000},
}

func benchSlices(b *testing.B, size int) (ref, cmp string) {
	b.Helper()
	need := 2 * size
	src := corpus
	for len(src) < need {
		src += corpus
	}
	ref = src[:size]
	cmp = src[size : 2*size]
	return
}

func BenchmarkMeasureLength(b *testing.B) {
	b.Run("gzip", func(b *testing.B) {
		for _, sz := range benchSizes {
			b.Run(sz.name, func(b *testing.B) {
				ref, cmp := benchSlices(b, sz.size)
				m := newGzipMeasurer(b)
				b.SetBytes(int64(len(ref) + len(cmp)))
				b.ResetTimer()
				for range b.N {
					if _, err := m.MeasureLength(ref, cmp); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	})
	b.Run("zstd", func(b *testing.B) {
		for _, sz := range benchSizes {
			b.Run(sz.name, func(b *testing.B) {
				ref, cmp := benchSlices(b, sz.size)
				m := newZstdMeasurer(b)
				b.SetBytes(int64(len(ref) + len(cmp)))
				b.ResetTimer()
				for range b.N {
					if _, err := m.MeasureLength(ref, cmp); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	})
	b.Run("zstd-dict", func(b *testing.B) {
		for _, sz := range benchSizes {
			b.Run(sz.name, func(b *testing.B) {
				ref, cmp := benchSlices(b, sz.size)
				dr, err := NewDictReference(ref, zstd.WithEncoderConcurrency(1))
				require.NoError(b, err)
				defer func() { _ = dr.Close() }()
				b.SetBytes(int64(len(cmp)))
				b.ResetTimer()
				for range b.N {
					if _, err := dr.MeasureJointLength(cmp); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	})
}
