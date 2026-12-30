//go:build integration

package remoteview

import (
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
	remote := scenetest.Launch(t, scene.Spec{Launch: "hello", Size: "800x500", Env: map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"}})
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

	srv.RefuseLogin()
	srv.DropConnections()
	node(t, here, "the refusal", func(n *carrierclient.TreeNode) bool { return n.Value == "refused" })
}
