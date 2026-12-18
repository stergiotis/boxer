package stylometry

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
	"github.com/stergiotis/boxer/public/analytics/similarity/compression"
	"github.com/stergiotis/boxer/public/analytics/stats"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestAnalyzer(t *testing.T, referenceText string) *Analyzer {
	t.Helper()
	conv, err := stats.NewConvergenceDetector(16, 0.05)
	require.NoError(t, err)
	gz := gzip.NewWriter(nil)
	inst, err := NewAnalyzer(referenceText, Options{
		Compressor:          gz,
		ConvergenceDetector: conv,
	})
	require.NoError(t, err)
	return inst
}

func TestAnalyzerValidationAndEmptyInput(t *testing.T) {
	_, err := NewAnalyzer("", Options{Compressor: gzip.NewWriter(nil)})
	require.ErrorIs(t, err, ErrEmptyInput)

	_, err = NewAnalyzer("hello", Options{})
	require.ErrorIs(t, err, ErrInvalidOptions)

	dr, err := compression.NewDictReference("other", zstd.WithEncoderConcurrency(1))
	require.NoError(t, err)
	defer func() { _ = dr.Close() }()
	_, err = NewAnalyzer("hello", Options{DictReference: dr})
	require.ErrorIs(t, err, ErrInvalidOptions)

	an := newTestAnalyzer(t, "hello world from stylometry")
	emptySeq := func(yield func(string) bool) {}
	_, err = an.MeasureNcdInstance(context.Background(), emptySeq)
	require.ErrorIs(t, err, ErrEmptyInput)
	_, err = an.MeasureCrossEntropyInstance(context.Background(), emptySeq)
	require.ErrorIs(t, err, ErrEmptyInput)
	_, err = an.MeasureRelativeCompressionInstance(context.Background(), emptySeq)
	require.ErrorIs(t, err, ErrEmptyInput)
	_, err = an.MeasureNcdProfile(context.Background(), emptySeq)
	require.ErrorIs(t, err, ErrEmptyInput)
	_, err = an.MeasureCccProfile(context.Background(), emptySeq)
	require.ErrorIs(t, err, ErrEmptyInput)
}

type failingCompressor struct {
	failAfter int
	writes    int
}

func (f *failingCompressor) Reset(w io.Writer) {}
func (f *failingCompressor) Write(p []byte) (int, error) {
	f.writes++
	if f.writes > f.failAfter {
		return 0, errors.New("boom")
	}
	return len(p), nil
}
func (f *failingCompressor) Close() error { return nil }

func TestInstancePropagatesCompressorErrorsAndCancellation(t *testing.T) {
	fc := &failingCompressor{failAfter: 1} // succeeds on ref measurement, fails on candidate
	an, err := NewAnalyzer("reference text", Options{Compressor: fc})
	require.NoError(t, err)

	seq := func(yield func(string) bool) {
		yield("candidate text")
	}
	_, err = an.MeasureNcdInstance(context.Background(), seq)
	require.Error(t, err)

	// Cancelled context stops and sets Truncated.
	an2 := newTestAnalyzer(t, strings.Repeat("alpha beta gamma ", 50))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := an2.MeasureNcdInstance(ctx, seq)
	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, res.Truncated)
}

func TestUTF8SafeProfileTruncationAndSeparator(t *testing.T) {
	// Multi-byte UTF-8 runes (3 bytes each) must never be split mid-rune.
	ref := strings.Repeat("日本語", 40)
	an := newTestAnalyzer(t, ref)

	seq := func(yield func(string) bool) {
		for range 10 {
			if !yield("日本語テスト") {
				return
			}
		}
	}
	t1, t2, count, totalLen, err := an.gatherEqualLengthProfile(context.Background(), seq)
	require.NoError(t, err)
	assert.Greater(t, count, int64(0))
	assert.Greater(t, totalLen, uint64(0))
	assert.True(t, utf8.ValidString(t1), "t1 split a UTF-8 rune")
	assert.True(t, utf8.ValidString(t2), "t2 split a UTF-8 rune")
	assert.Contains(t, t2, "\n", "separator should sit between concatenated texts")
}

