package pulsesink

import (
	"testing"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stergiotis/boxer/public/science/audio/sink"
	"github.com/stergiotis/boxer/public/science/audio/sink/playout"
)

// What the callback reads — continuity across a rate change, strictly
// forward reads — is the engine's and is tested in package playout. What is
// tested here is the callback's own contract toward the stream.

// The callback never ends the stream while the sink is open: it waits while
// the sink is not playing, and after the start it first delivers the frames
// the server needs before it plays, silence where there is nothing else.
func TestReadWaitsWhileNotPlayingAndPrimesWithSilence(t *testing.T) {
	format := pcm.Format{SampleRate: 1000, Channels: 2}
	src, err := pcm.NewSynthSource(format, 50, pcm.Sine(format, 100, 0.8))
	require.NoError(t, err)
	eng, err := playout.New(src, playout.Options{})
	require.NoError(t, err)
	// A sink with no stream: Play starts nothing, the callback is called by
	// hand.
	inst := &Sink{eng: eng, channels: int(format.Channels)}

	type result struct {
		n   int
		err error
	}
	read := func(frames int) (out []float32, done chan result) {
		out = make([]float32, frames*2)
		for i := range out {
			out[i] = 9
		}
		done = make(chan result, 1)
		go func() {
			n, err := inst.read(out)
			done <- result{n, err}
		}()
		return
	}
	waits := func(done chan result) {
		t.Helper()
		select {
		case r := <-done:
			t.Fatalf("the callback returned %d samples while the sink was not playing", r.n)
		case <-time.After(50 * time.Millisecond):
		}
	}
	returns := func(done chan result) (r result) {
		t.Helper()
		select {
		case r = <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the callback did not return")
		}
		return
	}

	// Stopped: the callback waits, and Play releases it.
	_, done := read(20)
	waits(done)
	inst.Play()
	r := returns(done)
	require.NoError(t, r.err)
	require.Equal(t, 40, r.n)

	// Across the end of the source: what is left, then a wait, not the end
	// of the stream.
	out, done := read(40)
	r = returns(done)
	require.Equal(t, 60, r.n, "the 30 frames left")
	require.NotEqual(t, float32(9), out[0])
	_, done = read(20)
	waits(done)
	require.True(t, inst.Ended())
	require.Equal(t, sink.StateStopped, inst.State())

	// Play at the end starts over.
	inst.Play()
	r = returns(done)
	require.Equal(t, 40, r.n)
	require.False(t, inst.Ended())

	// Paused with frames owed to the server: silence, then a wait.
	inst.Pause()
	inst.eng.Lock()
	inst.primeLeft = 25
	inst.eng.Unlock()
	out, done = read(20)
	r = returns(done)
	require.Equal(t, 40, r.n)
	require.Equal(t, float32(0), out[0])
	require.Equal(t, float32(0), out[39])
	_, done = read(20)
	r = returns(done)
	require.Equal(t, 10, r.n, "the five frames still owed")
	_, done = read(20)
	waits(done)

	// Closing releases the callback and ends the stream.
	require.NoError(t, inst.Close())
	r = returns(done)
	require.Equal(t, 0, r.n)
	require.ErrorIs(t, r.err, pulse.EndOfData)
}

// With a non-zero server buffer, reaching EOF of the source must drain
// bufFrames of trailing silence before EndLocked flips StateStopped/Ended.
func TestReadDrainsBufferedAudioBeforeEnding(t *testing.T) {
	format := pcm.Format{SampleRate: 1000, Channels: 2}
	src, err := pcm.NewSynthSource(format, 50, pcm.Sine(format, 100, 0.8))
	require.NoError(t, err)
	eng, err := playout.New(src, playout.Options{})
	require.NoError(t, err)
	inst := &Sink{eng: eng, channels: int(format.Channels), bufFrames: 40}
	eng.Lock()
	eng.SetLagLocked(inst.bufFrames)
	eng.Unlock()
	inst.Play()

	out := make([]float32, 60*2)
	n, err := inst.read(out)
	require.NoError(t, err)
	require.Equal(t, 100, n, "all 50 source frames delivered")
	require.False(t, inst.Ended())
	require.Equal(t, sink.StatePlaying, inst.State())

	// Next read sees EOF on the source, so it drains 40 frames of silence while
	// keeping playback alive so the server plays out its buffered tail.
	for i := range out {
		out[i] = 9
	}
	n, err = inst.read(out[:25*2])
	require.NoError(t, err)
	require.Equal(t, 50, n)
	require.Equal(t, float32(0), out[0])
	require.False(t, inst.Ended(), "still draining buffered audio")
	require.Equal(t, sink.StatePlaying, inst.State())

	n, err = inst.read(out[:25*2])
	require.NoError(t, err)
	require.Equal(t, 30, n, "remaining 15 drain frames")
	require.False(t, inst.Ended())

	// Once drained, the next read transitions to Ended/StateStopped and waits.
	done := make(chan error, 1)
	go func() {
		_, rerr := inst.read(make([]float32, 20*2))
		done <- rerr
	}()
	require.Eventually(t, inst.Ended, 2*time.Second, time.Millisecond)
	require.Equal(t, sink.StateStopped, inst.State())
	require.Equal(t, int64(50), inst.Position())

	require.NoError(t, inst.Close())
	require.ErrorIs(t, <-done, pulse.EndOfData)
}

