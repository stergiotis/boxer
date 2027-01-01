//go:build integration

package remoteview

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene/scenetest"
)

func captured(t *testing.T, s *scene.Session, cl *carrierclient.Client, name string) (img image.Image) {
	t.Helper()
	_, err := cl.Capture(name, false, false, 20*time.Second)
	require.NoError(t, err)
	f, err := os.Open(filepath.Join(s.OutDir(), name+".png"))
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	img, err = png.Decode(f)
	require.NoError(t, err)
	return img
}

// differing compares there with the part of here that starts at x, y: how many
// pixels differ in a channel by more than tolerance of 255, and by how much at
// most.
func differing(here image.Image, x, y int, there image.Image, tolerance int) (n int, worst int) {
	b := there.Bounds()
	for py := range b.Dy() {
		for px := range b.Dx() {
			r0, g0, b0, _ := here.At(x+px, y+py).RGBA()
			r1, g1, b1, _ := there.At(b.Min.X+px, b.Min.Y+py).RGBA()
			d := 0
			for _, p := range [][2]uint32{{r0, r1}, {g0, g1}, {b0, b1}} {
				d = max(d, int(p[0]>>8)-int(p[1]>>8), int(p[1]>>8)-int(p[0]>>8))
			}
			worst = max(worst, d)
			if d > tolerance {
				n++
			}
		}
	}
	return n, worst
}

// The person switches how the host sends its screen, and back. The host is asked
// for video by a name of the lane only, so it goes back to the codec it had, and
// one that never sent any picks one.
func TestChangesTheLane(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"vp9", "mesh"} {
		t.Run(first, func(t *testing.T) {
			t.Parallel()
			remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": first}})
			_ = remote.Client.Close()
			here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760",
				Env: map[string]string{"BOXER_REMOTEVIEW_ADDRESS": carrier(remote)}}).Client
			node(t, here, "the picture", valued("800×500 · "))
			require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
			node(t, here, "control", valued("in control"))
			video := func(n *carrierclient.TreeNode) bool {
				return strings.HasPrefix(n.Value, "800×500 · ") && strings.HasSuffix(n.Value, " · in control") && !strings.Contains(n.Value, "drawing")
			}
			if first == "vp9" {
				choose(t, here, "View", "Sent as drawing commands")
				require.NoError(t, here.PressKey("Escape", 0))
			}
			node(t, here, "the meshes", valued("800×500 · drawing commands · in control"))
			choose(t, here, "View", "Sent as video")
			require.NoError(t, here.PressKey("Escape", 0))
			line := node(t, here, "video", video).Value
			t.Log(line)
			if first == "vp9" {
				require.Contains(t, line, "VP9", "the codec it had")
			}
		})
	}
}

// The person chooses the video codec in the window. The host's own control
// offers the same codecs, because the window has said that it decodes them.
func TestChoosesTheCodec(t *testing.T) {
	t.Parallel()
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
	_ = remote.Client.Close()
	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760",
		Env: map[string]string{"BOXER_REMOTEVIEW_ADDRESS": carrier(remote)}}).Client
	node(t, here, "the picture", valued("800×500 · VP9"))
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
	node(t, here, "control", valued("in control"))
	choose(t, here, "View", "AV1")
	require.NoError(t, here.PressKey("Escape", 0))
	node(t, here, "the chosen codec", valued("800×500 · AV1 · in control"))

	there, err := carrierclient.Connect(carrierclient.Config{URL: remote.URL, Label: "another viewer", DecodesVideo: true})
	require.NoError(t, err)
	defer func() { _ = there.Close() }()
	require.NoError(t, there.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_TakeSession{TakeSession: &carrierclient.TakeSession{}}}))
	require.NoError(t, there.Idle(200*time.Millisecond))
	require.NoError(t, there.ClickNode(node(t, there, "the menu", named("System")).Id))
	require.NoError(t, there.ClickNode(node(t, there, "the control", func(n *carrierclient.TreeNode) bool {
		return strings.HasPrefix(n.Name, "Video output (")
	}).Id))
	require.NoError(t, there.ClickNode(node(t, there, "the codec", named("VP9")).Id))
	node(t, here, "the host's choice", valued("800×500 · VP9"))
}

// The meshes of a host appear in the window as that host draws them itself,
// and again in a second session.
func TestSplicesTheScreen(t *testing.T) {
	t.Parallel()
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "mesh"}})
	outer := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760", Env: map[string]string{
		"BOXER_REMOTEVIEW_ADDRESS": carrier(remote), "IMZERO2_HEADLESS_CODEC": "mesh"}})
	here := outer.Client
	node(t, here, "the picture", valued("800×500 · drawing commands"))
	same := func(name string) {
		t.Helper()
		require.NoError(t, remote.Client.Idle(500*time.Millisecond))
		require.NoError(t, here.Idle(500*time.Millisecond))
		screen := node(t, here, "the remote screen", named("Remote screen"))
		require.InDelta(t, 800, screen.W, 0.01)
		there, shown := captured(t, remote, remote.Client, name+"-host"), captured(t, outer, here, name+"-window")
		n, worst := differing(shown, int(screen.X+0.5), int(screen.Y+0.5), there, 8)
		t.Logf("%s: %d of %d pixels differ by more than 8, at most by %d", name, n, 800*500, worst)
		require.Less(t, n, 400)
	}
	same("first")

	// A new session draws into the place the earlier one left.
	press := func(name string) {
		t.Helper()
		require.NoError(t, here.ClickNode(node(t, here, name, named(name)).Id))
	}
	press("Disconnect")
	node(t, here, "the end", valued("not connected"))
	field := node(t, remote.Client, "the name field", func(n *carrierclient.TreeNode) bool { return n.Role == "text_input" })
	require.NoError(t, remote.Client.ClickAt(field.X+field.W/2, field.Y+field.H/2))
	require.NoError(t, remote.Client.TypeText("while nobody looked"))
	require.NoError(t, remote.Client.ClickAt(780, 400))
	require.NoError(t, remote.Client.Idle(500*time.Millisecond))
	press("Connect")
	node(t, here, "the picture", valued("800×500 · drawing commands"))
	same("again")
}
