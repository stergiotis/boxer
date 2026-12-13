package chat

// Texts beside the artefact (ADR-0422): markdown files the person adds in
// the panel, which the model lists, reads and lints through tools and
// cannot change. The set is carried by the artefact's revisions, as the
// images are, so a revert, a rewind and a branch treat a text as they treat
// an image. An entry holds its text: the document's own text lives in
// memory with the conversation too, and an entry is never changed in
// place, so revisions share it.
//
// What the set keeps of a file is its text as UTF-8 with LF line ends. The
// chat names it; the file's own name is the person's to read in the panel.

import (
	"bytes"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdspan"
)

// The ceilings of the set (ADR-0422 §SD2): the bytes of one text, and the
// names a revision's set may hold.
const (
	maxTextBytes = 1 << 20
	maxTexts     = 16
)

// A name of the set is text-<n>.md: nothing an image of the set is named,
// and not the export's own artefact.md.
const (
	stemText = "text-"
	extText  = ".md"
)

// SampleTextSeed adds a sample text to a new window's artefact, as a file
// the person added (ADR-0009 seed variable): a scene cannot reach a fixture
// through the host's file dialog.
var SampleTextSeed = env.NewBool(env.Spec{
	Name:        "BOXER_CHAT_SAMPLE_TEXT",
	Default:     "false",
	Description: "add a sample markdown text to the artefact of a new chat window, as a file the person added would be (ADR-0422); needs BOXER_CHAT_ARTEFACT; for scenes and demos",
	Category:    env.CategoryE("boxer-chat"),
})

// sampleText is the seed's text: a note with a heading that skips a level
// and a link to a heading it does not have, so the lint has findings.
const sampleText = "---\ntags: [meeting]\n---\n# Site visit\n\nNotes from the visit, see [[#Follow up]].\n\n### Open points\n\n- the north gate #access\n- [the plan](#plan)\n"

// artText is one name in the set, with its text.
type artText struct {
	name string
	// hash is the digest of text, as an image's is of its bytes.
	hash  string
	text  string
	lines int
	// fileName is the name of the file it was read from, for the person in
	// the panel. It goes no further: not to the model, the journal or an
	// export (ADR-0422 §SD2).
	fileName string
}

// errTextBudget is a text the set's ceilings refuse.
type errTextBudget struct {
	what        string
	used, limit int64
}

func (inst errTextBudget) Error() string {
	if inst.what == "bytes" {
		return "the file has " + strconv.FormatInt(inst.used, 10) + " bytes, more than the " + strconv.FormatInt(inst.limit, 10) + " a text may have"
	}
	return "the artefact holds " + strconv.FormatInt(inst.limit, 10) + " texts, the most it may; remove one first"
}

// normaliseText is a file's text as the set keeps it: UTF-8 without a
// byte-order mark, line ends as LF. What is not text, an empty file and one
// past the ceiling are refused.
func normaliseText(data []byte) (text string, err error) {
	if len(data) > maxTextBytes {
		return "", errTextBudget{what: "bytes", used: int64(len(data)), limit: maxTextBytes}
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", eb.Build().Errorf("not a text: the file is not UTF-8")
	}
	text = strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	if strings.TrimSpace(text) == "" {
		return "", eb.Build().Errorf("the file is empty")
	}
	return text, nil
}

// takesTexts says whether the conversation's artefact takes texts.
func (inst *artefact) takesTexts() bool {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return !inst.noTexts
}

// setTakesTexts is what a resume read from the run's row.
func (inst *artefact) setTakesTexts(on bool) {
	inst.mu.Lock()
	inst.noTexts = !on
	inst.mu.Unlock()
}

// errNoTexts is a text added to a conversation that takes none.
const errNoTexts = "this conversation was started before texts could be added, and its model has no tool to read one; a new conversation takes them"