func TestMeasureNcdInstanceReuse(t *testing.T) {
	ref := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 200)
	a := newTestAnalyzer(t, ref)

	makeTexts := func(base string, n int) iter.Seq[string] {
		return func(yield func(string) bool) {
			for range n {
				if !yield(base) {
					return
				}
			}
		}
	}

	res1, err := a.MeasureNcdInstance(context.Background(), makeTexts(ref, 50))
	require.NoError(t, err)

	different := strings.Repeat("Lorem ipsum dolor sit amet consectetur adipiscing elit. ", 200)
	res2, err := a.MeasureNcdInstance(context.Background(), makeTexts(different, 50))
	require.NoError(t, err)

	assert.GreaterOrEqual(t, res2.Count, int64(3), "second run was cut short")
	assert.Less(t, res1.Mean, 0.3)
	assert.GreaterOrEqual(t, res2.Mean, 0.5)
}

func TestLengthNormalizedInstanceMetrics(t *testing.T) {
	ref := strings.Repeat("distributed consensus and state machine replication in practice. ", 100)
	a := newTestAnalyzer(t, ref)

	sameShort := strings.Repeat("distributed consensus and state machine replication. ", 10)
	sameLong := strings.Repeat("distributed consensus and state machine replication. ", 40)
	diff := strings.Repeat("banana helicopter 987654321 xylophone accordion!! ", 20)

	seqOf := func(s string) iter.Seq[string] {
		return func(yield func(string) bool) {
			for range 5 {
				if !yield(s) {
					return
				}
			}
		}
	}

	ceSameShort, err := a.MeasureCrossEntropyInstance(context.Background(), seqOf(sameShort))
	require.NoError(t, err)
	ceSameLong, err := a.MeasureCrossEntropyInstance(context.Background(), seqOf(sameLong))
	require.NoError(t, err)
	ceDiff, err := a.MeasureCrossEntropyInstance(context.Background(), seqOf(diff))
	require.NoError(t, err)

	assert.Less(t, ceSameShort.Mean, ceDiff.Mean)
	assert.Less(t, ceSameLong.Mean, ceDiff.Mean)

	rcSame, err := a.MeasureRelativeCompressionInstance(context.Background(), seqOf(sameLong))
	require.NoError(t, err)
	rcDiff, err := a.MeasureRelativeCompressionInstance(context.Background(), seqOf(diff))
	require.NoError(t, err)
	assert.Less(t, rcSame.Mean, rcDiff.Mean)
}

type syntheticAuthor struct {
	name    string
	phrases []string
	rng     *rand.Rand
}

func newSyntheticAuthor(name string, seed int64, phrases []string) *syntheticAuthor {
	return &syntheticAuthor{name: name, phrases: phrases, rng: rand.New(rand.NewSource(seed))}
}

func (inst *syntheticAuthor) generateComments(count int) []string {
	out := make([]string, count)
	for i := range out {
		var sb strings.Builder
		n := 3 + inst.rng.Intn(4)
		for range n {
			sb.WriteString(inst.phrases[inst.rng.Intn(len(inst.phrases))])
			sb.WriteString(" ")
		}
		out[i] = sb.String()
	}
	return out
}

