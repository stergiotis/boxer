package audiotrack

import (
	"context"
	"io"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stergiotis/boxer/public/science/audio/peaks"
	"github.com/stergiotis/boxer/public/science/audio/sink"
)

// countingSource counts the closes and reads it forwards, so a test can
// assert the ownership rule of [Open]. A nil inner source with a zero
// format is the invalid source that reaches the pre-build error path.
type countingSource struct {
	inner  pcm.SourceI
	format pcm.Format
	frames int64
	closes atomic.Int64
	reads  atomic.Int64
}

var _ pcm.SourceI = (*countingSource)(nil)

func newCountingSource(inner pcm.SourceI) (inst *countingSource) {
	return &countingSource{inner: inner, format: inner.Format(), frames: inner.Frames()}
}

func (inst *countingSource) Format() (format pcm.Format) { return inst.format }
func (inst *countingSource) Frames() (frames int64)      { return inst.frames }

func (inst *countingSource) ReadFramesAt(ctx context.Context, frameOffset int64, dst []float32) (n int, err error) {
	inst.reads.Add(1)
	if inst.inner == nil {
		return 0, io.EOF
	}
	return inst.inner.ReadFramesAt(ctx, frameOffset, dst)
}

func (inst *countingSource) Close() (err error) {
	inst.closes.Add(1)
	if inst.inner == nil {
		return nil
	}
	return inst.inner.Close()
}

// testSignal is a two-channel signal with a gated tone on the left and a
// sweep on the right — enough structure that the pyramid's bins differ and a
// window comparison is not comparing silence.
func testSignal(format pcm.Format, frames int64) (fn pcm.SampleFunc) {
	return pcm.PerChannel(
		pcm.Gate(pcm.Sine(format, 440, 0.9), 4800, 2400),
		pcm.Chirp(format, frames, 50, 8000, 0.7),
	)
}

func newTestSource(t *testing.T, format pcm.Format, frames int64) (src *pcm.SynthSource) {
	t.Helper()
	src, err := pcm.NewSynthSource(format, frames, testSignal(format, frames))
	require.NoError(t, err)
	return src
}

