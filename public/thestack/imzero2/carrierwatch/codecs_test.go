package carrierwatch

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

// offering starts a watcher on a host that sends meshes and offers codecs.
func offering(t *testing.T, decoder videodecode.CommandFunc, codecs ...string) (w *Watcher, p peer, got <-chan outgoing, caps <-chan *carrierclient.DecodeCapabilities) {
	t.Helper()
	ps, msgs, reports := make(chan peer, 1), make(chan outgoing, 64), make(chan *carrierclient.DecodeCapabilities, 64)
	address, _ := fakeHost(t, func(_ int, p peer) {
		p.caps = reports
		p.send(3, &carrierclient.SessionControl{Control: &carrierclient.SessionControl_Hello{Hello: &carrierclient.SessionHello{
			WidthPx: 64, HeightPx: 64, PixelsPerPoint: 1, Codec: "mesh", VideoCodecs: codecs,
		}}})
		ps <- p
		p.receive(msgs)
	})
	w = start(t, Config{Open: dial(address), Decoder: decoder})
	return w, <-ps, msgs, reports
}

// decoded reads reports until one covers every codec.
func decoded(t *testing.T, caps <-chan *carrierclient.DecodeCapabilities) (supported map[string]bool) {
	t.Helper()
	supported = map[string]bool{}
	eventually(t, "a report on every codec", func() bool {
		select {
		case r := <-caps:
			assert.True(t, r.GetWebgl2(), "the drawing commands need no decoder")
			clear(supported)
			for _, cc := range r.GetCodecs() {
				supported[cc.GetCodec()] = cc.GetSupported()
			}
		default:
		}
		return len(supported) == len(videodecode.Codecs())
	})
	return supported
}

// The host hears what this machine decodes while this viewer is the active one,
// and again when it becomes that again.
func TestTheActiveViewerReportsItsDecoders(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecVP9)
	w, p, _, caps := offering(t, nil)
	eventually(t, "the trials", func() bool { return len(w.Status().Decodes) == len(videodecode.Codecs()) })
	p.roster(carrierclient.Role_ROLE_PASSIVE, 2)
	eventually(t, "the passive role", func() bool { return w.Status().Viewers == 2 })
	assert.Empty(t, caps, "the host does not listen to a passive viewer")
	for range 2 {
		p.roster(carrierclient.Role_ROLE_ACTIVE, 2)
		report := decoded(t, caps)
		for _, codec := range videodecode.Codecs() {
			assert.Equal(t, w.Status().Decodes[codec], report[codec.WebCodec()], codec.String())
		}
		assert.True(t, report[videodecode.CodecVP9.WebCodec()])
		p.roster(carrierclient.Role_ROLE_PASSIVE, 2)
	}
	assert.False(t, w.Status().Control, "reporting is not operating")
}

func TestAskingForACodec(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecVP9)
	w, p, got, _ := offering(t, nil, "vp9", "av1-444", "vvc")
	eventually(t, "the trial", func() bool { return w.Status().Decodes[videodecode.CodecVP9] })
	assert.Equal(t, []videodecode.CodecE{videodecode.CodecVP9, videodecode.CodecAV1Hi444}, w.Status().HostCodecs, "without the unknown one")
	p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role", func() bool { return w.Status().Active })
	assert.False(t, w.SetCodec(videodecode.CodecVP9), "without control")
	w.SetControl(true)
	require.True(t, w.SetCodec(videodecode.CodecVP9))
	lane := next(t, got).control.GetSetLane()
	require.NotNil(t, lane)
	assert.Equal(t, "vp9", lane.GetCodec())
	assert.False(t, lane.GetMeshes())
}

// Without ffmpeg the meshes are shown, and no codec can be asked for.
func TestAMachineWithoutADecoder(t *testing.T) {
	t.Parallel()
	w, p, got, caps := offering(t, func(context.Context, ...string) (*exec.Cmd, error) {
		return nil, errors.New("not installed")
	}, "vp9")
	p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
	for codec, ok := range decoded(t, caps) {
		assert.False(t, ok, codec)
	}
	w.SetControl(true)
	assert.False(t, w.SetCodec(videodecode.CodecVP9))
	assert.Empty(t, got)
}
