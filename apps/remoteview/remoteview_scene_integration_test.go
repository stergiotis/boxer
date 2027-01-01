//go:build integration

package remoteview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress/sshfixture"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene/scenetest"
)

func node(t *testing.T, cl *carrierclient.Client, what string, match func(n *carrierclient.TreeNode) bool) (n *carrierclient.TreeNode) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		snap, err := cl.Tree(10 * time.Second)
		require.NoError(t, err)
		for _, n := range snap.Nodes {
			if match(n) {
				return n
			}
		}
		if time.Now().After(deadline) {
			for _, n := range snap.Nodes {
				t.Logf("%s %q %q", n.Role, n.Name, n.Value)
			}
			require.FailNow(t, "not in the tree", what)
		}
		require.NoError(t, cl.Idle(50*time.Millisecond))
	}
}

func named(name string) func(n *carrierclient.TreeNode) bool {
	return func(n *carrierclient.TreeNode) bool { return n.Name == name }
}

func valued(part string) func(n *carrierclient.TreeNode) bool {
	return func(n *carrierclient.TreeNode) bool { return strings.Contains(n.Value, part) }
}

// clipboard waits for the text the host puts on its viewer's clipboard.
func clipboard(t *testing.T, cl *carrierclient.Client) (text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		msg, err := cl.Next(10 * time.Second)
		require.NoError(t, err)
		if clip := msg.Control.GetClipboard(); clip != nil {
			return clip.GetText()
		}
	}
	require.FailNow(t, "nothing was copied")
	return ""
}

// The window on one host operates another: what is clicked, typed and pasted
// over the picture arrives there, what is copied there arrives here, and
// another viewer ends it by taking the session. The oracle is the operated
// host's own widget tree.
func TestOperatesAnotherHost(t *testing.T) {
	t.Parallel()
	for _, lane := range []string{"vp9", "mesh"} {
		t.Run(lane, func(t *testing.T) {
			t.Parallel()
			operatesAnotherHost(t, lane)
		})
	}
}

func operatesAnotherHost(t *testing.T, lane string) {
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": lane}})
	field := node(t, remote.Client, "the name field", func(n *carrierclient.TreeNode) bool {
		return n.Role == "text_input"
	})
	greet := node(t, remote.Client, "Greet", named("Greet"))
	_ = remote.Client.Close()

	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760",
		Env: map[string]string{"BOXER_REMOTEVIEW_ADDRESS": carrier(remote)}}).Client
	node(t, here, "the picture", valued("800×500"))
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
	node(t, here, "control", valued("in control"))

	screen := node(t, here, "the remote screen", named("Remote screen"))
	click := func(n *carrierclient.TreeNode) {
		t.Helper()
		x := screen.X + (n.X+n.W/2)*screen.W/800
		y := screen.Y + (n.Y+n.H/2)*screen.H/500
		require.NoError(t, here.ClickAt(x, y))
		require.NoError(t, here.Idle(150*time.Millisecond))
	}
	click(field)
	require.NoError(t, here.PressKey("a", 2|16))
	require.NoError(t, here.TypeText("Adax"))
	require.NoError(t, here.PressKey("Backspace", 0))
	require.NoError(t, here.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_Clipboard{
		Clipboard: &carrierclient.ClipboardData{Text: " Lovelace"}}}))
	require.NoError(t, here.Idle(300*time.Millisecond))
	require.NoError(t, here.PressKey("a", 2|16))
	require.NoError(t, here.PressKey("c", 2|16))
	require.Equal(t, "Ada Lovelace", clipboard(t, here))
	node(t, here, "the note", valued("Copied from the host"))
	click(greet)

	there, err := carrierclient.Connect(carrierclient.Config{URL: remote.URL, Label: "another viewer", DecodesVideo: true})
	require.NoError(t, err)
	defer func() { _ = there.Close() }()
	require.NoError(t, there.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_TakeSession{TakeSession: &carrierclient.TakeSession{}}}))
	require.NoError(t, there.Idle(200*time.Millisecond))
	node(t, there, "the typed name", valued("Hello, Ada Lovelace!"))
	node(t, there, "the greeting", valued("greeted 1×"))
	node(t, here, "the end of control", valued("Another viewer took control"))
}

