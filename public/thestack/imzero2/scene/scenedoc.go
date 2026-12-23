package scene

import (
	"bytes"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene/layoutcheck"
	"gopkg.in/yaml.v3"
)

// DocSuffix is what marks a markdown file as a scene, so a directory can hold
// scenes beside ordinary documents.
const DocSuffix = ".scene.md"

// FormatVersion is the scene format this build reads up to, recorded as
// `format` inside the `scene:` key. A spec without it is format 1. Bump it
// when a scene written for a newer build would not run, or would run
// differently, under an older one.
const FormatVersion = 1

// Spec is a scene's launch: what the frontmatter's `scene:` key holds
// (ADR-0248 §SD3). The document's other frontmatter keys are the repository's
// own (type, audience, status) and are not this package's to read.
type Spec struct {
	// Format is the scene format the document is written in; 0 (absent)
	// reads as 1. Checked before the strict decode, so a scene from a newer
	// build is refused for its format rather than for its first new key.
	Format int `yaml:"format"`
	// Launch is the app alias handed to `imzero2 demo --launch`.
	Launch string `yaml:"launch"`
	// Size is the viewport, "WxH" in logical points. Empty means DefaultSize.
	Size string `yaml:"size"`
	// FPS is the headless host's frame rate; 0 means DefaultFPS.
	FPS int `yaml:"fps"`
	// Env is added to the host's environment: seed variables, focus knobs.
	Env map[string]string `yaml:"env"`
	// SQLEnv names the variable the document's first `sql` fence is passed
	// in. Empty means DefaultSQLEnv.
	SQLEnv string `yaml:"sqlEnv"`
	// Needs lists what the scene requires of the client build; "raster" is
	// the one that exists, implied by any capture.
	Needs []string `yaml:"needs"`
	// Requires lists preconditions by name (§SD6). One that does not hold
	// skips the scene.
	Requires []string `yaml:"requires"`
	// Services lists helpers the runner starts and reaps by name (§SD6).
	Services []string `yaml:"services"`
	// SettleMs is held after the carrier answers and before the first step,
	// for an app that seeds itself asynchronously. 0 means none.
	SettleMs int `yaml:"settleMs"`
	// StepSettleMs is the pause after a step that sets no settleMs of its own.
	// 0 means the runner's default. A scene tuned against one value keeps it
	// here, where a change to the runner's default cannot move it.
	StepSettleMs int `yaml:"stepSettleMs"`
	// Tags classify the scene; KnownTags lists the ones there are. A scene
	// tagged TagSlow runs only when asked for (Options.Slow).
	Tags []string `yaml:"tags"`
	// FallbackFont is a fontconfig family that replaces the CJK fallback
	// face, for a scene whose text needs glyphs the main face and the CJK
	// face both lack (Arabic, say). The host takes one fallback face, so the
	// CJK one is gone for that scene. A family that is not installed skips
	// the scene, as an unmet precondition does.
	FallbackFont string `yaml:"fallbackFont"`
	// Matrix runs the trace once per size and theme it lists; see Matrix.
	Matrix Matrix `yaml:"matrix"`
	// LayoutExceptions excuse layout findings (ADR-0363 M1) the scene means
	// to produce; the invariants themselves know no app.
	LayoutExceptions []layoutcheck.Exception `yaml:"layoutExceptions"`
}

const (
	// TagSlow marks a scene that takes long enough — a timeout it waits
	// out, a long sleep — to be left out of a default run.
	TagSlow = "slow"
	// TagFast marks a scene as fast, which an untagged scene is too.
	TagFast = "fast"
)

// KnownTags are the tags a scene may carry.
var KnownTags = []string{TagSlow, TagFast}

// HasTag reports whether the scene carries tag.
func (inst Spec) HasTag(tag string) bool {
	return slices.Contains(inst.Tags, tag)
}

const (
	DefaultSize   = "1400x1000"
	DefaultFPS    = 30
	DefaultSQLEnv = "BOXER_PLAY_SQL"
)

// Doc is one parsed scene document.
type Doc struct {
	// Name is the file's base name without DocSuffix; captures and logs are
	// named after it.
	Name string
	Path string
	Spec Spec
	// Prose is the document body with its fences removed — the gallery entry.
	Prose string
	// SQL is the first role-less `sql` fence, or empty.
	SQL string
	// Trace is the `jsonl trace` fence as written, for the gallery.
	Trace string
	// Steps is the trace, with the tree sidecar added to every capture.
	Steps []carrierclient.Step
	// treeAdded holds the indices of the steps addTrees changed.
	treeAdded map[int]bool
}