func TestOpenBuildsACompleteTrack(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	const seconds = 3
	frames := int64(seconds) * int64(format.SampleRate)

	type step struct {
		built int64
		total int64
	}
	var progress []step
	tr, err := Open(context.Background(), newTestSource(t, format, frames), Options{
		ChunkFrames: 4096,
		Progress: func(builtFrames int64, totalFrames int64) {
			progress = append(progress, step{built: builtFrames, total: totalFrames})
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })

	require.Equal(t, format, tr.Format())
	require.Equal(t, frames, tr.Frames())
	require.Equal(t, seconds*time.Second, tr.Duration())

	tb := tr.TimeBase()
	require.Equal(t, format, tb.Format)
	require.False(t, tb.IsAbsolute())
	require.Equal(t, tr.Duration(), tb.FrameToDuration(frames))
	_, ok := tb.FrameToTime(0)
	require.False(t, ok)

	p := tr.Peaks()
	require.NotNil(t, p)
	require.True(t, p.IsComplete())
	require.Equal(t, frames, p.Built())
	require.Equal(t, frames, p.Frames())
	require.Equal(t, peaks.DefaultBaseBin(), p.BaseBin())
	require.Positive(t, p.GlobalPeak())

	s := tr.Sink()
	require.NotNil(t, s)
	null, ok := s.(*sink.Null)
	require.True(t, ok, "a track with no NewSink gets a Null")
	require.Equal(t, frames, null.Frames())
	require.Equal(t, format, null.Format())
	require.Equal(t, sink.StateStopped, null.State())

	require.NotEmpty(t, progress)
	for i, got := range progress {
		require.Equal(t, frames, got.total, "step %d reports the recording's length", i)
		if i > 0 {
			require.GreaterOrEqual(t, got.built, progress[i-1].built, "the built prefix must not shrink")
		}
		require.LessOrEqual(t, got.built, frames)
	}
	require.Equal(t, frames, progress[len(progress)-1].built, "the last report is the whole recording")
}

func TestOpenRespectsTheBaseBinAndTheEpoch(t *testing.T) {
	format := pcm.Format{SampleRate: 8000, Channels: 1}
	const frames int64 = 4000
	epoch := time.Date(2026, time.August, 28, 9, 30, 0, 0, time.UTC)

	tr, err := Open(context.Background(), newTestSource(t, format, frames), Options{
		BaseBin: 64,
		Epoch:   epoch,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })

	require.Equal(t, int32(64), tr.Peaks().BaseBin())
	tb := tr.TimeBase()
	require.True(t, tb.IsAbsolute())
	at, ok := tb.FrameToTime(0)
	require.True(t, ok)
	require.True(t, at.Equal(epoch))
	at, ok = tb.FrameToTime(frames)
	require.True(t, ok)
	require.True(t, at.Equal(epoch.Add(tr.Duration())))
}

func TestOpenAnEmptyRecording(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	tr, err := Open(context.Background(), newTestSource(t, format, 0), Options{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })

	require.Equal(t, int64(0), tr.Frames())
	require.Equal(t, time.Duration(0), tr.Duration())
	require.True(t, tr.Peaks().IsComplete())

	n, err := tr.ReadWindow(context.Background(), 0, make([]float32, 64))
	require.NoError(t, err)
	require.Zero(t, n)
}

// TestOpenClosesTheSourceOnEveryErrorPath is the ownership rule: whatever
// fails, the source Open was handed is closed before it returns, so a caller
// never has to guess.
func TestOpenClosesTheSourceOnEveryErrorPath(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	const frames int64 = 96_000

	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		src := newCountingSource(newTestSource(t, format, frames))
		tr, err := Open(ctx, src, Options{})
		require.Error(t, err)
		require.Nil(t, tr)
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, int64(1), src.closes.Load())
	})

	t.Run("invalid format", func(t *testing.T) {
		src := &countingSource{}
		tr, err := Open(context.Background(), src, Options{})
		require.Error(t, err)
		require.Nil(t, tr)
		require.Zero(t, src.reads.Load(), "an invalid format is rejected before the build reads")
		require.Equal(t, int64(1), src.closes.Load())
	})

	t.Run("rejected base bin", func(t *testing.T) {
		src := newCountingSource(newTestSource(t, format, frames))
		tr, err := Open(context.Background(), src, Options{BaseBin: 100})
		require.Error(t, err)
		require.Nil(t, tr)
		require.Equal(t, int64(1), src.closes.Load())
	})

	t.Run("sink constructor returns nothing", func(t *testing.T) {
		src := newCountingSource(newTestSource(t, format, 4096))
		tr, err := Open(context.Background(), src, Options{
			NewSink: func(_ pcm.SourceI) sink.SinkI { return nil },
		})
		require.Error(t, err)
		require.Nil(t, tr)
		require.Equal(t, int64(1), src.closes.Load())
	})

	t.Run("nil source", func(t *testing.T) {
		tr, err := Open(context.Background(), nil, Options{})
		require.Error(t, err)
		require.Nil(t, tr)
	})
}

