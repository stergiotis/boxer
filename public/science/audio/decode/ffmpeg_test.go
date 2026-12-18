package decode

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/science/audio/pcm"
)

func TestFfmpegArgsPlaceTheSeekBeforeTheInput(t *testing.T) {
	src := &FfmpegSource{path: "/tmp/a.flac", format: testFormat}

	fromStart := src.appendArgs(nil, 0, src.path)
	require.Equal(t, []string{
		"-nostdin", "-v", "error",
		"-i", "/tmp/a.flac",
		"-map", "0:a:0",
		"-f", "f32le",
		"-acodec", "pcm_f32le",
		"-ac", "2",
		"-ar", "48000",
		"-",
	}, fromStart, "no -ss at all when starting at the beginning")

	seeked := src.appendArgs(nil, 24000, src.path)
	require.Equal(t, []string{"-nostdin", "-v", "error", "-ss", "0.500000000", "-i", "/tmp/a.flac"}, seeked[:7])
	require.Less(t, indexOf(seeked, "-ss"), indexOf(seeked, "-i"), "-ss before -i is the accurate seek")
}

func indexOf(args []string, want string) (i int) {
	for i, a := range args {
		if a == want {
			return i
		}
	}
	return -1
}

func TestFfmpegReadAfterCloseIsAnError(t *testing.T) {
	src := &FfmpegSource{path: "/tmp/a.flac", format: testFormat, frames: 1000}
	require.NoError(t, src.Close())
	require.NoError(t, src.Close(), "closing twice is not an error")

	n, err := src.ReadFramesAt(context.Background(), 0, make([]float32, 8))
	require.Error(t, err)
	require.Zero(t, n)
}

func TestReadBufferStaysWithinItsBounds(t *testing.T) {
	cases := map[string]pcm.Format{
		"telephone mono": {SampleRate: 8000, Channels: 1},
		"cd stereo":      {SampleRate: 44100, Channels: 2},
		"studio 32ch":    {SampleRate: 384000, Channels: 32},
	}
	for name, format := range cases {
		t.Run(name, func(t *testing.T) {
			n := readBufferBytes(format)
			require.GreaterOrEqual(t, n, readBufferMinBytes)
			require.LessOrEqual(t, n, readBufferMaxBytes)
		})
	}
	require.Equal(t, 48000*2*4*int(readAheadMillis)/1000, readBufferBytes(testFormat))
}

func TestStderrTailKeepsTheLastBytes(t *testing.T) {
	tail := newStderrTail(16)
	_, err := tail.Write([]byte("abcdefgh"))
	require.NoError(t, err)
	require.Equal(t, "abcdefgh", tail.String())

	_, err = tail.Write([]byte("0123456789"))
	require.NoError(t, err)
	require.Equal(t, "cdefgh0123456789", tail.String())

	// One write larger than the whole tail keeps only its end.
	_, err = tail.Write(bytes.Repeat([]byte("z"), 40))
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("z", 16), tail.String())
}

func TestOpenFfmpegNilCtxDoesNotPanic(t *testing.T) {
	require.NotPanics(t, func() {
		_, err := OpenFfmpeg(nil, "/nonexistent-audio-file-for-nil-ctx-test.flac") //nolint:staticcheck // intentional nil ctx regression test
		require.Error(t, err)
	})
	require.NotPanics(t, func() {
		_, err := OpenFfmpegFd(nil, nil) //nolint:staticcheck // intentional nil ctx regression test
		require.Error(t, err)
	})
}

func TestFfmpegCancelInLoopClearsEos(t *testing.T) {
	// Stage a source at eos with pending assembler bytes so the read loop runs
	// once and hits ctx.Err() after entering the loop; eos must be cleared so
	// a subsequent read restarts instead of returning silence.
	src := &FfmpegSource{
		path:   "/tmp/a.flac",
		name:   "/tmp/a.flac",
		format: testFormat,
		frames: 100,
		pos:    0,
		eos:    true,
	}
	src.asm.Decode([]byte{1, 2}, nil) // 2 pending bytes (< bytesPerSample)

	ctx, cancel := context.WithCancel(context.Background())
	// Read with a live context on the first check, then verify eos stays false
	// when cancelled inside the loop via a custom cancelling context.
	cancel()
	_, err := src.ReadFramesAt(ctx, 0, make([]float32, 8))
	require.ErrorIs(t, err, context.Canceled)

	// Simulate hitting ctx.Err() inside the loop after eos was set.
	src.eos = true
	src.asm.Decode([]byte{1, 2, 3, 4}, nil) // 4 pending bytes
	var calls int
	cancelOnSecondErr := &countdownCtx{Context: context.Background(), cancelAt: 2, calls: &calls}
	_, err = src.ReadFramesAt(cancelOnSecondErr, 0, make([]float32, 8))
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, src.eos, "cancellation must clear eos so the next read does not pad with silence")
	require.Zero(t, src.asm.Pending(), "cancellation must clear partial assembler bytes")
}

type countdownCtx struct {
	context.Context
	cancelAt int
	calls    *int
}

func (inst *countdownCtx) Err() error {
	*inst.calls++
	if *inst.calls >= inst.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestFfmpegArgsEscapeSuspiciousPaths(t *testing.T) {
	src := &FfmpegSource{format: testFormat}
	dash := src.appendArgs(nil, 0, "-flag.mp3")
	require.Equal(t, "file:-flag.mp3", dash[indexOf(dash, "-i")+1])

	colon := src.appendArgs(nil, 0, "http://example.com/a.mp3")
	require.Equal(t, "file:http://example.com/a.mp3", colon[indexOf(colon, "-i")+1])
}

func TestFfmpegReadUnblocksWhenPerCallContextCancels(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()

	src := &FfmpegSource{
		name:   "blocked",
		format: pcm.Format{SampleRate: 8000, Channels: 1},
		frames: 100,
		stdout: pr,
		reader: bufio.NewReader(pr),
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	n, err := src.ReadFramesAt(ctx, 0, make([]float32, 16))
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, n)
	require.Less(t, time.Since(start), 2*time.Second)
}
