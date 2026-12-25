package pickerbridge

import (
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	boxerenv "github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/filepicker"
)

func newBridge(t *testing.T, cfg Config) (b *Bridge, svc *fsbroker.Service, cleanup func()) {
	t.Helper()
	inst := inprocbus.NewInst(zerolog.Nop())
	svc, err := fsbroker.NewService(inst, zerolog.Nop())
	require.NoError(t, err)
	b = NewBridge(svc, zerolog.Nop(), cfg)
	cleanup = func() {
		svc.Close()
	}
	return
}

func TestNewBridge_DefaultsRootedAtSlash(t *testing.T) {
	b, _, cleanup := newBridge(t, Config{})
	defer cleanup()
	require.NotNil(t, b)
	assert.Equal(t, "/", b.cfg.FsRoot)
	assert.Equal(t, "", b.CurrentRequestId())
}

func TestNewBridge_CustomRoot(t *testing.T) {
	b, _, cleanup := newBridge(t, Config{FsRoot: "/home/test-user"})
	defer cleanup()
	assert.Equal(t, "/home/test-user", b.cfg.FsRoot)
}

func TestBridge_Render_IdleWhenNoPending(t *testing.T) {
	b, _, cleanup := newBridge(t, Config{})
	defer cleanup()
	// No pending. Render should early-return before touching ids — passing
	// nil is safe because no picker.Render path is taken.
	b.Render(nil)
	assert.Equal(t, "", b.CurrentRequestId())
	assert.Nil(t, b.picker)
}

func TestBridge_ToAbsolute_RootedAtSlash(t *testing.T) {
	b := &Bridge{cfg: Config{FsRoot: "/"}}
	assert.Equal(t, "/home/test-user/foo.txt", b.toAbsolute("home/test-user/foo.txt"))
	assert.Equal(t, "/etc/passwd", b.toAbsolute("etc/passwd"))
}

func TestBridge_ToAbsolute_RootedElsewhere(t *testing.T) {
	b := &Bridge{cfg: Config{FsRoot: "/home/test-user"}}
	assert.Equal(t, "/home/test-user/foo.txt", b.toAbsolute("foo.txt"))
	assert.Equal(t, "/home/test-user/a/b/c", b.toAbsolute("a/b/c"))
}

func TestBridge_ToAbsolute_AlreadyAbsolute(t *testing.T) {
	b := &Bridge{cfg: Config{FsRoot: "/"}}
	assert.Equal(t, "/etc/passwd", b.toAbsolute("/etc/passwd"))
}

// The next dialog starts where the last pick was made, and where the host says
// when that directory is gone.
func TestStartDir_FollowsTheLastPick(t *testing.T) {
	assert.Equal(t, "docs", pickedDir(filepicker.ActionOpen, "docs/a.md"))
	assert.Equal(t, ".", pickedDir(filepicker.ActionSave, "a.md"))
	assert.Equal(t, "docs", pickedDir(filepicker.ActionPickFolder, "docs"))
	assert.Equal(t, ".", pickedDir(filepicker.ActionPickFolder, "."))

	b := &Bridge{cfg: Config{FsRoot: "/srv", StartDir: "home"}, fsys: fstest.MapFS{"docs/a.md": {}}}
	assert.Equal(t, "home", b.startDir())
	b.lastDir = "docs"
	assert.Equal(t, "docs", b.startDir())
	b.lastDir = "gone"
	assert.Equal(t, "home", b.startDir())
}

func TestDefaultStartDir_NoHome(t *testing.T) {
	envtest.Set(t, boxerenv.Home, "")
	assert.Equal(t, ".", defaultStartDir("/"))
}

func TestDefaultStartDir_HomeUnderRoot(t *testing.T) {
	envtest.Set(t, boxerenv.Home, "/home/test-user")
	assert.Equal(t, "home/test-user", defaultStartDir("/"))
}

func TestDefaultStartDir_HomeOutsideRoot(t *testing.T) {
	envtest.Set(t, boxerenv.Home, "/somewhere/else")
	// FsRoot "/srv" is unrelated to HOME — relative would start with ".." → fall back to "."
	assert.Equal(t, ".", defaultStartDir("/srv"))
}

