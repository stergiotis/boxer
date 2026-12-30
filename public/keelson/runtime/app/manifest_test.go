package app

import (
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/observability/eh/eb/ebtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManifest_Validate_OK(t *testing.T) {
	m := Manifest{
		Id:      "org.test.ok",
		Display: "OK",
		Topics:  []TopicT{TopicRuntime},
		Summary: "fixture summary",
		Surface: SurfaceWindowed,
	}
	err := m.Validate()
	require.NoError(t, err)
}

func TestManifest_Validate_Headless_OK(t *testing.T) {
	m := Manifest{
		Id:      "org.test.headless",
		Display: "Headless tool",
		Summary: "Run a fixture in the background",
		Topics:  []TopicT{TopicRuntime},
		Surface: SurfaceHeadless,
	}
	err := m.Validate()
	require.NoError(t, err)
}

// ADR-0352 §SD1: a headless app declares Summary and Topics on
// the same terms as a windowed one, and never a Workingset.
func TestManifest_Validate_Headless_NeedsSummaryAndTopics(t *testing.T) {
	noSummary := Manifest{Id: "org.test.headless", Display: "Headless tool", Topics: []TopicT{TopicRuntime}, Surface: SurfaceHeadless}
	require.ErrorContains(t, noSummary.Validate(), "Summary")
	noTopics := Manifest{Id: "org.test.headless", Display: "Headless tool", Summary: "fixture", Surface: SurfaceHeadless}
	require.ErrorContains(t, noTopics.Validate(), "Topics")
}

func TestManifest_Validate_Headless_WorkingsetRefused(t *testing.T) {
	m := Manifest{
		Id: "org.test.headless", Display: "Headless tool", Summary: "fixture", Topics: []TopicT{TopicRuntime},
		Surface: SurfaceHeadless, LaunchKind: "fixtureKind", Workingset: true,
	}
	require.ErrorContains(t, m.Validate(), "headless")
}

// ADR-0414 §SD3: a window names the services it needs; a service
// names none, and a list names each need once, never the app itself.
func TestManifest_Validate_NeedsServices(t *testing.T) {
	win := func(needs ...AppIdT) Manifest {
		return Manifest{Id: "org.test.win", Display: "W", Summary: "fixture", Topics: []TopicT{TopicRuntime},
			Surface: SurfaceWindowed, NeedsServices: needs}
	}
	require.NoError(t, win("org.test.svc.a", "org.test.svc.b").Validate())
	require.ErrorContains(t, win("org.test.svc.a", "").Validate(), "empty app id")
	require.ErrorContains(t, win("org.test.win").Validate(), "the app itself")
	require.ErrorContains(t, win("org.test.svc.a", "org.test.svc.a").Validate(), "twice")
	svc := Manifest{Id: "org.test.headless", Display: "Headless tool", Summary: "fixture", Topics: []TopicT{TopicRuntime},
		Surface: SurfaceHeadless, NeedsServices: []AppIdT{"org.test.svc.a"}}
	require.ErrorContains(t, svc.Validate(), "headless app cannot declare NeedsServices")
}

func TestManifest_Validate_EmptyId(t *testing.T) {
	m := Manifest{
		Display: "X",
		Surface: SurfaceWindowed,
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty Id")
}

func TestManifest_Validate_EmptyDisplay(t *testing.T) {
	m := Manifest{
		Id:      "org.test.x",
		Surface: SurfaceWindowed,
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty Display")
	assert.Equal(t, "org.test.x", ebtest.Fields(t, err)["id"])
}

func TestManifest_Validate_UnspecifiedSurface(t *testing.T) {
	m := Manifest{
		Id:      "org.test.x",
		Display: "X",
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Surface must be set")
	assert.Equal(t, "org.test.x", ebtest.Fields(t, err)["id"])
}

func TestManifest_Validate_WorkingsetNeedsLaunchKind(t *testing.T) {
	m := Manifest{
		Id:         "org.test.x",
		Display:    "X",
		Surface:    SurfaceWindowed,
		Summary:    "fixture summary",
		Topics:     []TopicT{TopicRuntime},
		Workingset: true,
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Workingset requires a non-empty LaunchKind")
	assert.Equal(t, "org.test.x", ebtest.Fields(t, err)["id"])
}

func TestManifest_Validate_WorkingsetWithLaunchKind_OK(t *testing.T) {
	m := Manifest{
		Id:         "org.test.x",
		Display:    "X",
		Surface:    SurfaceWindowed,
		Summary:    "fixture summary",
		Topics:     []TopicT{TopicRuntime},
		LaunchKind: "xLaunch",
		Workingset: true,
	}
	require.NoError(t, m.Validate())
}

func TestManifest_Validate_LaunchKindWithoutWorkingset_OK(t *testing.T) {
	// Launchable without participating: the common ADR-0135 shape.
	m := Manifest{
		Id:         "org.test.x",
		Display:    "X",
		Surface:    SurfaceWindowed,
		Summary:    "fixture summary",
		Topics:     []TopicT{TopicRuntime},
		LaunchKind: "xLaunch",
	}
	require.NoError(t, m.Validate())
}

func TestLaunchReasonE_String(t *testing.T) {
	cases := map[LaunchReasonE]string{
		LaunchReasonPlain:   "plain",
		LaunchReasonCaller:  "caller",
		LaunchReasonRestore: "restore",
	}
	for r, want := range cases {
		assert.Equal(t, want, r.String(), "for %d", uint8(r))
	}
}

func TestStaticMountContext_LaunchReason_DefaultsPlain(t *testing.T) {
	mc := NewStaticMountContext("org.test.x", zerolog.Nop(), nil, nil, nil)
	assert.Equal(t, LaunchReasonPlain, mc.LaunchReason())
	mc.SetLaunchReason(LaunchReasonRestore)
	assert.Equal(t, LaunchReasonRestore, mc.LaunchReason())
}

func TestManifest_WindowTitle_TitleWins(t *testing.T) {
	m := Manifest{Title: "Hacker News", Display: "HN"}
	assert.Equal(t, "Hacker News", m.WindowTitle())
}

func TestManifest_WindowTitle_DisplayFallback(t *testing.T) {
	m := Manifest{Display: "Regex Explorer"}
	assert.Equal(t, "Regex Explorer", m.WindowTitle())
}

func TestManifest_WindowTitle_IconPrefix(t *testing.T) {
	m := Manifest{Title: "Top", Icon: "📊"}
	assert.Equal(t, "📊 Top", m.WindowTitle())
}

func TestManifest_WindowTitle_IconWithDisplayFallback(t *testing.T) {
	m := Manifest{Display: "HN", Icon: "🗞"}
	assert.Equal(t, "🗞 HN", m.WindowTitle())
}

func TestManifest_WindowTitle_IconOnly(t *testing.T) {
	m := Manifest{Icon: "?"}
	assert.Equal(t, "?", m.WindowTitle())
}

func TestManifest_WindowTitle_Empty(t *testing.T) {
	assert.Equal(t, "", Manifest{}.WindowTitle())
}

func TestSurfaceE_String(t *testing.T) {
	cases := map[SurfaceE]string{
		SurfaceHeadless:    "headless",
		SurfaceWindowed:    "windowed",
		SurfaceUnspecified: "unspecified",
	}
	for s, want := range cases {
		assert.Equal(t, want, s.String(), "for %d", uint8(s))
	}
}

func TestCapDirectionE_String(t *testing.T) {
	cases := map[CapDirectionE]string{
		CapDirectionPub:         "pub",
		CapDirectionSub:         "sub",
		CapDirectionBoth:        "pub+sub",
		CapDirectionUnspecified: "unspecified",
	}
	for d, want := range cases {
		assert.Equal(t, want, d.String(), "for %d", uint8(d))
	}
}

func TestAppIdT_SubjectAlias(t *testing.T) {
	cases := map[AppIdT]string{
		"github.com/stergiotis/boxer/apps/play": "play",
		"github.com/.../apps/widgets":           "widgets",
		"github.com/.../apps/widgets/table":     "table",
		"runtime.broker":                        "runtime_broker",
		"runtime.persist":                       "runtime_persist",
		"play":                                  "play",
		"a-b_c":                                 "a-b_c",
		"weird/name with spaces":                "name_with_spaces",
	}
	for id, want := range cases {
		assert.Equal(t, want, id.DerivedAlias(), "id=%q", id)
	}
}

func TestAllSurfaces_Contents(t *testing.T) {
	assert.Contains(t, AllSurfaces, SurfaceHeadless)
	assert.Contains(t, AllSurfaces, SurfaceWindowed)
	assert.NotContains(t, AllSurfaces, SurfaceUnspecified)
	assert.Len(t, AllSurfaces, 2)
}

// --- ADR-0158 classification ------------------------------------------------

func TestManifest_Validate_WindowedNeedsTopics(t *testing.T) {
	m := Manifest{
		Id:      "org.test.x",
		Display: "X",
		Surface: SurfaceWindowed,
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "declares no Topics")
	assert.Equal(t, "org.test.x", ebtest.Fields(t, err)["id"])
}

func TestManifest_Validate_HeadlessNeedsTopicsToo(t *testing.T) {
	// A headless app is selected to run by a predicate over keelson.apps and
	// shown in the app center, so it declares topics as a windowed app does
	// (ADR-0352 §SD1; before it, ADR-0158 §SD2 exempted it).
	m := Manifest{
		Id:      "org.test.x",
		Display: "X",
		Summary: "fixture",
		Surface: SurfaceHeadless,
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "declares no Topics")
	assert.Equal(t, "headless", ebtest.Fields(t, err)["surface"])
}

func TestManifest_Validate_UnregisteredTopicRefused(t *testing.T) {
	m := Manifest{
		Id:      "org.test.x",
		Display: "X",
		Surface: SurfaceWindowed,
		Summary: "fixture summary",
		Topics:  []TopicT{TopicRuntime, TopicT("nonsense")},
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not in the vocabulary")
	assert.Equal(t, "nonsense", ebtest.Fields(t, err)["topic"])
}

func TestManifest_Validate_InvalidKindRefused(t *testing.T) {
	m := Manifest{
		Id:      "org.test.x",
		Display: "X",
		Surface: SurfaceWindowed,
		Summary: "fixture summary",
		Topics:  []TopicT{TopicRuntime},
		Kind:    KindE(99),
	}
	err := m.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid Kind")
}

func TestManifest_Validate_KeywordsUngoverned(t *testing.T) {
	// ADR-0158 §SD4: keywords are never rendered as structure, so there is
	// no vocabulary for them to violate. Anything goes.
	m := Manifest{
		Id:       "org.test.x",
		Display:  "X",
		Surface:  SurfaceWindowed,
		Summary:  "fixture summary",
		Topics:   []TopicT{TopicRuntime},
		Keywords: []string{"cpu", "HTOP", "not a topic", "runtime"},
	}
	require.NoError(t, m.Validate())
}

func TestTopicT_IsRegistered(t *testing.T) {
	for _, tp := range Topics() {
		assert.True(t, tp.IsRegistered(), "%q is in Topics()", tp)
	}
	assert.False(t, TopicT("").IsRegistered(), "the empty topic is malformed, not uncategorised")
	assert.False(t, TopicT("Runtime").IsRegistered(), "the vocabulary is lowercase")
	assert.False(t, TopicT("nonsense").IsRegistered())
}

func TestParseTopic(t *testing.T) {
	got, ok := ParseTopic("code")
	require.True(t, ok)
	assert.Equal(t, TopicCode, got)

	_, ok = ParseTopic("nonsense")
	assert.False(t, ok, "an unknown token must not synthesise a vocabulary member")
}

func TestKindE_String(t *testing.T) {
	assert.Equal(t, "app", KindApp.String(), "the zero value reads as the common case")
	assert.Equal(t, "applet", KindApplet.String())
	assert.Equal(t, "demo", KindDemo.String())
}

func TestCapPatternsFollowTheSubjectGrammar(t *testing.T) {
	for _, ok := range []string{"runtime.llm.complete", "runtime.task.>", "app.play.event.>", "ext.acme.tiles.fetch"} {
		assert.NoError(t, ValidateCapPattern(ok), ok)
	}
	for _, bad := range []string{
		"", "llm.complete", "*.x", ">",
		"runtime", "runtime.>", "runtime.*", "runtime.*.x", "runtime.llm",
		"app", "app.>", "app.*", "app.*.event", "app.play",
		"ext", "ext.>", "ext.*", "ext.*.x", "ext.acme",
		"_INBOX.>", "_INBOX.abc.1",
		"runtime..x",
	} {
		assert.Error(t, ValidateCapPattern(bad), bad)
	}
	m := Manifest{Id: "x/y", Display: "y", Surface: SurfaceWindowed, Topics: []TopicT{TopicRuntime}, Summary: "does y",
		Caps: []SubjectFilter{{Pattern: "fs.dialog.read", Direction: CapDirectionPub}}}
	assert.Error(t, m.Validate())
}

func TestAddTopicExtendsTheVocabulary(t *testing.T) {
	assert.Error(t, AddTopic(""))
	assert.Error(t, AddTopic("Bad"))
	assert.Error(t, AddTopic(TopicCode), "a topic already in the vocabulary")
	const extra TopicT = "test-extra-topic"
	require.NoError(t, AddTopic(extra))
	assert.True(t, extra.IsRegistered())
	assert.Equal(t, extra, Topics()[len(Topics())-1])
}

// WhenToUse is optional, and when given one line within MaxWhenToUseRunes:
// every request a model is sent carries it.
func TestManifest_Validate_WhenToUseIsBounded(t *testing.T) {
	m := Manifest{Id: "org.test.hint", Display: "Hint", Topics: []TopicT{TopicRuntime}, Summary: "fixture summary", Surface: SurfaceWindowed}
	require.NoError(t, m.Validate(), "an app need not say")
	m.WhenToUse = "Use for what SQL cannot express: fitting models over a query result."
	require.NoError(t, m.Validate())
	for name, bad := range map[string]string{
		"two lines":      "Use for this.\nAnd for that.",
		"trailing space": "Use for this. ",
		"leading space":  " Use for this.",
		"too long":       strings.Repeat("x", MaxWhenToUseRunes+1),
	} {
		m.WhenToUse = bad
		err := m.Validate()
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "invalid WhenToUse", name)
		assert.NotEmpty(t, WhenToUseProblem(bad), name)
	}
	m.WhenToUse = strings.Repeat("é", MaxWhenToUseRunes)
	require.NoError(t, m.Validate(), "the bound counts runes, not bytes")
}

func TestManifest_Validate_HardenedCapAndEnumChecks(t *testing.T) {
	base := func() Manifest {
		return Manifest{
			Id:      "org.test/caps",
			Display: "Caps",
			Topics:  []TopicT{TopicRuntime},
			Summary: "fixture summary",
			Surface: SurfaceWindowed,
		}
	}

	// Bad NATS wildcard syntax in ValidateCapPattern.
	for _, bad := range []string{"runtime", "runtime.>.foo", "runtime.foo*bar", "runtime.foo>"} {
		assert.Error(t, ValidateCapPattern(bad), bad)
	}

	// _INBOX is rejected in Manifest.Validate for every direction (replies use BusReplyI).
	for _, dir := range []CapDirectionE{CapDirectionPub, CapDirectionSub, CapDirectionBoth} {
		m := base()
		m.Caps = []SubjectFilter{{Pattern: "_INBOX.>", Direction: dir}}
		err := m.Validate()
		require.Error(t, err, "direction=%v", dir)
		assert.Contains(t, err.Error(), "_INBOX")
	}

	// Operation subjects are rejected directly by Manifest.Validate.
	m := base()
	m.Caps = []SubjectFilter{{Pattern: "app.caps.1.op.set", Direction: CapDirectionPub}}
	require.ErrorContains(t, m.Validate(), "operation subjects")

	// Cross-app capability targeting another app's alias is rejected.
	m = base()
	m.Caps = []SubjectFilter{{Pattern: "app.other.event.>", Direction: CapDirectionSub}}
	require.ErrorContains(t, m.Validate(), "own alias")

	// Own-alias non-operation app capability is accepted.
	m = base()
	m.Caps = []SubjectFilter{{Pattern: "app.caps.event.>", Direction: CapDirectionSub}}
	require.NoError(t, m.Validate())

	// Out-of-range and unspecified CapDirectionE rejected.
	for _, dir := range []CapDirectionE{CapDirectionUnspecified, CapDirectionE(99)} {
		m = base()
		m.Caps = []SubjectFilter{{Pattern: "runtime.fs.dialog.read", Direction: dir}}
		require.Error(t, m.Validate())
	}

	// Out-of-range SurfaceE rejected.
	m = base()
	m.Surface = SurfaceE(99)
	require.Error(t, m.Validate())
}
