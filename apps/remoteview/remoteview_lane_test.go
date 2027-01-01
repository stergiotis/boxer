package remoteview

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

// A host that does not follow a request for another lane does not answer
// either, so the window says it after a while, and only then.
func TestAHostThatKeepsItsLaneIsReported(t *testing.T) {
	defer egui2test.Install()()
	now := time.Now()
	for name, tc := range map[string]struct {
		status  carrierwatch.Status
		after   time.Duration
		waiting bool
		note    string
	}{
		"soon":             {carrierwatch.Status{InControl: true}, laneWait / 2, true, ""},
		"late":             {carrierwatch.Status{InControl: true}, laneWait, false, noteLaneIgnored},
		"followed":         {carrierwatch.Status{InControl: true, Mesh: true}, laneWait, false, ""},
		"control was lost": {carrierwatch.Status{}, laneWait, false, ""},
	} {
		for _, asked := range []laneWanted{{meshes: true}, {codec: videodecode.CodecVP9}} {
			st := tc.status
			if asked.codec != videodecode.CodecUnknown && st.Mesh {
				st.Mesh, st.Codec = false, asked.codec // followed
			}
			checkAsked(t, name, asked, st, tc.after, tc.waiting, tc.note, now)
		}
	}
}

func checkAsked(t *testing.T, name string, asked laneWanted, st carrierwatch.Status, after time.Duration, waiting bool, note string, now time.Time) {
	t.Helper()
	inst := newApp()
	require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
	w, err := carrierwatch.New(carrierwatch.Config{Open: func(context.Context) (net.Conn, error) { return nil, net.ErrClosed }})
	require.NoError(t, err)
	inst.session, inst.status = &session{watcher: w}, st
	inst.asked = laneAsked{laneWanted: asked, at: now}
	inst.observeLane(now.Add(after))
	text, _ := inst.note.get()
	assert.Equal(t, note, text, name)
	assert.Equal(t, waiting, !inst.asked.at.IsZero(), name)
	inst.session = nil
	_ = inst.Unmount(nil)
}

// The codecs to choose from are the host's, and the one it sends in any case;
// a host that does not list its codecs leaves the choice out.
func TestTheOfferedCodecs(t *testing.T) {
	vp9, av1, h264 := videodecode.CodecVP9, videodecode.CodecAV1, videodecode.CodecH264
	assert.Empty(t, offeredCodecs(carrierwatch.Status{Codec: h264}))
	assert.Equal(t, []videodecode.CodecE{vp9, av1}, offeredCodecs(carrierwatch.Status{Mesh: true, HostCodecs: []videodecode.CodecE{av1, vp9}}))
	assert.Equal(t, []videodecode.CodecE{h264, vp9}, offeredCodecs(carrierwatch.Status{Codec: h264, HostCodecs: []videodecode.CodecE{vp9}}))

	st := carrierwatch.Status{Decodes: map[videodecode.CodecE]bool{vp9: true, av1: false}}
	assert.Empty(t, whyNoCodec(st, vp9))
	assert.Equal(t, whyNotDecoded, whyNoCodec(st, av1))
	assert.Equal(t, whyNotTried, whyNoCodec(st, h264))
}

func TestWhichLaneIsServed(t *testing.T) {
	video, mesh := carrierwatch.Status{Codec: videodecode.CodecVP9}, carrierwatch.Status{Mesh: true}
	for _, tc := range []struct {
		lane        laneWanted
		video, mesh bool
	}{
		{laneWanted{}, true, false},
		{laneWanted{codec: videodecode.CodecVP9}, true, false},
		{laneWanted{codec: videodecode.CodecAV1}, false, false},
		{laneWanted{meshes: true}, false, true},
	} {
		assert.Equal(t, tc.video, tc.lane.servedBy(video), "%+v", tc.lane)
		assert.Equal(t, tc.mesh, tc.lane.servedBy(mesh), "%+v", tc.lane)
	}
}