// Dimensions parses Size.
func (inst Spec) Dimensions() (w, h int, err error) {
	size := inst.Size
	if size == "" {
		size = DefaultSize
	}
	ws, hs, ok := strings.Cut(strings.ToLower(size), "x")
	if ok {
		w, _ = strconv.Atoi(ws)
		h, _ = strconv.Atoi(hs)
	}
	if w <= 0 || h <= 0 {
		return 0, 0, eb.Build().Str("size", size).Errorf("scene size must be WxH")
	}
	return w, h, nil
}

// Fence is one fenced block of a document: its info string's first two words
// (language and role) and its text.
type Fence struct {
	Lang string
	Role string
	Text string
	// Unclosed says the document ended inside the fence; Text is what
	// followed its opening line.
	Unclosed bool
}

// SplitDoc separates frontmatter, fences and prose. Fences open with three
// backticks at the start of a line and close with a bare three-backtick line,
// which is the applet book's rule too. A fence the document ends inside is
// returned with Unclosed set. It is exported for documents that
// share the scene document's shape.
func SplitDoc(src []byte) (front []byte, fences []Fence, prose string) {
	lines := strings.Split(string(src), "\n")
	i := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for j := 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "---" {
				front = []byte(strings.Join(lines[1:j], "\n"))
				i = j + 1
				break
			}
		}
	}
	var cur *Fence
	var body, text []string
	for ; i < len(lines); i++ {
		line := lines[i]
		switch {
		case cur == nil && strings.HasPrefix(line, "```"):
			info := strings.Fields(strings.TrimPrefix(line, "```"))
			cur = &Fence{}
			if len(info) > 0 {
				cur.Lang = info[0]
			}
			if len(info) > 1 {
				cur.Role = info[1]
			}
			body = body[:0]
		case cur != nil && strings.TrimSpace(line) == "```":
			cur.Text = strings.Join(body, "\n")
			fences = append(fences, *cur)
			cur = nil
		case cur != nil:
			body = append(body, line)
		case strings.HasPrefix(line, "> **Status:"):
			// The repository's draft banner: required of the file, and noise
			// in a gallery entry.
		default:
			text = append(text, line)
		}
	}
	if cur != nil {
		cur.Text, cur.Unclosed = strings.Join(body, "\n"), true
		fences = append(fences, *cur)
	}
	return front, fences, strings.TrimSpace(strings.Join(text, "\n"))
}

// checkFormat refuses a spec in a format this build does not read. It reads
// `format` alone, without strictness.
func checkFormat(spec *yaml.Node) (err error) {
	var f struct {
		Format any `yaml:"format"`
	}
	if err = spec.Decode(&f); err != nil {
		return
	}
	n := 1
	switch t := f.Format.(type) {
	case nil:
	case int:
		n = t
	default:
		return eh.Errorf("the scene's format is not a whole number")
	}
	if n < 1 {
		return eb.Build().Int("format", n).Errorf("the scene's format is not a positive number")
	}
	if n > FormatVersion {
		return eb.Build().Int("format", n).Int("reads", FormatVersion).
			Errorf("the scene was written for a newer boxer, in a format this build does not read")
	}
	return
}

