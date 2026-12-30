package chat

import (
	"embed"
	"slices"

	"github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/externaledit"
	"github.com/stergiotis/boxer/public/keelson/runtime/fsbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/keelsonquery"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providersgui"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
)

// ManifestId is this app's identity — its Go import path (ADR-0026 id rule).
const ManifestId app.AppIdT = "github.com/stergiotis/boxer/apps/chat"

// helpFS embeds the inline help (apps/chat/help/*.md), indexed by the help
// library and shown by the HelpHost on F1, and served to a model by
// read_help (ADR-0047).
//
//go:embed help/*.md
var helpFS embed.FS

// manifest declares the grants the chat uses (ADR-0265 §SD1): the
// app sends text to the host's model and may ask for its conversations to
// be kept; it reads nothing back. With Apps on it works in shared windows,
// and on request it publishes its statistics and opens play on them, on a
// code block's SQL, or on a failed call's record, opens mdedit on the
// conversation, and copies a message to the clipboard.
var manifest = app.Manifest{
	Id:           ManifestId,
	Version:      "0.1.0",
	Display:      "Chat",
	Title:        "Chat",
	Summary:      "Talk to a model, work across shared windows and draft markdown artefacts",
	Icon:         icons.PhChatCenteredDots,
	Topics:       []app.TopicT{app.TopicData},
	Keywords:     []string{"chat", "llm", "model", "conversation", "assistant"},
	Kind:         app.KindApp,
	Surface:      app.SurfaceWindowed,
	Maturity:     app.MaturityCore,
	SurfaceHints: app.SurfaceHints{PreferredWidth: chatWindowWidth, PreferredHeight: 720},
	// LaunchKind takes a question another app hands over (launchcfg,
	// ADR-0430).
	LaunchKind: launchcfg.Kind,
	// The turn's state, for an agent that shares this window (ADR-0269).
	Operations: ops.Catalog(),
	Help:       help.MustSub(helpFS, "help"),
	// The roster's titles, one key per conversation under the prefix
	// (chat_roster.go). Declared here so the host injects the persist cap;
	// without it every write the window makes is refused at the bus. The
	// Simple view's key, "simple-view", is retired (ADR-0404 §SD7): nothing
	// reads or writes it, and a value kept under it stays in the app-state
	// manager until deleted there (ADR-0185).
	PersistedKeys: []string{titleStorePrefix},
	Caps: slices.Concat(
		llm.ClientCaps("chat: send the conversation to the host's model"),
		llm.LaneEventCaps("chat: say when the lane a conversation is on stops answering, and when it answers again (ADR-0428)"),
		llm.RetainCaps("chat: keep the conversation on boxer.facts where the host's BOXER_LLM_RETAIN allows (ADR-0264)"),
		// The coordinator (ADR-0269): the model works in windows the person
		// shares, each call checked by the host's dispatcher. The person
		// registers the app as a coordinator (BOXER_AGENT_COORDINATORS).
		agent.ClientCaps(ManifestId, "chat: work in windows the person shares with the model"),
		// The run journal (ADR-0308): the conversation's only input, written
		// before each act through the host's service.
		agentrun.ClientCaps("chat: write and read the conversation's run journal"),
		// The model's questions also wait in the host's queue, answered
		// there or in the window (ADR-0324).
		attention.ClientCaps("chat: put the model's questions in the person's queue"),
		// Chain heads to the anchor store at each turn's end (ADR-0314).
		headstore.ClientCaps("chat: anchor the journal's chain heads"),
		// The turn and the one-shot jobs are keelson tasks (ADR-0322,
		// proposed): the task monitor shows and cancels them, and the
		// window's drain waits for them.
		task.ProducerCaps(),
		// The desktop as data (ADR-0276 §SD2): every window's state and the
		// work area, for the coordinator's query_windows.
		keelsonquery.ClientCaps(providersgui.TableWindows, providersgui.TableDesktop),
		// The conversation's grants and calls, for the Analytics panel's
		// agent surface (ADR-0283 §SD2).
		keelsonquery.ClientCaps(agent.TableGrants, agent.TableActions),
		// The draft handed to the host's editor app, each save taken back;
		// the window open is declared below.
		externaledit.ClientCaps("chat: hand the draft to the host's editor app and take each save back")[:3],
		// The conversation's stops are statements over its own run, checked
		// in the host's local SQL worker (ADR-0370).
		StopsCaps(),
		[]app.SubjectFilter{
			adhocdata.PublishCap("chat: publish the window's token and answer statistics and its agent surface as ad-hoc datasets for Open in play (ADR-0240)"),
			windowopen.OpenCap("chat: Open in play — a play window on the statistics, a reply's SQL or a failed call's record — Open in mdedit on the conversation, and Open in trail viewer on the conversation (ADR-0135, ADR-0350)"),
			windowopen.RaiseCap("chat: the roster's Raise brings the chat window that holds a conversation to the front"),
			applink.FollowCap("chat: follow a boxer: link clicked in a message or the artefact, naming who wrote it (ADR-0409)"),
			applink.DescribeCap("chat: read_link, and the hover of a link in a message or the artefact (ADR-0409)"),
			clipboardbroker.WriteCap("chat: copy a message, a code block or a failure's details to the clipboard"),
			fsbroker.DialogReadCap("chat: Add image and Add text — the system file picker chooses one PNG or JPEG file, or one markdown file, which is read once through the handle the reply carries, into the artefact's images or texts (ADR-0385, ADR-0422)"),
			{Pattern: ladingpublish.Subject(exportMountTag), Direction: app.CapDirectionPub,
				Reason: "chat: export the artefact and its screenshots to the lading store, under the chat's mount tag (ADR-0342)"},
		},
	),
}

// DraftSeed puts text in the composer of a new window (ADR-0009 seed
// variable, play's BOXER_PLAY_SQL shape): a headless scene cannot focus an
// empty unnamed text input, so it seeds the draft and presses Send.
var DraftSeed = env.NewString(env.Spec{
	Name:        "BOXER_CHAT_DRAFT",
	Description: "text in the chat app's composer when a window opens; for scenes and demos",
	Category:    env.CategoryE("boxer-chat"),
})

// AppsSeed turns Apps on in a new window (ADR-0009 seed variable): the
// model may then ask the person for windows to work in. A chat the person
// registered as a coordinator starts with Apps on without it.
var AppsSeed = env.NewBool(env.Spec{
	Name:        "BOXER_CHAT_APPS",
	Default:     "false",
	Description: "turn on Apps in a new chat window: the model may ask the person for windows to work in (ADR-0269); a chat listed in BOXER_AGENT_COORDINATORS starts with Apps on anyway",
	Category:    env.CategoryE("boxer-chat"),
})

// registeredCoordinator says the person registered the chat as a
// coordinator (BOXER_AGENT_COORDINATORS) — the intent Apps serves, so a new
// window starts with it on.
func registeredCoordinator() (yes bool) {
	for _, n := range agent.ParseCoordinators(agent.CoordinatorsEnv.Get()) {
		if n == string(ManifestId) || n == app.AliasOf(ManifestId) {
			return true
		}
	}
	// A coordinators predicate is evaluated at boot (ADR-0364, proposed)
	// and held by the registry.
	return app.DefaultRegistry.Coordinator(ManifestId)
}

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = newApp()
		return
	})
}