// textsFingerprint folds the texts' tools into a run's fingerprint, only
// for a run whose artefact takes texts: a run written before them keeps
// the fingerprint it has, and resumes without them (ADR-0422 §SD3).
func textsFingerprint(run string) string {
	h := blake3.New(32, nil)
	parts := []string{"run", run, "texts", strconv.Itoa(maxTexts), strconv.Itoa(maxTextBytes), strconv.Itoa(maxTextResult), strconv.Itoa(maxTextLine)}
	for i := range coordinatorTools {
		if spec := &coordinatorTools[i]; spec.group == toolGroupTextRead {
			parts = append(parts, spec.name, string(spec.params), spec.description)
		}
	}
	for _, s := range parts {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// headTexts is the current revision's set of texts. The entries are shared
// with the revision and are not to be changed.
func (inst *artefact) headTexts() []artText {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.headTextsLocked()
}

func (inst *artefact) headTextsLocked() []artText {
	if len(inst.revs) == 0 {
		return nil
	}
	return inst.revs[len(inst.revs)-1].texts
}

// textsLocked is revision n's set of texts.
func (inst *artefact) textsLocked(n int) []artText {
	for _, r := range inst.revs {
		if r.n == n {
			return r.texts
		}
	}
	return nil
}

// findText is the entry named name in set, -1 when none is.
func findText(set []artText, name string) int {
	for i, e := range set {
		if e.name == name {
			return i
		}
	}
	return -1
}

// textName is the next free text-<n>.md.
func textName(set []artText) string {
	for k := 1; ; k++ {
		if n := stemText + strconv.Itoa(k) + extText; findText(set, n) < 0 {
			return n
		}
	}
}

// addText is the person adding a text file in the panel, as a revision of
// its own (ADR-0422 §SD1): fileName is the file's name, kept for the panel
// alone. Like their adding an image it waits for no proposal: one that is
// waiting is decided first. What is not text, an empty file and one past a
// ceiling are refused and change nothing.
func (inst *artefact) addText(data []byte, fileName string) (name string, n int, err error) {
	text, err := normaliseText(data)
	if err != nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.noTexts {
		return "", 0, eb.Build().Errorf(errNoTexts)
	}
	if inst.proposal != nil {
		return "", 0, eb.Build().Errorf("a proposed change is waiting: accept or reject it first")
	}
	set := inst.headTextsLocked()
	if len(set) >= maxTexts {
		return "", 0, errTextBudget{what: "names", used: int64(len(set) + 1), limit: maxTexts}
	}
	name = textName(set)
	next := append(append(make([]artText, 0, len(set)+1), set...), artText{name: name, hash: imageHash([]byte(text)), text: text,
		lines: mdspan.NewLineIndex([]byte(text)).Count(), fileName: fileName})
	n = inst.personRevisionLocked(next, "+ "+name)
	return
}

// removeText is the person removing a text in the panel, as a revision of
// its own. An earlier revision keeps the text, so a revert brings it back.
func (inst *artefact) removeText(name string) (n int, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.proposal != nil {
		return 0, eb.Build().Errorf("a proposed change is waiting: accept or reject it first")
	}
	set := inst.headTextsLocked()
	i := findText(set, name)
	if i < 0 {
		return 0, eb.Build().Str("name", name).Errorf("no such text")
	}
	next := append(append(make([]artText, 0, len(set)-1), set[:i]...), set[i+1:]...)
	return inst.personRevisionLocked(next, "− "+name), nil
}

// personRevisionLocked makes texts the head's set, as a revision of the
// person's whose document and images are the head's.
func (inst *artefact) personRevisionLocked(texts []artText, note string) (n int) {
	_, text := inst.headLocked()
	n = inst.nextLocked()
	inst.revs = append(inst.revs, artRevision{n: n, text: text, source: revSourcePerson, atMs: time.Now().UnixMilli(),
		images: append([]artImage(nil), inst.headImagesLocked()...), ownImages: true, texts: texts, ownTexts: true, textNote: note})
	inst.gcLocked()
	return
}