// TestNewSinkIsHandedTheLockedAdapter is what makes the M3 sink's callback
// goroutine safe without locking of its own.
func TestNewSinkIsHandedTheLockedAdapter(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	const frames int64 = 4096
	var handed pcm.SourceI
	tr, err := Open(context.Background(), newTestSource(t, format, frames), Options{
		NewSink: func(src pcm.SourceI) sink.SinkI {
			handed = src
			return sink.NewNull(src, sink.NewManualClock(time.Unix(0, 0)))
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })
	require.IsType(t, (*lockedSource)(nil), handed)
	require.Equal(t, frames, handed.Frames())
}

func TestReadWindowMatchesADirectRead(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	const frames int64 = 60_000
	ch := int(format.Channels)
	ctx := context.Background()

	tr, err := Open(ctx, newTestSource(t, format, frames), Options{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })
	reference := newTestSource(t, format, frames)

	for _, tc := range []struct {
		from  int64
		count int
	}{
		{from: 0, count: 1},
		{from: 0, count: 4096},
		{from: 1, count: 333},
		{from: 12_345, count: 1024},
		{from: frames - 4096, count: 4096},
	} {
		got := make([]float32, tc.count*ch)
		n, err := tr.ReadWindow(ctx, tc.from, got)
		require.NoError(t, err)
		require.Equal(t, tc.count, n, "window of %d frames from %d", tc.count, tc.from)

		want := make([]float32, tc.count*ch)
		rn, err := reference.ReadFramesAt(ctx, tc.from, want)
		require.NoError(t, err)
		require.Equal(t, tc.count, rn)
		require.Equal(t, want, got, "window from %d", tc.from)
	}
}

func TestReadWindowClampsAtTheEnd(t *testing.T) {
	format := pcm.Format{SampleRate: 8000, Channels: 3}
	const frames int64 = 1000
	ch := int(format.Channels)
	ctx := context.Background()

	tr, err := Open(ctx, newTestSource(t, format, frames), Options{BaseBin: 16})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })
	reference := newTestSource(t, format, frames)

	// A window straddling the end reads the frames that exist, and the
	// remainder of dst is untouched.
	dst := make([]float32, 100*ch)
	n, err := tr.ReadWindow(ctx, frames-10, dst)
	require.NoError(t, err)
	require.Equal(t, 10, n)
	want := make([]float32, 10*ch)
	_, err = reference.ReadFramesAt(ctx, frames-10, want)
	require.NoError(t, err)
	require.Equal(t, want, dst[:10*ch])
	require.Equal(t, make([]float32, 90*ch), dst[10*ch:])

	// At and past the end there is nothing to read, and that is not an
	// error: a view is clamped, not refused.
	for _, from := range []int64{frames, frames + 1, frames + 10_000} {
		n, err = tr.ReadWindow(ctx, from, dst)
		require.NoError(t, err, "window from %d", from)
		require.Zero(t, n, "window from %d", from)
	}

	// A dst that cannot hold a whole frame reads nothing.
	n, err = tr.ReadWindow(ctx, 0, dst[:ch-1])
	require.NoError(t, err)
	require.Zero(t, n)

	// A negative start is an error rather than a silently shifted window.
	n, err = tr.ReadWindow(ctx, -1, dst)
	require.Error(t, err)
	require.Zero(t, n)
}

// TestReadWindowConcurrentWhilePlaying is the M3 shape brought forward: four
// frame-thread-style readers and a transport being polled, all over one
// source, under the race detector.
func TestReadWindowConcurrentWhilePlaying(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	const frames int64 = 80_000
	ch := int(format.Channels)
	clock := sink.NewManualClock(time.Unix(0, 0))

	raw := newScratchSource(format, frames)
	tr, err := Open(context.Background(), raw, Options{
		BaseBin: 64,
		NewSink: func(src pcm.SourceI) sink.SinkI { return sink.NewNull(src, clock) },
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })

	tr.Sink().Play()
	require.Equal(t, sink.StatePlaying, tr.Sink().State())

	const readers = 4
	const readsPerGoroutine = 150
	var wg sync.WaitGroup
	for g := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(0xbeef, uint64(g)))
			dst := make([]float32, 256*ch)
			for range readsPerGoroutine {
				from := r.Int64N(frames)
				want := 1 + r.IntN(256)
				n, err := tr.ReadWindow(context.Background(), from, dst[:want*ch])
				if !assert.NoError(t, err) {
					return
				}
				if !assert.Positive(t, n) {
					return
				}
				for i := range n * ch {
					if !assert.Equal(t, scratchSample(from*int64(ch)+int64(i)), dst[i], "sample %d of a window from %d", i, from) {
						return
					}
				}
				// The transport is polled from the same goroutines the
				// widget would poll it from.
				pos := tr.Sink().Position()
				assert.GreaterOrEqual(t, pos, int64(0))
				assert.LessOrEqual(t, pos, frames)
			}
		}()
	}
	// The clock runs while the reads do, so the transport is settling
	// concurrently with them.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 200 {
			clock.Advance(time.Millisecond)
		}
	}()
	wg.Wait()
}

func TestCloseClosesBothAndIsIdempotent(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	src := newCountingSource(newTestSource(t, format, 8192))
	tr, err := Open(context.Background(), src, Options{BaseBin: 16})
	require.NoError(t, err)

	require.NoError(t, tr.Close())
	require.NoError(t, tr.Close())
	require.Equal(t, int64(1), src.closes.Load(), "the source is closed once")

	// The transport went with it.
	require.Error(t, tr.Sink().SeekFrame(0))

	n, err := tr.ReadWindow(context.Background(), 0, make([]float32, 64))
	require.Error(t, err)
	require.Zero(t, n)

	// The pyramid outlives the source it was built from; it holds no
	// reference to it.
	require.True(t, tr.Peaks().IsComplete())
}