// carrier is the address a launched host serves its screen on.
func carrier(s *scene.Session) (address string) {
	return strings.TrimSuffix(strings.TrimPrefix(s.URL, "ws://"), "/")
}

// The same over SSH: the window opens on a host it knows by name, operates it,
// finds it again after the network was away, and says what to do when the login
// is refused.
func TestOperatesAHostOverSSH(t *testing.T) {
	t.Parallel()
	srv := sshfixture.Start(t)
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
	greet := node(t, remote.Client, "Greet", named("Greet"))
	_ = remote.Client.Close()

	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760", Env: map[string]string{
		"BOXER_REMOTEVIEW_ADDRESS": "lab",
		"BOXER_SCREEN_HOSTS":       "lab=" + srv.URL(carrier(remote)),
		"BOXER_SSH_BIN":            srv.Command(),
	}}).Client
	node(t, here, "the picture and the host's name", valued("lab · 800×500"))
	require.Equal(t, 1, srv.Forwards())
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
	node(t, here, "control", valued("in control"))
	screen := node(t, here, "the remote screen", named("Remote screen"))
	require.NoError(t, here.ClickAt(screen.X+(greet.X+greet.W/2)*screen.W/800, screen.Y+(greet.Y+greet.H/2)*screen.H/500))
	require.NoError(t, here.Idle(500*time.Millisecond))

	there, err := carrierclient.Connect(carrierclient.Config{URL: remote.URL, Label: "another viewer", DecodesVideo: true})
	require.NoError(t, err)
	require.NoError(t, there.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_TakeSession{TakeSession: &carrierclient.TakeSession{}}}))
	require.NoError(t, there.Idle(200*time.Millisecond))
	node(t, there, "the greeting", valued("greeted 1×"))
	_ = there.Close()

	srv.DropConnections()
	node(t, here, "the loss", valued("connection lost"))
	node(t, here, "the picture again", valued("lab · 800×500"))
	require.Equal(t, 2, srv.Forwards())

	// A loss while in control is asked about once the host is back, and the
	// answer operates it again.
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
	node(t, here, "control again", valued("in control"))
	srv.DropConnections()
	again := node(t, here, "the question", named("Take control"))
	require.NoError(t, here.ClickNode(again.Id))
	node(t, here, "control after the question", valued("in control"))
	require.Equal(t, 3, srv.Forwards())

	srv.RefuseLogin()
	srv.DropConnections()
	node(t, here, "the refusal", func(n *carrierclient.TreeNode) bool { return n.Value == "refused" })
}

// choose picks an entry of one of the window's menus with the pointer.
func choose(t *testing.T, cl *carrierclient.Client, menu string, entry string) {
	t.Helper()
	for _, name := range []string{menu, entry} {
		// A menu that opens is laid out over a few frames.
		var x, y float32
		for range 100 {
			n := node(t, cl, name, named(name))
			lastX, lastY := x, y
			if x, y = n.X+n.W/2, n.Y+n.H/2; x == lastX && y == lastY {
				break
			}
			require.NoError(t, cl.Idle(100*time.Millisecond))
		}
		require.NoError(t, cl.ClickAt(x, y))
		require.NoError(t, cl.Idle(200*time.Millisecond))
	}
}

// The host lays its screen out for the window that operates it, pixel for
// pixel, stays at that size, follows the window, and gets its own size back.
func TestResizesTheHost(t *testing.T) {
	t.Parallel()
	for _, scale := range []float32{1, 1.25} {
		t.Run(fmt.Sprintf("at %v pixels per point", scale), func(t *testing.T) {
			t.Parallel()
			resizesTheHost(t, scale)
		})
	}
}