func TestEndToEndNcdWithSyntheticAuthors(t *testing.T) {
	target := newSyntheticAuthor("alice", 1, []string{
		"I think the key insight here is",
		"what really matters is the underlying architecture",
		"from my experience in distributed systems",
		"the trade-off between consistency and availability",
		"this reminds me of the CAP theorem",
		"in practice you want to optimize for latency",
		"the fundamental problem is state management",
		"if you look at the research literature",
	})
	similar := newSyntheticAuthor("bob", 2, []string{
		"I believe the core challenge is",
		"what really matters is the system design",
		"from my experience in backend systems",
		"the trade-off between throughput and latency",
		"this is related to distributed consensus",
		"in practice you want to minimize overhead",
		"the fundamental issue is data consistency",
		"if you examine the published research",
	})
	different := newSyntheticAuthor("charlie", 3, []string{
		"lol this is hilarious!!",
		"omg I can't even",
		"does anyone know a good pizza place",
		"just got back from vacation it was amazing",
		"my cat did the funniest thing today",
		"who else is watching the game tonight???",
		"honestly I have no idea what's going on",
		"bruh that's wild haha",
	})

	var refBuf strings.Builder
	for _, c := range target.generateComments(200) {
		refBuf.WriteString(c)
	}
	a := newTestAnalyzer(t, refBuf.String())

	measureAuthor := func(author *syntheticAuthor) InstanceResult {
		comments := author.generateComments(100)
		texts := func(yield func(string) bool) {
			for _, c := range comments {
				if !yield(c) {
					return
				}
			}
		}
		res, err := a.MeasureNcdInstance(context.Background(), texts)
		require.NoError(t, err)
		return res
	}

	resSelf := measureAuthor(target)
	resSimilar := measureAuthor(similar)
	resDifferent := measureAuthor(different)

	assert.GreaterOrEqual(t, resSelf.Count, int64(5))
	assert.GreaterOrEqual(t, resSimilar.Count, int64(5))
	assert.GreaterOrEqual(t, resDifferent.Count, int64(5))
	assert.Less(t, resSelf.Mean, resDifferent.Mean)
	assert.Less(t, resSimilar.Mean, resDifferent.Mean)
}

func TestEndToEndNcdProfile(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	generate := func(phrases []string, n int) string {
		var sb strings.Builder
		for range n {
			sb.WriteString(phrases[rng.Intn(len(phrases))])
			sb.WriteString(". ")
		}
		return sb.String()
	}

	refPhrases := []string{"functional programming enables compositional reasoning", "immutable data structures prevent whole classes of bugs", "type systems are a form of lightweight formal verification", "algebraic data types model domain concepts precisely"}
	diffPhrases := []string{"just ship it and iterate", "move fast and break things", "premature optimization is the root of all evil", "good enough is perfect"}

	a := newTestAnalyzer(t, generate(refPhrases, 500))

	makeIter := func(text string, chunkSize int) iter.Seq[string] {
		return func(yield func(string) bool) {
			for i := 0; i < len(text); i += chunkSize {
				end := min(i+chunkSize, len(text))
				if !yield(text[i:end]) {
					return
				}
			}
		}
	}

	resSame, err := a.MeasureNcdProfile(context.Background(), makeIter(generate(refPhrases, 500), 200))
	require.NoError(t, err)
	resDiff, err := a.MeasureNcdProfile(context.Background(), makeIter(generate(diffPhrases, 500), 200))
	require.NoError(t, err)

	assert.Less(t, resSame.Value, resDiff.Value)
	assert.Less(t, resSame.CrossEntropyRate, resDiff.CrossEntropyRate)
	assert.Less(t, resSame.RelativeCompression, resDiff.RelativeCompression)
}

func TestConvergenceDetectorResetBetweenAuthors(t *testing.T) {
	refText := strings.Repeat("I think the key insight here is the underlying architecture. ", 200)
	a := newTestAnalyzer(t, refText)

	rng := rand.New(rand.NewSource(99))
	for i := range 5 {
		phrases := make([]string, 8)
		for j := range phrases {
			phrases[j] = fmt.Sprintf("author%d-phrase%d-%d", i, j, rng.Int())
		}
		comments := make([]string, 50)
		for k := range comments {
			var sb strings.Builder
			for range 5 {
				sb.WriteString(phrases[rng.Intn(len(phrases))])
				sb.WriteString(" ")
			}
			comments[k] = sb.String()
		}
		texts := func(yield func(string) bool) {
			for _, c := range comments {
				if !yield(c) {
					return
				}
			}
		}
		res, err := a.MeasureNcdInstance(context.Background(), texts)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, res.Count, int64(16), "author %d stopped early without reset", i)
	}
}
