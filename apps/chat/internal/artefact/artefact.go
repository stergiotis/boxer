// Package artefact holds the UI-free domain primitives for the chat artefact:
// revision metadata, chat_* YAML frontmatter stamping/stripping, line diffing,
// revision source classification, and write/ask policy. It must never import
// egui2, bindings, or widgets.
package artefact

import (
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdspan"
)

// ChatPropertyPrefix marks the YAML frontmatter keys the chat manages.
const ChatPropertyPrefix = "chat_"

// ChatProperties lists every frontmatter key the chat manages, so fields that
// become empty are removed cleanly.
var ChatProperties = []string{
	"chat_conversation", "chat_title", "chat_started", "chat_model", "chat_endpoint",
	"chat_run", "chat_app", "chat_window", "chat_task", "chat_keep",
}

// RevSourceE classifies what produced an artefact revision.
type RevSourceE uint8

const (
	RevSourceModel RevSourceE = iota
	// RevSourceRevert is the person making an earlier revision current.
	RevSourceRevert
	// RevSourcePerson is the person changing images or texts in the panel.
	RevSourcePerson
	// RevSourceResume is the head restored from the journal on resume.
	RevSourceResume
)

// Policy is what conversation settings allow the model to do to the artefact.
type Policy struct {
	Write bool
	Ask   bool
}

// Meta describes the chat session stamped into the artefact's frontmatter.
// An empty field removes its corresponding property.
type Meta struct {
	Conversation string
	Title        string
	Started      time.Time
	Model        string
	Endpoint     string
	Run          string
	App          string
	Window       uint64
	Task         string
	Keep         bool
}

// Properties returns the frontmatter key-value map to set and keys to delete.
func (inst Meta) Properties() (set map[string]any, del []string) {
	set = make(map[string]any, len(ChatProperties))
	str := func(k string, v string) {
		if v == "" {
			del = append(del, k)
			return
		}
		set[k] = v
	}
	str("chat_conversation", inst.Conversation)
	str("chat_title", inst.Title)
	if inst.Started.IsZero() {
		del = append(del, "chat_started")
	} else {
		set["chat_started"] = inst.Started.Truncate(time.Second)
	}
	str("chat_model", inst.Model)
	str("chat_endpoint", inst.Endpoint)
	str("chat_run", inst.Run)
	str("chat_app", inst.App)
	if inst.Window == 0 {
		del = append(del, "chat_window")
	} else {
		set["chat_window"] = inst.Window
	}
	str("chat_task", inst.Task)
	set["chat_keep"] = inst.Keep
	return
}

// IsChatProperty reports whether a frontmatter key is managed by the chat.
func IsChatProperty(k string) bool { return strings.HasPrefix(k, ChatPropertyPrefix) }

// StampChat writes the chat's frontmatter properties into text. Reason is
// non-empty when the existing frontmatter is not valid YAML.
func StampChat(text string, m Meta) (out string, reason string) {
	if m.Conversation == "" {
		return text, ""
	}
	set, del := m.Properties()
	b, _, err := mdspan.SetFrontmatter([]byte(text), set, del)
	if err != nil {
		return text, "the frontmatter is not valid YAML, and the chat keeps its chat_* properties there: write the frontmatter as valid YAML"
	}
	return string(b), ""
}

// WithoutChatProperties returns text with chat_* frontmatter keys stripped.
// Text whose frontmatter is not valid YAML is returned unchanged.
func WithoutChatProperties(text string) string {
	b, _, err := mdspan.SetFrontmatter([]byte(text), nil, ChatProperties)
	if err != nil {
		return text
	}
	return string(b)
}

// SplitLines splits text into lines without a trailing empty element after '\n'.
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// ChangedLines returns the 1-based line span of newText that differs from oldText
// by common prefix and suffix.
func ChangedLines(oldText string, newText string) (ls mdspan.LineSpan) {
	a, b := SplitLines(oldText), SplitLines(newText)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	first, last := p+1, len(b)-s
	if last < first {
		last = first
	}
	return mdspan.LineSpan{First: min(first, max(1, len(b))), Last: min(last, max(1, len(b)))}
}