func resizesTheHost(t *testing.T, scale float32) {
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
	_ = remote.Client.Close()
	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1300x900", Env: map[string]string{
		"BOXER_REMOTEVIEW_ADDRESS": carrier(remote), "IMZERO2_HEADLESS_PIXELS_PER_POINT": fmt.Sprint(scale)}}).Client
	node(t, here, "the picture", valued("800×500 · VP9"))
	choose(t, here, "View", "Resize the host")
	require.NoError(t, here.Idle(2*settleTime))
	node(t, here, "the size before control", valued("800×500 · VP9"))
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))

	// fitted waits for a size other than the last one that then stays.
	fitted := func(last string) (line string, screen *carrierclient.TreeNode) {
		t.Helper()
		match := func(n *carrierclient.TreeNode) bool {
			return strings.HasSuffix(n.Value, "· VP9 · in control") && n.Value != last
		}
		line = node(t, here, "another size than "+last, match).Value
		for range 20 {
			require.NoError(t, here.Idle(3*settleTime))
			again := node(t, here, "the size at rest", match).Value
			if again == line {
				screen = node(t, here, "the remote screen", named("Remote screen"))
				require.Equal(t, line, fmt.Sprintf("%.0f×%.0f · VP9 · in control", screen.W*scale, screen.H*scale))
				return line, screen
			}
			line = again
		}
		require.FailNow(t, "the pane and the host chase each other")
		return "", nil
	}
	large, before := fitted("800×500 · VP9 · in control")

	shrink(t, here, 120, 100)
	_, after := fitted(large)
	require.InDelta(t, before.W-120, after.W, 25)
	require.InDelta(t, before.H-100, after.H, 25)

	choose(t, here, "View", "Scaled to fit")
	node(t, here, "the earlier size", valued("800×500 · VP9 · in control"))
}

// shrink drags the window's corner dx points in and dy up.
func shrink(t *testing.T, cl *carrierclient.Client, dx, dy float32) {
	t.Helper()
	win := node(t, cl, "the window", func(n *carrierclient.TreeNode) bool {
		return n.Role == "window" && strings.Contains(n.Name, "Remote viewer")
	})
	x, y := win.X+win.W-3, win.Y+win.H-3
	// The corner takes a press only once it has seen the pointer.
	require.NoError(t, cl.MoveMouse(x, y))
	require.NoError(t, cl.Idle(200*time.Millisecond))
	require.NoError(t, cl.Drag(x, y, x-dx, y-dy, 10, 500*time.Millisecond))
	require.NoError(t, cl.Idle(500*time.Millisecond))
}

// A picture as wide as the pane does not hold the window at its width.
func TestScalesWithTheWindow(t *testing.T) {
	t.Parallel()
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "2000x800", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
	_ = remote.Client.Close()
	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1300x900",
		Env: map[string]string{"BOXER_REMOTEVIEW_ADDRESS": carrier(remote)}}).Client
	node(t, here, "the picture", valued("2000×800 · VP9"))
	require.NoError(t, here.Idle(500*time.Millisecond))
	before := node(t, here, "the remote screen", named("Remote screen"))
	shrink(t, here, 120, 0)
	after := node(t, here, "the remote screen", named("Remote screen"))
	require.InDelta(t, before.W-120, after.W, 25)
	require.InDelta(t, after.W*800/2000, after.H, 2, "the proportions stay")
}

