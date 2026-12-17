package chat

// The artefact's chat properties (ADR-0282 §SD1): the frontmatter keys the
// chat keeps, so the document says which session made it wherever it is
// taken — the conversation id that keys the host's records, the run and
// window, the model, when the conversation started. They are stamped into
// every write before it is shown or committed; the model cannot set,
// change or remove them.

import (
	"time"

	chatart "github.com/stergiotis/boxer/apps/chat/internal/artefact"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdspan"
)

// chatPropertyPrefix marks the properties the chat keeps.
const chatPropertyPrefix = chatart.ChatPropertyPrefix

// artMeta is what the properties say. The render goroutine sets it each
// frame; an empty field removes its property.
type artMeta struct {
	conversation string
	title        string
	started      time.Time
	model        string
	endpoint     string
	run          string
	app          string
	window       uint64
	task         string
	keep         bool
}

func (inst artMeta) domain() chatart.Meta {
	return chatart.Meta{
		Conversation: inst.conversation,
		Title:        inst.title,
		Started:      inst.started,
		Model:        inst.model,
		Endpoint:     inst.endpoint,
		Run:          inst.run,
		App:          inst.app,
		Window:       inst.window,
		Task:         inst.task,
		Keep:         inst.keep,
	}
}

// chatProperties lists every property the chat keeps, so one that became
// empty is removed.
var chatProperties = chatart.ChatProperties

// properties are the meta as frontmatter: what to set, and what to delete.
func (inst artMeta) properties() (set map[string]any, del []string) {
	return inst.domain().Properties()
}

// isChatProperty says whether a frontmatter key is one the chat keeps.
func isChatProperty(k string) bool { return chatart.IsChatProperty(k) }

// stampChat writes the chat's properties into text; reason is set when the
// frontmatter is not valid YAML, which leaves nowhere to write them.
func stampChat(text string, m artMeta) (out string, reason string) {
	return chatart.StampChat(text, m.domain())
}

// withoutChatProperties is text without the properties the chat keeps: what
// the person reads in the Document view and in a diff, where a dozen lines
// the model did not write and cannot change would stand before what it did.
// The Source view and every copy keep them. Text whose frontmatter is not
// valid YAML is returned as it is.
func withoutChatProperties(text string) string {
	return chatart.WithoutChatProperties(text)
}

// splitLines is a text's lines, without the line break that ends it.
func splitLines(s string) []string { return chatart.SplitLines(s) }

// changedLines is the lines of new that differ from old: from the first
// differing line to the last, by common head and tail.
func changedLines(old string, new string) (ls mdspan.LineSpan) {
	return chatart.ChangedLines(old, new)
}

// artMeta is the session as the artefact's properties say it.
func (inst *App) artMeta() (m artMeta) {
	conv := inst.conv
	m = artMeta{conversation: conv.id, title: conv.title, run: inst.runId, window: inst.window, keep: conv.keep,
		app: inst.identity()}
	if !conv.started {
		m.keep = inst.keep
	}
	if conv.startedAt > 0 {
		m.started = time.UnixMilli(conv.startedAt).In(time.Local)
	}
	if mDesc := inst.activeModel(); mDesc.Configured {
		m.model, m.endpoint = mDesc.Model, mDesc.EndpointHost
	}
	if task, _, _ := inst.coord.stateOrNone(); task != "" {
		m.task = task
	}
	return
}
