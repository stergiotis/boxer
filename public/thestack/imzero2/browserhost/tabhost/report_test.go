package tabhost

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/audioout"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
)

func reportManifest(id app.AppIdT, caps ...app.SubjectFilter) (m app.Manifest) {
	return app.Manifest{Id: id, Version: "0.1.0", Display: string(id), Topics: []app.TopicT{app.TopicRuntime},
		Summary: "fixture", Surface: app.SurfaceWindowed, Caps: caps}
}

// With no in-tab services every declared subject is a gap, the basemap's is
// answered in the tab, and an app that declares nothing is listed with none.
func TestReportListsGapsAndAnswered(t *testing.T) {
	reg := app.NewRegistry()
	add := func(m app.Manifest) {
		require.NoError(t, reg.RegisterFactory(m, func() (a app.AppI, err error) {
			return app.NewLegacyFuncApp(m, func() (e error) { return })
		}))
	}
	add(reportManifest("org.test.b", app.SubjectFilter{Pattern: "runtime.llm.*", Direction: app.CapDirectionPub, Reason: "ask the model"}))
	add(reportManifest("org.test.a", append(basemap.ClientCaps("tiles"),
		app.SubjectFilter{Pattern: "runtime.fs.dialog.read", Direction: app.CapDirectionPub, Reason: "open a file"})...))
	add(reportManifest("org.test.c"))

	rep := Report(reg, Services{})
	require.Equal(t, []string{"org.test.a", "org.test.b", "org.test.c"}, rep.Apps)
	require.Len(t, rep.Gaps, 2)
	require.Equal(t, Gap{App: "org.test.a", Pattern: "runtime.fs.dialog.read", Direction: "pub", Reason: "open a file"}, rep.Gaps[0])
	require.Equal(t, "org.test.b", rep.Gaps[1].App)
	require.Len(t, rep.Answered, 1)
	require.Equal(t, basemap.ClientCaps("")[0].Pattern, rep.Answered[0].Pattern)
}

// A service the options turn on claims its subject: the report then lists it
// neither as a gap nor as answered by other means.
func TestServicesServeTheirSubjects(t *testing.T) {
	if (Services{}).serves(audioout.SubjectOpen) {
		t.Fatal("a tab without the audio-output service does not serve runtime.audio.out.open")
	}
	if !(Services{AudioOut: true}).serves(audioout.SubjectOpen) {
		t.Fatal("a tab with the audio-output service serves runtime.audio.out.open")
	}
	if (Services{AudioOut: true}).serves("runtime.fs.dialog.read") {
		t.Fatal("the audio-output service serves nothing else")
	}
	for _, subject := range []string{"runtime.fs.dialog.read", "runtime.fs.dialog.write", "runtime.fs.handle.0123.read", "runtime.fs.appdata.read"} {
		if (Services{}).serves(subject) || !(Services{Files: true}).serves(subject) {
			t.Fatalf("the file service, and nothing else, serves %s", subject)
		}
	}
	for _, subject := range []string{clipboardbroker.SubjectWrite, clipboardbroker.SubjectResolve} {
		if (Services{Files: true, AudioOut: true}).serves(subject) || !(Services{Clipboard: true}).serves(subject) {
			t.Fatalf("the clipboard service, and nothing else, serves %s", subject)
		}
	}
	if (Services{Clipboard: true}).serves("runtime.fs.dialog.read") || (Services{Files: true}).serves("runtime.clipboardx") {
		t.Fatal("a service serves its own subjects only")
	}
}