// Another viewer makes the host start its stream anew. What is typed after it
// came still arrives, without a click on the picture.
func TestTypingSurvivesAnotherViewer(t *testing.T) {
	t.Parallel()
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
	input := func(n *carrierclient.TreeNode) bool { return n.Role == "text_input" }
	field := node(t, remote.Client, "the name field", input)
	_ = remote.Client.Close()
	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760",
		Env: map[string]string{"BOXER_REMOTEVIEW_ADDRESS": carrier(remote)}}).Client
	node(t, here, "the picture", valued("800×500"))
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
	node(t, here, "control", valued("in control"))
	node(t, here, "how to type", valued("Click the picture to type there"))
	screen := node(t, here, "the remote screen", named("Remote screen"))
	require.InDelta(t, 800, screen.W, 1, "the area is the picture's, not the pane's")
	require.InDelta(t, 500, screen.H, 1)
	require.Greater(t, screen.X, float32(100), "in the middle of the pane")
	require.NoError(t, here.ClickAt(screen.X+(field.X+field.W/2)*screen.W/800, screen.Y+(field.Y+field.H/2)*screen.H/500))
	node(t, here, "where keys go", valued("Your keys go to the host"))
	require.NoError(t, here.PressKey("a", 2|16)) // ctrl and command
	require.NoError(t, here.TypeText("before"))
	require.NoError(t, here.Idle(300*time.Millisecond))

	there, err := carrierclient.Connect(carrierclient.Config{URL: remote.URL, Label: "a watcher", DecodesVideo: true})
	require.NoError(t, err)
	defer func() { _ = there.Close() }()
	node(t, here, "both viewers", valued("2 viewers"))
	require.NoError(t, there.Idle(500*time.Millisecond))
	require.NoError(t, here.TypeText("AFTER"))
	require.NoError(t, here.Idle(500*time.Millisecond))

	// Only the active viewer is told what the host shows.
	require.NoError(t, there.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_TakeSession{TakeSession: &carrierclient.TakeSession{}}}))
	require.NoError(t, there.Idle(200*time.Millisecond))
	require.Equal(t, "beforeAFTER", node(t, there, "the name field", input).Value)
}

// With the clipboard off, a copy on the host stays there and can be pasted
// there, and the text from here cannot.
func TestTheHostPastesItsOwnCopy(t *testing.T) {
	t.Parallel()
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
	input := func(n *carrierclient.TreeNode) bool { return n.Role == "text_input" }
	field := node(t, remote.Client, "the name field", input)
	_ = remote.Client.Close()
	here := scenetest.Launch(t, scene.Spec{Launch: "remoteview", Size: "1100x760",
		Env: map[string]string{"BOXER_REMOTEVIEW_ADDRESS": carrier(remote)}}).Client
	node(t, here, "the picture", valued("800×500"))
	choose(t, here, "Clipboard", "Off")
	require.NoError(t, here.ClickNode(node(t, here, "the switch", named("Control")).Id))
	node(t, here, "control", valued("in control"))
	screen := node(t, here, "the remote screen", named("Remote screen"))
	require.NoError(t, here.ClickAt(screen.X+(field.X+field.W/2)*screen.W/800, screen.Y+(field.Y+field.H/2)*screen.H/500))
	require.NoError(t, here.Idle(150*time.Millisecond))
	paste := func() {
		t.Helper()
		require.NoError(t, here.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_Clipboard{
			Clipboard: &carrierclient.ClipboardData{Text: "from here"}}}))
		require.NoError(t, here.Idle(300*time.Millisecond))
	}
	require.NoError(t, here.PressKey("a", 2|16))
	require.NoError(t, here.TypeText("own"))
	paste()
	node(t, here, "that it stayed", valued(noteKept))
	require.NoError(t, here.PressKey("a", 2|16))
	require.NoError(t, here.PressKey("c", 2|16))
	require.NoError(t, here.Idle(500*time.Millisecond))
	require.NoError(t, here.PressKey("End", 0))
	paste()

	there, err := carrierclient.Connect(carrierclient.Config{URL: remote.URL, Label: "another viewer", DecodesVideo: true})
	require.NoError(t, err)
	defer func() { _ = there.Close() }()
	require.NoError(t, there.PostControl(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_TakeSession{TakeSession: &carrierclient.TakeSession{}}}))
	require.NoError(t, there.Idle(200*time.Millisecond))
	require.Equal(t, "ownown", node(t, there, "the name field", input).Value)
}