// ParseDoc parses one scene document.
func ParseDoc(path string, src []byte) (doc *Doc, err error) {
	base := filepath.Base(path)
	if !strings.HasSuffix(base, DocSuffix) {
		return nil, eb.Build().Str("path", path).Errorf("a scene document is named *" + DocSuffix)
	}
	doc = &Doc{Name: strings.TrimSuffix(base, DocSuffix), Path: path}
	front, fences, prose := SplitDoc(src)
	doc.Prose = prose
	if front == nil {
		return nil, eb.Build().Str("path", path).Errorf("scene document has no frontmatter")
	}
	var fm struct {
		Scene yaml.Node `yaml:"scene"`
	}
	if err = yaml.Unmarshal(front, &fm); err != nil {
		return nil, eb.Build().Str("path", path).Errorf("unable to parse the frontmatter: %w", err)
	}
	if fm.Scene.Kind == 0 {
		return nil, eb.Build().Str("path", path).Errorf("frontmatter has no `scene:` key")
	}
	// Strict inside `scene:` only: a misspelt launch key should not silently
	// launch the default, and the keys outside it are not this parser's.
	var raw bytes.Buffer
	enc := yaml.NewEncoder(&raw)
	if err = enc.Encode(&fm.Scene); err == nil {
		err = enc.Close()
	}
	if err != nil {
		return nil, eh.Errorf("unable to re-encode the scene spec: %w", err)
	}
	if err = checkFormat(&fm.Scene); err != nil {
		return nil, eb.Build().Str("path", path).Errorf("scene spec: %w", err)
	}
	dec := yaml.NewDecoder(&raw)
	dec.KnownFields(true)
	if err = dec.Decode(&doc.Spec); err != nil {
		return nil, eb.Build().Str("path", path).Errorf("unable to parse the `scene:` spec: %w", err)
	}
	if doc.Spec.Launch == "" {
		return nil, eb.Build().Str("path", path).Errorf("scene spec needs `launch`")
	}
	if _, _, err = doc.Spec.Dimensions(); err != nil {
		return nil, err
	}
	for _, tag := range doc.Spec.Tags {
		if !slices.Contains(KnownTags, tag) {
			return nil, eb.Build().Str("path", path).Str("tag", tag).Str("known", strings.Join(KnownTags, ", ")).Errorf("unknown scene tag")
		}
	}
	if doc.Spec.HasTag(TagSlow) && doc.Spec.HasTag(TagFast) {
		return nil, eb.Build().Str("path", path).Errorf("a scene is tagged slow or fast, not both")
	}
	if err = doc.Spec.validateLayout(); err != nil {
		return nil, eb.Build().Str("path", path).Errorf("unable to accept the scene's matrix or layout exceptions: %w", err)
	}
	for _, f := range fences {
		switch {
		case f.Unclosed:
			// Read as prose, a trace fence left open would run nothing and
			// pass.
			return nil, eb.Build().Str("path", path).Str("fence", strings.TrimSpace(f.Lang+" "+f.Role)).Errorf("a fence is not closed by a bare ``` line")
		case f.Lang == "sql" && f.Role == "" && doc.SQL == "":
			doc.SQL = strings.TrimSpace(f.Text)
		case f.Lang == "jsonl" && f.Role == "trace":
			if doc.Trace != "" {
				return nil, eb.Build().Str("path", path).Errorf("more than one `jsonl trace` fence")
			}
			doc.Trace = strings.TrimSpace(f.Text)
		}
	}
	if doc.Trace == "" {
		// A scene with no trace is a picture of the launch state.
		doc.Steps = []carrierclient.Step{{Do: "capture", Text: doc.Name}}
		doc.addTrees()
		return doc, nil
	}
	if doc.Steps, err = carrierclient.ParseTrace(strings.NewReader(doc.Trace)); err != nil {
		return nil, eb.Build().Str("path", path).Errorf("unable to parse the trace fence: %w", err)
	}
	doc.addTrees()
	return doc, nil
}

// addTrees makes every capture write the tree, whether its step asks or not: a
// capture without one is a screen the layout checks never look at. It keeps
// which steps did not ask, since a finding in their captures is reported and
// fails nothing ([CheckLayout]).
func (inst *Doc) addTrees() {
	for i, st := range inst.Steps {
		if st.Do == "capture" && st.Text != "" && !slices.Contains(st.Sidecars, carrierclient.SidecarTree) {
			inst.Steps[i].Sidecars = append(slices.Clone(st.Sidecars), carrierclient.SidecarTree)
			if inst.treeAdded == nil {
				inst.treeAdded = make(map[int]bool, 4)
			}
			inst.treeAdded[i] = true
		}
	}
}

// Captures lists the file names (without extension) the scene's trace writes.
func (inst *Doc) Captures() (names []string) {
	for _, st := range inst.Steps {
		if st.Do == "capture" && st.Text != "" {
			names = append(names, st.Text)
		}
	}
	return names
}

// CaptureFiles lists every file the scene's trace writes, relative to the
// output directory: each capture's PNG and then the sidecars its step asks
// for (ADR-0266 (proposed) §SD5), in trace order.
func (inst *Doc) CaptureFiles() (files []CaptureFile) {
	for _, st := range inst.Steps {
		if st.Do != "capture" || st.Text == "" {
			continue
		}
		f := CaptureFile{PNG: carrierclient.SidecarFile(st.Text, "")}
		for _, sc := range st.Sidecars {
			f.Sidecars = append(f.Sidecars, carrierclient.SidecarFile(st.Text, sc))
		}
		files = append(files, f)
	}
	return files
}

// CaptureFile is one capture's PNG and the sidecar files written beside it.
type CaptureFile struct {
	PNG      string
	Sidecars []string
}

// Title is the document's first heading, or its name when it has none.
func (inst *Doc) Title() string {
	for _, line := range strings.Split(inst.Prose, "\n") {
		if t, ok := strings.CutPrefix(line, "# "); ok {
			return strings.TrimSpace(t)
		}
	}
	return inst.Name
}
