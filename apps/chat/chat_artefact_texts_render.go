package chat

// The Artefact panel's Texts tab (ADR-0422 §SD6): the markdown files the
// person added, each with its size, the file it came from and its lint
// findings, with Add text and Remove. A name is a row that opens: under it,
// the findings the model's lint would report and the text as source.

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdlint"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/listrow"
)

const (
	// textPreviewH bounds the height of a text's source under its row.
	textPreviewH float32 = 320

	tipTextSet    = "The texts are held in memory with this conversation, as the artefact's own text is. The model reads them through a tool and cannot change them; the limits are the chat's."
	tipTextAdd    = "Add a markdown file to the artefact's texts, chosen in the host's file dialog. The artefact keeps the file's text and not its name. From then on the model can read and check it — adding it is your consent to that — and cannot change it. A conversation whose model read it is marked as having read untrusted content."
	tipTextRemove = "Remove this text from the set, as a new revision. An earlier revision keeps it, so a revert brings it back; what the model already read of it stays in the conversation."
)

var (
	atomsTextAdd    = c.Atoms().Text(icons.PhPlus + " Add text").Keep()
	atomsTextRemove = c.Atoms().Text(icons.PhTrash + " Remove").Keep()
)

// textsTabView is the Texts tab's state, the render goroutine's.
type textsTabView struct {
	// shown is the name of the text whose row is open, "" for none; job
	// and findings are built for shownHash.
	shown     string
	shownHash string
	job       typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	findings  []mdlint.Finding
	// lint is the number of findings per text, by hash, counted once.
	lint map[string]int
}

// findingCount is how many lint findings e has; the set's hashes are kept,
// the others dropped.
func (inst *textsTabView) findingCount(set []artText, e artText) int {
	if inst.lint == nil {
		inst.lint = make(map[string]int)
	}
	n, has := inst.lint[e.hash]
	if !has {
		n = len(artLinter.LintSource([]byte(e.text)))
		for hash := range inst.lint {
			if findTextHash(set, hash) < 0 {
				delete(inst.lint, hash)
			}
		}
		inst.lint[e.hash] = n
	}
	return n
}

// open builds what the open row shows of e, once per content.
func (inst *textsTabView) open(e artText) {
	if inst.shownHash == e.hash {
		return
	}
	inst.shownHash = e.hash
	inst.job = codeview.BuildMarkdownLex(e.text)
	inst.findings = artLinter.LintSource([]byte(e.text))
}

// findTextHash is the entry of set whose text has hash, -1 when none has.
func findTextHash(set []artText, hash string) int {
	for i, e := range set {
		if e.hash == hash {
			return i
		}
	}
	return -1
}

// renderTexts is the Texts tab.
func (inst *App) renderTexts(art *artefact) {
	if !art.takesTexts() {
		weak("This conversation was started before texts could be added, and its model has no tool to read one. A new conversation takes them.")
		return
	}
	v := &inst.artView.texts
	set := art.headTexts()
	for range c.HoverText(tipTextSet).KeepIter() {
		weak(strconv.Itoa(len(set)) + " of " + strconv.Itoa(maxTexts) + " texts · each up to " + humanBytes(maxTextBytes) + " · the model reads them, and cannot change them")
	}
	for range c.HoverText(tipTextAdd).KeepIter() {
		if c.Button(inst.ids.PrepareStr("add-text"), atomsTextAdd).Small().SendResp().HasPrimaryClicked() {
			inst.addTextFile(art)
		}
	}
	if len(set) == 0 {
		weak("None. Add a markdown file here for the model to read and check.")
		return
	}
	if findText(set, v.shown) < 0 {
		v.shown, v.shownHash = "", ""
	}
	for i, e := range set {
		for range c.IdScope(inst.ids.PrepareStr("text-" + e.name)) {
			if i > 0 {
				c.Separator().Horizontal().Send()
			}
			if listrow.New(inst.ids.PrepareStr("row"), e.name, v.shown == e.name).Open(v.shown == e.name).
				Below(textOrigin(e) + " · lint: " + plural(v.findingCount(set, e), "finding")).
				Right(plural(e.lines, "line") + " · " + humanBytes(int64(len(e.text)))).SendResp().HasPrimaryClicked() {
				if v.shown == e.name {
					v.shown = ""
				} else {
					v.shown = e.name
				}
			}
			for range c.HoverText(tipTextRemove).KeepIter() {
				if c.Button(inst.ids.PrepareStr("remove"), atomsTextRemove).Small().SendResp().HasPrimaryClicked() {
					name := e.name
					inst.later = append(inst.later, func() { inst.removeText(art, name) })
				}
			}
			if v.shown != e.name {
				continue
			}
			v.open(e)
			renderFindings(v.findings)
			for range c.ScrollArea().Vscroll(true).Hscroll(true).MaxHeight(textPreviewH).KeepIter() {
				c.CodeView(inst.ids.PrepareStr("source"), v.job).Send()
			}
		}
	}
}

func (inst *App) removeText(art *artefact, name string) {
	if _, err := art.removeText(name); err != nil {
		inst.report(sourceArtefact, "text_not_removed", "The text "+name+" was not removed from the artefact.", err)
	}
}

// textOrigin says where a text came from. The file's name is the person's
// to read, here and nowhere else.
func textOrigin(e artText) string {
	if e.fileName == "" {
		return "a file you added"
	}
	return "a file you added: " + e.fileName
}
