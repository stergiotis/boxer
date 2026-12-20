package carrierclient

import (
	"bufio"
	"encoding/json/v2"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// trace.go runs a recorded or hand-written interaction against a headless host.
//
// The step vocabulary is ADR-0127 §SD2's, reused verbatim so one trace format
// serves both executors: that ADR's replayer drives the desktop host over the
// inspection seam, this one drives a headless host over the carrier, and a
// trace should not care which it is pointed at. The anchor fields are §SD4's
// ladder — an exact node id first, a name and role next, a position last.
//
// The file is JSON Lines: one step per line, `#` and blank lines ignored, so a
// trace stays diffable and a reviewer can read it without tooling.

// Step is one line of a trace.
type Step struct {
	// Do is the verb: click, hover, drag, type, set_value, focus,
	// scroll_into_view, key, scroll, wait, read, expect, tree, capture,
	// cadence, resize, note, sleep.
	Do string `json:"do"`

	// Anchor (ADR-0127 §SD4). Id wins; then name/contains plus role; nth
	// disambiguates. Absent for verbs that target no widget.
	//
	// value / valueContains match the accessible value rather than the name,
	// which is the only way to reach static text: egui leaves a Label's name
	// empty and puts the text in the value. See [Locator].
	ID            uint64 `json:"id,omitempty"`
	Name          string `json:"name,omitempty"`
	Contains      string `json:"contains,omitempty"`
	Value         string `json:"value,omitempty"`
	ValueContains string `json:"valueContains,omitempty"`
	Role          string `json:"role,omitempty"`
	Nth           *int   `json:"nth,omitempty"`

	// Text carries the payload of `type`, `set_value`, `key` and `capture`
	// (the capture's file name) and the prose of `note`.
	Text string `json:"text,omitempty"`

	// X, Y are the last-rung coordinate target, for painter-only widgets that
	// have no node. Also the scroll delta for `scroll`, and the start of a
	// coordinate `drag` (or its delta when the drag is anchored).
	X float32 `json:"x,omitempty"`
	Y float32 `json:"y,omitempty"`

	// ToX, ToY end a coordinate `drag` that started at X, Y. An anchored
	// `drag` ignores them: it starts at the node's centre and reads X, Y as
	// the delta, so a trace can say "drag this by 120 px" without knowing
	// where the widget was laid out. Steps is the number of pointer moves
	// between press and release (default 16), DurationMs the time they are
	// spread over (default 320) — a host at 20 fps sees several moves per
	// frame either way, which is what a real pointer produces.
	ToX        float32 `json:"toX,omitempty"`
	ToY        float32 `json:"toY,omitempty"`
	Steps      int     `json:"steps,omitempty"`
	DurationMs int     `json:"durationMs,omitempty"`

	// XFrom and YFrom name numbers an earlier `read` bound; they are added to
	// X, Y (and to ToX, ToY of a drag) of a coordinate step. It is how a trace
	// aims into a painter-only canvas whose origin the app prints: read the
	// origin, then give offsets into the canvas. Addition is the whole of it
	// (ADR-0248 §SD2); an anchored step ignores them.
	XFrom string `json:"xFrom,omitempty"`
	YFrom string `json:"yFrom,omitempty"`

	// Pattern is `read`'s regular expression (RE2). It is matched against the
	// anchored node's value — or its name with "on":"name" — and every named
	// group, (?P<zoom>[\d.]+), is bound for the rest of the run. `read` polls
	// like `wait` until the pattern matches.
	Pattern string `json:"pattern,omitempty"`
	On      string `json:"on,omitempty"`

	// `expect` compares the name in Of — less the name in Minus, when given,
	// which is also how two readings are compared — with a constant. Eq is
	// exact, Approx is within Tol, Min and Max bound it; several may be given
	// and all must hold. Is and Matches compare the captured text instead.
	Of      string   `json:"of,omitempty"`
	Minus   string   `json:"minus,omitempty"`
	Eq      *float64 `json:"eq,omitempty"`
	Approx  *float64 `json:"approx,omitempty"`
	Tol     float64  `json:"tol,omitempty"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Is      *string  `json:"is,omitempty"`
	Matches string   `json:"matches,omitempty"`

	// Pointer makes an anchored `click` press the resolved node's bounds
	// centre with a synthetic pointer instead of sending it an AccessKit
	// click action.
	//
	// It is the rung between "resolve by anchor" and "click a coordinate",
	// and it exists for widgets whose clickable region is not the node the
	// text lives in. A tree row is the case that found it: the row's sense
	// region sits *behind* its cells so the disclosure control can win its own
	// rect (ADR-0176 SD7), which leaves the row's label an ordinary
	// non-interactive node — findable, but deaf to an action request. Aiming
	// at where that label was drawn hits the region behind it.
	//
	// Prefer the default. An action request goes to the widget that declared
	// it and does not care what is drawn on top; a pointer press is a
	// position, and a tooltip or an overlay in the way will take it.
	Pointer bool `json:"pointer,omitempty"`

	// WhenEnabled makes an anchored `click` wait, as `wait` does, until its
	// node is present and enabled, and then click it from the tree that
	// showed it enabled. Without it a click on a disabled node fails at
	// once: egui ignores an action request for a disabled widget, so the
	// click would pass and do nothing. It is for a button an app greys
	// while it works, where a `wait` before the `click` leaves a gap of two
	// tree fetches and a settle in which the button can turn disabled; one
	// round trip between seeing and pressing remains.
	WhenEnabled bool `json:"whenEnabled,omitempty"`

	// Button and Count make a `click` something other than one primary press:
	// "secondary" (or "right") opens a context menu, "middle", "extra1" and
	// "extra2" are the rest, and count 2 is a double click. Either one turns
	// an anchored click into a pointer press at the node's centre, as Pointer
	// does — AccessKit's click action has no button and no count.
	Button string `json:"button,omitempty"`
	Count  int    `json:"count,omitempty"`

	// Modifiers is the key modifier bitmask (1=alt, 2=ctrl, 4=shift,
	// 8=mac_cmd, 16=command), matching egui::Modifiers. `key` holds it for
	// the key press; a pointer `click` holds it for the click.
	Modifiers uint32 `json:"modifiers,omitempty"`

	// FocusTrace makes a `key` step check what the key did to keyboard
	// focus: the tree is taken before the key and sampled while the step
	// settles (at least [FocusTraceMinWindow]), and the step fails on
	// focus falling to the window root, moving more than once, or the
	// focused item coming back under a new node id ([FocusFailures]).
	FocusTrace bool `json:"focusTrace,omitempty"`

	// Cadence for the `cadence` verb: 0 continuous, 1 reactive.
	Cadence uint32 `json:"cadence,omitempty"`

	// W, H, Scale for the `resize` verb.
	W     float32 `json:"w,omitempty"`
	H     float32 `json:"h,omitempty"`
	Scale float32 `json:"scale,omitempty"`

	// SettleMs pauses after the step, for animations and debounced fetches
	// the tree cannot report on. Also the duration of `sleep`. A `capture`
	// pauses before the shot instead, so the pause is what the frame shows.
	SettleMs int `json:"settleMs,omitempty"`

	// TimeoutMs bounds what this step waits for — a `wait` or `read` that
	// polls, the host's reply to a `capture` — in place of the run's timeout.
	TimeoutMs int `json:"timeoutMs,omitempty"`

	// Comment is free prose kept beside the step; the runner logs it.
	Comment string `json:"comment,omitempty"`

	// Sidecars names what a `capture` writes beside its PNG, for a program to
	// measure rather than a reader to look at (ADR-0266 (proposed) §SD5):
	// [SidecarSVG] (or [SidecarSVGFonts]) and [SidecarTree]. A requested
	// sidecar that is not written fails the step.
	Sidecars []string `json:"sidecars,omitempty"`
}

const (
	// SidecarSVG is the frame's shapes as an SVG, written by the host from the
	// same pass as the PNG: text as `<text>` runs with a position per
	// character, shapes as primitives, fonts named rather than embedded.
	// Named <capture>.svg.
	SidecarSVG = "svg"
	// SidecarSVGFonts is the same file with a subset of each used font
	// embedded, so it renders the same on a machine without the fonts. The
	// fonts are most of the bytes, which a program reading the text does not
	// need; ask for this one to look at the file, not to measure it.
	SidecarSVGFonts = "svg+fonts"
	// SidecarTree is the accessibility tree as JSONL ([WriteTreeJSONL]), every
	// node, requested right after the capture — so it is the next pass's tree,
	// not the captured pass's, which a settled frame does not tell apart.
	// Named <capture>.tree.jsonl.
	SidecarTree = "tree"
)

// SidecarFile is the file name a capture named name writes for sidecar, or
// the PNG itself for an empty sidecar. It mirrors the host's rule: the name is
// reduced to its last path element, since the host owns the directory, and a
// trailing ".png" on it is dropped.
func SidecarFile(name string, sidecar string) string {
	stem := filepath.Base(name)
	if ext := filepath.Ext(stem); strings.EqualFold(ext, ".png") {
		stem = stem[:len(stem)-len(ext)]
	}
	switch sidecar {
	case "":
		return stem + ".png"
	case SidecarTree:
		return stem + ".tree.jsonl"
	case SidecarSVGFonts:
		return stem + ".svg"
	default:
		return stem + "." + sidecar
	}
}

// wants reports whether the step asks for sidecar.
func (inst Step) wants(sidecar string) bool {
	return slices.Contains(inst.Sidecars, sidecar)
}

// validVerbs is the closed set of verbs a trace step may name.
func validVerb(do string) bool {
	switch do {
	case "click", "hover", "drag", "type", "set_value", "focus",
		"scroll_into_view", "key", "scroll", "wait", "read", "expect",
		"tree", "capture", "cadence", "resize", "note", "sleep":
		return true
	default:
		return false
	}
}

// check refuses what the decoder cannot: unknown verbs, missing required
// fields, invalid button/on/sidecar names, invalid regexes, and mixed expect
// assertions.
func (inst Step) check() (err error) {
	if inst.Do == "" {
		return eh.Errorf("step has no \"do\" verb")
	}
	if !validVerb(inst.Do) {
		return eb.Build().Str("do", inst.Do).Errorf("unknown trace verb")
	}
	if inst.TimeoutMs < 0 {
		return eb.Build().Int("timeoutMs", inst.TimeoutMs).Errorf("\"timeoutMs\" is negative")
	}
	if inst.FocusTrace && inst.Do != "key" {
		return eb.Build().Str("do", inst.Do).Errorf("only a key step takes \"focusTrace\"")
	}
	if len(inst.Sidecars) > 0 && inst.Do != "capture" {
		return eb.Build().Str("do", inst.Do).Errorf("only a capture step takes \"sidecars\"")
	}
	for _, sc := range inst.Sidecars {
		if sc != SidecarSVG && sc != SidecarSVGFonts && sc != SidecarTree {
			return eb.Build().Str("sidecar", sc).Strs("want", []string{SidecarSVG, SidecarSVGFonts, SidecarTree}).Errorf("unknown capture sidecar")
		}
	}
	if inst.Button != "" {
		if _, err = pointerButton(inst.Button); err != nil {
			return err
		}
	}
	if inst.On != "" && inst.On != "value" && inst.On != "name" {
		return eb.Build().Str("on", inst.On).Errorf("read \"on\" is \"value\" or \"name\"")
	}
	if inst.Do == "read" {
		if _, err = compilePattern(inst.Pattern); err != nil {
			return err
		}
	}
	if inst.Matches != "" {
		if _, err = regexp.Compile(inst.Matches); err != nil {
			return eb.Build().Str("matches", inst.Matches).Errorf("unable to compile the expect pattern: %w", err)
		}
	}
	if inst.Do == "expect" {
		if inst.Of == "" {
			return eh.Errorf("expect needs a bound name in \"of\"")
		}
		hasText := inst.Is != nil || inst.Matches != ""
		hasNum := inst.Eq != nil || inst.Approx != nil || inst.Min != nil || inst.Max != nil
		if hasText && hasNum {
			return eh.Errorf("expect cannot combine text comparisons (\"is\"/\"matches\") with numeric comparisons (\"eq\"/\"approx\"/\"min\"/\"max\")")
		}
		if hasText && inst.Minus != "" {
			return eh.Errorf("expect: \"minus\" is a numeric difference and cannot be combined with \"is\" or \"matches\"")
		}
		if !hasText && !hasNum {
			return eh.Errorf("expect needs a comparison: eq, approx (with tol), min, max, is or matches")
		}
	}
	if inst.Do == "capture" && inst.Text == "" {
		return eh.Errorf("capture step needs a name in \"text\"")
	}
	return nil
}

// hasAnchor reports whether the step names a widget at all.
func (inst Step) hasAnchor() bool {
	return inst.ID != 0 || inst.Name != "" || inst.Contains != "" ||
		inst.Value != "" || inst.ValueContains != "" || inst.Role != ""
}

// locator builds the anchor from a step.
func (inst Step) locator() (loc Locator) {
	loc = Locator{
		ID: inst.ID, Name: inst.Name, NameContains: inst.Contains,
		Value: inst.Value, ValueContains: inst.ValueContains, Role: inst.Role,
	}
	if inst.Nth != nil {
		loc.Nth, loc.HasNth = *inst.Nth, true
	}
	return loc
}

// describe renders the step for a log line — the readable half of ADR-0127's
// dual-layer step, produced here rather than stored.
func (inst Step) describe() (s string) {
	var b strings.Builder
	b.WriteString(inst.Do)
	switch {
	case inst.Name != "":
		b.WriteString(" " + strconv.Quote(inst.Name))
	case inst.Contains != "":
		b.WriteString(" ~" + strconv.Quote(inst.Contains))
	case inst.Value != "":
		b.WriteString(" =" + strconv.Quote(inst.Value))
	case inst.ValueContains != "":
		b.WriteString(" ~=" + strconv.Quote(inst.ValueContains))
	case inst.ID != 0:
		b.WriteString(" #" + strconv.FormatUint(inst.ID, 10))
	}
	if inst.Role != "" {
		b.WriteString(" (" + inst.Role + ")")
	}
	if inst.Do == "drag" {
		if inst.hasAnchor() {
			b.WriteString(" by " + fmtPoint(inst.X, inst.Y))
		} else {
			b.WriteString(" " + fmtPoint(inst.X, inst.Y) + " -> " + fmtPoint(inst.ToX, inst.ToY))
		}
	}
	if inst.Text != "" {
		b.WriteString(" " + strconv.Quote(inst.Text))
	}
	if inst.Pattern != "" {
		b.WriteString(" /" + inst.Pattern + "/")
	}
	if inst.Of != "" {
		b.WriteString(" " + inst.Of)
		if inst.Minus != "" {
			b.WriteString(" - " + inst.Minus)
		}
	}
	return b.String()
}

// ParseTrace reads a JSON Lines trace, refusing unknown step fields.
func ParseTrace(r io.Reader) (steps []Step, err error) {
	sc := bufio.NewScanner(r)
	// A tree-heavy trace stays well inside this, but the default 64 KiB line
	// cap is low enough that a long `type` step could trip it.
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		var st Step
		if err = json.Unmarshal([]byte(text), &st, json.RejectUnknownMembers(true)); err != nil {
			return nil, eb.Build().Int("line", line).Errorf("unable to parse trace step at line %d: %w", line, err) //boxer:lint disable=CS013 reason="line is already a field; %d keeps it in the human-read diagnostic"
		}
		if err = st.check(); err != nil {
			return nil, eb.Build().Int("line", line).Errorf("invalid trace step at line %d: %w", line, err) //boxer:lint disable=CS013 reason="line is already a field; %d keeps it in the human-read diagnostic"
		}
		steps = append(steps, st)
	}
	if err = sc.Err(); err != nil {
		return nil, eh.Errorf("unable to read trace: %w", err)
	}
	return steps, nil
}

// ParseSteps reads steps from a JSON array, for a caller that holds them as
// values rather than as a file. Same decoder and same checks as [ParseTrace],
// so a step means the same thing whichever way it arrived.
func ParseSteps(array []byte) (steps []Step, err error) {
	if err = json.Unmarshal(array, &steps, json.RejectUnknownMembers(true)); err != nil {
		return nil, eh.Errorf("unable to parse steps: %w", err)
	}
	for i, st := range steps {
		if err = st.check(); err != nil {
			return nil, eb.Build().Int("index", i).Errorf("invalid step: %w", err)
		}
	}
	return steps, nil
}
