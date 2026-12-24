package chat

import (
	"embed"
	"strings"
	"sync"

	chatharness "github.com/stergiotis/boxer/apps/chat/internal/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/promptbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// The chat's prompt book (ADR-0310 §SD6 and §SD11): every
// word the host puts in the model's context on its own account is a
// document under prompts/, one section each — the system prompt's parts in
// the order the model reads them, and the notes the host adds mid-turn,
// which are volatile and never part of the stable head. The book is
// registered with promptbook, so keelson('llm_prompts') lists it; the chat
// reads it from the embedded corpus itself, so the sections are there
// before any init runs. The rendered sections and the tool registry hash
// to one fingerprint, promptFingerprint, which the profile's fingerprint
// folds in (chat_profile.go) and every run row and call row carries
// (ADR-0308 §SD3, ADR-0310 §SD7).

//go:embed prompts
var promptsFS embed.FS

// promptBookId names the book; keelson('llm_calls').purpose joins it as
// `chat/<slug>`.
const promptBookId = "chat"

func init() {
	registration.Fail("promptbook.Register", promptbook.Register(promptBookId, help.MustSub(promptsFS, "prompts")))
}

// promptSection is one section of the system prompt, and which
// conversations carry it.
type promptSection struct {
	slug string
	when func(apps bool, questions bool, artefact bool) bool
}

// promptSections are the system prompt's sections in the order the model
// reads them; promptNotes the volatile sections, last.
var (
	promptSections = []promptSection{
		{slug: "coordinator", when: func(apps bool, _ bool, _ bool) bool { return apps }},
		{slug: "citations", when: func(apps bool, _ bool, _ bool) bool { return apps }},
		{slug: "questions", when: func(_ bool, questions bool, _ bool) bool { return questions }},
		{slug: "artefact", when: func(_ bool, _ bool, artefact bool) bool { return artefact }},
	}
	promptNotes = []string{"rounds-low", "last-round", "unattended", "summariser", "summariser-parts"}
)

// chatPrompts parses the embedded book once: slug to body. A document that
// does not parse is a programming error the corpus gate test catches.
var chatPrompts = sync.OnceValue(func() (texts map[string]string) {
	defs, errs := promptbook.ParseBook(promptBookId, help.MustSub(promptsFS, "prompts"))
	if len(errs) > 0 {
		panic("chat: the prompt book does not parse: " + errs[0].Error())
	}
	texts = make(map[string]string, len(defs))
	for _, d := range defs {
		texts[d.Slug] = d.System
	}
	return
})

// promptText is the book's section by slug.
func promptText(slug string) (s string) {
	s, ok := chatPrompts()[slug]
	if !ok {
		panic("chat: no prompt section " + slug)
	}
	return
}

// The notes the host adds to the model's context mid-turn.
var (
	// roundsLowNote is the host's word to the model a few rounds before
	// the last (configureRoundsLow).
	roundsLowNote = promptText("rounds-low")
	// lastRoundNote is the host's word to the model on the last round.
	lastRoundNote = promptText("last-round")
	// unattendedNote tells the model the host granted access in the
	// person's place (ADR-0298): what fits the settings is approved at
	// once, and what is left to the person may wait for hours.
	unattendedNote = promptText("unattended")
	// summariserNote is the host's instruction to the summariser when a
	// conversation is compacted (ADR-0316).
	summariserNote = promptText("summariser")
	// summariserPartsNote is the system message of a multi-part compaction
	// call when the history exceeds the lane's context window (ADR-0428 §SD5).
	summariserPartsNote = promptText("summariser-parts")
	// coordinatorPrompt is the system message of a conversation with Apps
	// on.
	coordinatorPrompt = promptText("coordinator")
)

// systemPrompt is the first message of a conversation with Apps or
// Questions on.
func systemPrompt(apps bool, questions bool) (s string) {
	return systemPromptOf(apps, questions, false)
}

// systemPromptOf is the first message of a conversation with Apps,
// Questions or the artefact on: each one's section, in the book's order.
func systemPromptOf(apps bool, questions bool, artefact bool) (s string) {
	parts := make([]string, 0, len(promptSections))
	for _, sec := range promptSections {
		if sec.when(apps, questions, artefact) {
			parts = append(parts, promptText(sec.slug))
		}
	}
	return strings.Join(parts, "\n\n")
}

// promptFingerprint is the prose digest of the host's own words to the model:
// every section and note of the prompt book in declared order and every tool
// of the registry (name, description, and schema). Recorded for audit and
// resume notice, separate from the structural compatibility key so prose
// edits never strand saved conversations (ADR-0308/ADR-0310 Update).
func promptFingerprint() string {
	sections := make([]string, 0, len(promptSections)+len(promptNotes))
	for _, sec := range promptSections {
		sections = append(sections, sec.slug)
	}
	sections = append(sections, promptNotes...)
	tools := make([]openaichat.Tool, 0, len(coordinatorTools))
	for i := range coordinatorTools {
		tools = append(tools, coordinatorTools[i].tool())
	}
	return fingerprintOf(sections, promptText, tools)
}

// fingerprintOf is promptFingerprint over the given sections and tools.
func fingerprintOf(sections []string, text func(slug string) string, tools []openaichat.Tool) string {
	return chatharness.FingerprintOf(sections, text, tools)
}