// slowCloseSink blocks inside Close until release is closed so tests can check
// that Track.Sink() is never blocked behind old.Close().
type slowCloseSink struct {
	sink.SinkI
	closing chan struct{}
	release chan struct{}
	closes  atomic.Int64
}

func (inst *slowCloseSink) Close() error {
	inst.closes.Add(1)
	if inst.closing != nil {
		select {
		case <-inst.closing:
		default:
			close(inst.closing)
		}
	}
	if inst.release != nil {
		<-inst.release
	}
	return inst.SinkI.Close()
}

func TestReplaceSinkDoesNotBlockSinkAndHandlesConcurrentClose(t *testing.T) {
	format := pcm.Format{SampleRate: 48000, Channels: 2}
	const frames int64 = 48_000
	clock := sink.NewManualClock(time.Unix(0, 0))

	oldClosing := make(chan struct{})
	oldRelease := make(chan struct{})
	var initial *slowCloseSink
	tr, err := Open(context.Background(), newTestSource(t, format, frames), Options{
		BaseBin: 64,
		NewSink: func(src pcm.SourceI) sink.SinkI {
			initial = &slowCloseSink{
				SinkI:   sink.NewNull(src, clock),
				closing: oldClosing,
				release: oldRelease,
			}
			return initial
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tr.Close()) })

	require.NoError(t, tr.Sink().SeekFrame(1234))
	require.NoError(t, tr.Sink().SetRate(1.5))
	require.NoError(t, tr.Sink().SetVolume(0.4))
	tr.Sink().Play()

	// Block inside newSink and verify Track.Sink() returns immediately without blocking.
	newEntered := make(chan struct{})
	newRelease := make(chan struct{})
	replaceDone := make(chan error, 1)
	go func() {
		replaceDone <- tr.ReplaceSink(func(src pcm.SourceI) (sink.SinkI, error) {
			close(newEntered)
			<-newRelease
			return sink.NewNull(src, clock), nil
		})
	}()
	<-newEntered

	sinkCh := make(chan sink.SinkI, 1)
	go func() { sinkCh <- tr.Sink() }()
	select {
	case got := <-sinkCh:
		require.Equal(t, initial, got)
	case <-time.After(250 * time.Millisecond):
		t.Fatal("Track.Sink() blocked while newSink was running")
	}

	// Let newSink finish; ReplaceSink now blocks in old.Close(), and Track.Sink()
	// must already return the replacement without waiting for old.Close().
	close(newRelease)
	<-oldClosing
	go func() { sinkCh <- tr.Sink() }()
	select {
	case got := <-sinkCh:
		require.NotEqual(t, initial, got)
		require.Equal(t, sink.StateStopped, got.State(), "replacement sink starts stopped")
		require.Equal(t, int64(1234), got.Position())
		require.Equal(t, 1.5, got.Rate())
		require.Equal(t, 0.4, got.Volume())
	case <-time.After(250 * time.Millisecond):
		t.Fatal("Track.Sink() blocked while old.Close() was running")
	}

	close(oldRelease)
	require.NoError(t, <-replaceDone)
	require.Equal(t, int64(1), initial.closes.Load())

	// Concurrent Track.Close() during a slow ReplaceSink must close the leaked
	// replacement sink and return an error.
	tr2, err := Open(context.Background(), newTestSource(t, format, frames), Options{BaseBin: 64})
	require.NoError(t, err)
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	var leaked *slowCloseSink
	replace2Done := make(chan error, 1)
	go func() {
		replace2Done <- tr2.ReplaceSink(func(src pcm.SourceI) (sink.SinkI, error) {
			close(entered2)
			<-release2
			leaked = &slowCloseSink{SinkI: sink.NewNull(src, clock)}
			return leaked, nil
		})
	}()
	<-entered2
	require.NoError(t, tr2.Close())
	close(release2)
	require.Error(t, <-replace2Done)
	require.Equal(t, int64(1), leaked.closes.Load(), "replacement opened after Close must be closed")
}
