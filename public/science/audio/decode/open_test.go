package decode

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/science/audio/pcm"
	"github.com/stergiotis/boxer/public/science/audio/pcm/pcmtest"
	"github.com/stergiotis/boxer/public/science/audio/wavfile"
)

// testFormat and testSignal are the fixture every lane of these tests writes:
// a gated tone, which has both silence and full-scale excursions in it.
var testFormat = pcm.Format{SampleRate: 48000, Channels: 2}

func testSignal() (fn pcm.SampleFunc) {
	return pcm.Gate(pcm.PerChannel(
		pcm.Sine(testFormat, 440, 0.8),
		pcm.Sine(testFormat, 660, 0.5),
	), 12000, 4000)
}

// writeWAVFixture writes frames of the gated tone to a WAVE file in dir and
// returns its path.
func writeWAVFixture(t *testing.T, dir string, name string, frames int64, enc wavfile.EncodingE, bits uint16) (path string) {
	t.Helper()
	src, err := pcm.NewSynthSource(testFormat, frames, testSignal())
	require.NoError(t, err)
	path = filepath.Join(dir, name)
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, wavfile.Write(context.Background(), f, testFormat, enc, bits, src))
	require.NoError(t, f.Close())
	return path
}

func TestOpenWAVUsesTheNativeReader(t *testing.T) {
	const frames int64 = 20000
	path := writeWAVFixture(t, t.TempDir(), "tone.wav", frames, wavfile.EncodingIEEEFloat, 32)

	src, kind, err := Open(context.Background(), path)
	require.NoError(t, err)
	require.Equal(t, KindWAV, kind)
	defer func() { require.NoError(t, src.Close()) }()

	require.Equal(t, testFormat, src.Format())
	require.Equal(t, frames, src.Frames())
	pcmtest.CheckSourceContract(t, src, 2000)
}

func TestReopenerGivesIndependentSources(t *testing.T) {
	const frames int64 = 8000
	path := writeWAVFixture(t, t.TempDir(), "tone.wav", frames, wavfile.EncodingIEEEFloat, 32)
	reopen := Reopener(path)

	first, err := reopen(context.Background())
	require.NoError(t, err)
	defer func() { require.NoError(t, first.Close()) }()
	second, err := reopen(context.Background())
	require.NoError(t, err)
	defer func() { require.NoError(t, second.Close()) }()
	require.NotSame(t, first, second)

	channels := int(testFormat.Channels)
	head := make([]float32, 64*channels)
	tail := make([]float32, 64*channels)
	n, err := first.ReadFramesAt(context.Background(), 0, head)
	require.NoError(t, err)
	require.Equal(t, 64, n)
	n, err = second.ReadFramesAt(context.Background(), frames-64, tail)
	require.NoError(t, err)
	require.Equal(t, 64, n)

	// The second source's position did not disturb the first's.
	again := make([]float32, 64*channels)
	n, err = first.ReadFramesAt(context.Background(), 64, again)
	require.NoError(t, err)
	require.Equal(t, 64, n)
	require.NotEqual(t, head, again)
}

func TestOpenMissingFileErrors(t *testing.T) {
	_, kind, err := Open(context.Background(), filepath.Join(t.TempDir(), "absent.wav"))
	require.Error(t, err)
	require.Equal(t, KindUnknown, kind)
}

func TestOpenUnsupportedWAVTagFallsBackToFfmpeg(t *testing.T) {
	// A RIFF/WAVE header carrying A-law (0x0006), which wavfile rejects with
	// ErrUnsupportedFormatTag so decode.Open hands it to ffmpeg instead.
	raw := []byte{
		'R', 'I', 'F', 'F', 36, 0, 0, 0, 'W', 'A', 'V', 'E',
		'f', 'm', 't', ' ', 16, 0, 0, 0,
		0x06, 0x00, // wFormatTag = WAVE_FORMAT_ALAW
		1, 0, // nChannels = 1
		0x40, 0x1f, 0, 0, // nSamplesPerSec = 8000
		0x40, 0x1f, 0, 0, // nAvgBytesPerSec = 8000
		1, 0, // nBlockAlign = 1
		8, 0, // wBitsPerSample = 8
		'd', 'a', 't', 'a', 4, 0, 0, 0,
		0x55, 0x55, 0x55, 0x55,
	}
	path := filepath.Join(t.TempDir(), "alaw.wav")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	src, kind, err := Open(ctx, path)
	if src != nil {
		_ = src.Close()
	}
	// Even with a cancelled context (so ffmpeg/ffprobe does not need to be
	// installed in the default test lane), kind proves the fallback path ran.
	require.Error(t, err)
	require.Equal(t, KindFfmpeg, kind)
}