func TestPickerOptionsFor_OpRouting(t *testing.T) {
	cases := []struct {
		op        string
		wantMode  filepicker.ModeE
		wantTitle string
	}{
		// Default (unknown op) → ModeOpen + "Open file". Read explicitly
		// shares the default; declaring it makes the read row visible in
		// the test table.
		{op: "", wantMode: filepicker.ModeOpen, wantTitle: "Open file"},
		{op: "read", wantMode: filepicker.ModeOpen, wantTitle: "Open file"},
		{op: "write", wantMode: filepicker.ModeSave, wantTitle: "Save as"},
		{op: "watch", wantMode: filepicker.ModePickFolder, wantTitle: "Pick folder to watch"},
		// Unknown op should fall through to the default rather than
		// erroring or returning an empty title.
		{op: "future-op-tbd", wantMode: filepicker.ModeOpen, wantTitle: "Open file"},
	}
	for _, tc := range cases {
		t.Run("op="+tc.op, func(t *testing.T) {
			gotMode, gotTitle := pickerOptionsFor(tc.op, "")
			assert.Equal(t, tc.wantMode, gotMode)
			assert.Equal(t, tc.wantTitle, gotTitle)
		})
	}
}

func TestPickerOptionsFor_TitleOverrideWins(t *testing.T) {
	// Override replaces the op-derived title regardless of which op was
	// requested. Mode is never overridden — write keeps ModeSave even
	// when the title is custom.
	_, title := pickerOptionsFor("read", "Custom prompt")
	assert.Equal(t, "Custom prompt", title)

	mode, title := pickerOptionsFor("write", "Pick a destination")
	assert.Equal(t, filepicker.ModeSave, mode, "override must not change mode")
	assert.Equal(t, "Pick a destination", title)

	_, title = pickerOptionsFor("watch", "Watch which folder?")
	assert.Equal(t, "Watch which folder?", title)
}

func TestPickerOptionsFor_EmptyOverrideKeepsDefault(t *testing.T) {
	// Empty override means "use the op-derived default" — guards
	// against a regression where startPicker accidentally consumes the
	// empty string as a title.
	_, title := pickerOptionsFor("watch", "")
	assert.Equal(t, "Pick folder to watch", title)
}

func TestSaveFilenameHint(t *testing.T) {
	cases := []struct {
		name string
		mode filepicker.ModeE
		in   string
		want string
	}{
		{"save prefills the suggestion", filepicker.ModeSave, "resultset.structdto", "resultset.structdto"},
		{"save trims surrounding space", filepicker.ModeSave, "  spaced.bin  ", "spaced.bin"},
		{"save strips a directory component", filepicker.ModeSave, "sub/dir/name.x", "name.x"},
		{"save reduces a traversal to its base", filepicker.ModeSave, "../../etc/passwd", "passwd"},
		{"save with empty suggestion prefills nothing", filepicker.ModeSave, "   ", ""},
		{"open never prefills", filepicker.ModeOpen, "resultset.structdto", ""},
		{"pick-folder never prefills", filepicker.ModePickFolder, "resultset.structdto", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, saveFilenameHint(tc.mode, tc.in))
		})
	}
}

// The picker is the grant prompt, so it names the app the grant goes to — a
// request can come from a window other than the one in front. A host's
// TitleOverride changes the wording, never the attribution.
func TestAttributedTitle_NamesTheRequestingApp(t *testing.T) {
	_, title := pickerOptionsFor("read", "")
	assert.Equal(t, "Open file — for Background", attributedTitle(title, "Background"))

	_, title = pickerOptionsFor("write", "Pick a destination")
	assert.Equal(t, "Pick a destination — for Editor", attributedTitle(title, "Editor"))

	assert.Equal(t, "Open file", attributedTitle("Open file", ""), "an unattributed request keeps the plain title")
}

func TestAppName(t *testing.T) {
	manifests := []app.Manifest{
		{Id: "example.test/editor", Display: "Editor"},
		{Id: "example.test/notes", Display: "Notes"},
		{Id: "example.test/fake", Display: "notes "},
		{Id: "example.test/plain"},
	}
	assert.Equal(t, "Editor", appName(manifests, "example.test/editor"))
	assert.Equal(t, "example.test/notes", appName(manifests, "example.test/notes"), "two apps go by this name")
	assert.Equal(t, "example.test/plain", appName(manifests, "example.test/plain"))
	assert.Equal(t, "example.test/unknown", appName(manifests, "example.test/unknown"))
	assert.Empty(t, appName(manifests, ""))
}