// Closing immediately after Play must not stall for startCloseWait or invoke
// Start after Close has already run.
func TestPlayImmediateCloseDoesNotStallOrRaceStart(t *testing.T) {
	format := pcm.Format{SampleRate: 1000, Channels: 1}
	src, err := pcm.NewSynthSource(format, 100, pcm.Silence())
	require.NoError(t, err)

	t.Run("Close before startStream calls Start skips Start promptly", func(t *testing.T) {
		eng, err := playout.New(src, playout.Options{})
		require.NoError(t, err)
		startCalled := false
		inst := &Sink{
			eng:       eng,
			channels:  1,
			bufFrames: 20,
			startFn:   func() { startCalled = true },
		}
		// Hold eng.Lock across CloseLocked to deterministically model Close
		// winning the race before startStream enters startFn.
		inst.eng.Lock()
		inst.started = true
		inst.startDone = make(chan struct{})
		inst.eng.PlayLocked()
		go inst.startStream(inst.startFn)
		inst.eng.CloseLocked()
		startDone := inst.startDone
		inst.eng.Unlock()

		start := time.Now()
		select {
		case <-startDone:
		case <-time.After(startCloseWait):
			t.Fatal("startStream did not exit promptly after Close")
		}
		require.Less(t, time.Since(start), startCloseWait/2)
		require.False(t, startCalled, "Start must not be called once closed")
	})

	t.Run("Close while Start is in flight primes silence and completes promptly", func(t *testing.T) {
		eng, err := playout.New(src, playout.Options{})
		require.NoError(t, err)
		inStart := make(chan struct{})
		releaseStart := make(chan struct{})
		inst := &Sink{
			eng:       eng,
			channels:  1,
			bufFrames: 10,
			startFn: func() {
				close(inStart)
				<-releaseStart
			},
		}
		inst.Play()
		<-inStart

		closeDone := make(chan error, 1)
		start := time.Now()
		go func() { closeDone <- inst.Close() }()

		// While Start is still in flight, read delivers primeLeft silence frames
		// so the server emits Started instead of starving Start for 250ms.
		require.Eventually(t, func() bool {
			inst.eng.Lock()
			c := inst.eng.ClosedLocked()
			inst.eng.Unlock()
			return c
		}, time.Second, time.Millisecond)

		out := make([]float32, 20)
		n, rerr := inst.read(out)
		require.NoError(t, rerr)
		require.Equal(t, 20, n, "primeBuffers*bufFrames of silence delivered while Start is in flight")
		close(releaseStart)

		require.NoError(t, <-closeDone)
		require.Less(t, time.Since(start), startCloseWait)

		// After Start completes, read reports EndOfData.
		n, rerr = inst.read(out)
		require.Zero(t, n)
		require.ErrorIs(t, rerr, pulse.EndOfData)
	})
}

func TestCloseHandsOffToHungStartStreamWithoutRacing(t *testing.T) {
	format := pcm.Format{SampleRate: 1000, Channels: 1}
	src, err := pcm.NewSynthSource(format, 50, pcm.Silence())
	require.NoError(t, err)
	eng, err := playout.New(src, playout.Options{})
	require.NoError(t, err)

	startEntered := make(chan struct{})
	releaseStart := make(chan struct{})
	closed := make(chan struct{}, 2)

	inst := &Sink{
		eng:      eng,
		channels: 1,
		startFn: func() {
			close(startEntered)
			<-releaseStart
		},
		closeFn: func() {
			closed <- struct{}{}
		},
	}

	inst.Play()
	<-startEntered

	// Close times out waiting for startStream and must NOT call closePulse
	// while startStream is still running.
	require.NoError(t, inst.Close())
	select {
	case <-closed:
		t.Fatal("closePulse ran concurrently with hung startStream")
	default:
	}

	// Once startStream returns, it performs the deferred closePulse exactly once.
	close(releaseStart)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("startStream did not perform deferred closePulse")
	}
	// Second Close is a no-op.
	require.NoError(t, inst.Close())
	select {
	case <-closed:
		t.Fatal("closePulse ran more than once")
	default:
	}
}
