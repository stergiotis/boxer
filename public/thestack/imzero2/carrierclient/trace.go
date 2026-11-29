package carrierclient

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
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
	Is      string   `json:"is,omitempty"`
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

// check refuses what the decoder cannot: a step with no verb, and sidecars on
// anything but a capture, or ones nobody writes.
func (inst Step) check() (err error) {
	if inst.Do == "" {
		return eh.Errorf("step has no \"do\" verb")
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

// ParseTrace reads a JSON Lines trace.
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
		if err = json.Unmarshal([]byte(text), &st); err != nil {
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
	if err = json.Unmarshal(array, &steps); err != nil {
		return nil, eh.Errorf("unable to parse steps: %w", err)
	}
	for i, st := range steps {
		if err = st.check(); err != nil {
			return nil, eb.Build().Int("index", i).Errorf("invalid step: %w", err)
		}
	}
	return steps, nil
}

// RunOptions tunes a trace run.
type RunOptions struct {
	// Timeout bounds each individual request to the host.
	Timeout time.Duration
	// SettleMs is applied after any step that does not set its own.
	SettleMs int
	// DryRun resolves every anchor and reports what it would do, without
	// sending input or writing captures. The cheap way to find out whether a
	// trace still matches the app after a UI change.
	DryRun bool
	// Out receives what a `tree` step prints; nil means os.Stdout. Separate
	// from Logger because it is the run's result rather than its narration: a
	// caller reads it to decide the next step.
	Out io.Writer
	// Vars carries what `read` binds. Nil means a fresh set for this run; a
	// caller that runs a trace in fragments, or wants the readings back to do
	// its own arithmetic on them, passes one in and keeps it.
	Vars   *Vars
	Logger zerolog.Logger
}

// RunTrace executes steps against a connected client.
//
// Anchors resolve against a tree fetched lazily and re-fetched after anything
// that could have changed the UI, so a trace pays for one snapshot per group of
// steps rather than one per step.
func RunTrace(c *Client, steps []Step, opts RunOptions) (err error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Vars == nil {
		opts.Vars = NewVars()
	}
	var tree *TreeSnapshot
	// stale marks the cached tree as needing a refresh before the next anchor
	// resolution. Starts true so the first anchored step fetches one.
	stale := true
	refresh := func() error {
		if !stale && tree != nil {
			return nil
		}
		var e error
		if tree, e = c.Tree(opts.Timeout); e != nil {
			return e
		}
		stale = false
		return nil
	}

	for i, st := range steps {
		log := opts.Logger.With().Int("step", i+1).Str("do", st.Do).Logger()
		if st.Comment != "" {
			log = log.With().Str("comment", st.Comment).Logger()
		}

		// `wait` polls rather than resolving once: the thing worth waiting for
		// is usually a node that is present but not yet ready — play greys Run
		// while a query is in flight, so "Run is enabled again" is a precise
		// "the result has landed", and a single resolution would just fail on
		// the disabled state it exists to wait out.
		settle := time.Duration(st.SettleMs) * time.Millisecond
		if settle == 0 {
			settle = time.Duration(opts.SettleMs) * time.Millisecond
		}
		// settleAfter pauses for what a step set in motion. Idle, not
		// time.Sleep: the pause must keep answering the carrier's keepalive or
		// a long `sleep` gets the driver reaped.
		settleAfter := func() error {
			if settle <= 0 {
				return nil
			}
			if e := c.Idle(settle); e != nil {
				return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).
					Errorf("settle after the step failed: %w", e)
			}
			return nil
		}

		if st.Do == "wait" {
			if !st.hasAnchor() {
				return eb.Build().Int("step", i+1).Errorf("wait needs an anchor")
			}
			// What a wait waits for is usually the consequence of an input
			// step a dry run did not send, so polling for it would only time
			// out; it is skipped, as `read` is.
			if opts.DryRun {
				log.Info().Msg("dry run: " + st.describe())
				continue
			}
			if err = waitFor(c, st, opts); err != nil {
				return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).
					Errorf("wait failed: %w", err)
			}
			stale = true // the tree it settled on is newer than any we cached
			tree = nil
			if err = settleAfter(); err != nil {
				return err
			}
			log.Info().Msg(st.describe())
			continue
		}

		// `read` polls for the same reason `wait` does: what it reads is
		// usually the consequence of the step before it, a pass or more away.
		if st.Do == "read" {
			if !st.hasAnchor() {
				return eb.Build().Int("step", i+1).Errorf("read needs an anchor")
			}
			if opts.DryRun {
				log.Info().Msg("dry run: " + st.describe())
				continue
			}
			if err = readInto(c, st, opts); err != nil {
				return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).
					Errorf("read failed: %w", err)
			}
			stale = true
			tree = nil
			if err = settleAfter(); err != nil {
				return err
			}
			log.Info().Msg(st.describe())
			continue
		}

		var node *TreeNode
		switch {
		case st.Do == "tree":
			// Its id, role and text are a filter over the tree rather than an
			// anchor into it: no match, or forty, is an answer.
		case st.hasAnchor():
			if err = refresh(); err != nil {
				return eb.Build().Int("step", i+1).Errorf("unable to fetch the tree: %w", err)
			}
			if node, err = Resolve(tree, st.locator()); err != nil {
				return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).
					Errorf("unable to resolve the anchor: %w", err)
			}
			log = log.With().Uint64("node", node.GetId()).Str("path", Path(tree, node)).Logger()
		case requiresAnchor(st.Do):
			// `click` may fall back to a coordinate, so it is not on this list;
			// the rest are meaningless without a widget to aim at.
			return eb.Build().Int("step", i+1).Str("do", st.Do).
				Errorf("step needs an anchor (id, name, contains or role)")
		}

		// A `tree` step only reads, and what it prints is what a dry run is
		// for, so it is the one verb a dry run still executes.
		if opts.DryRun && st.Do != "tree" {
			log.Info().Msg("dry run: " + st.describe())
			continue
		}
		if settleBefore(st.Do) && settle > 0 {
			if err = c.Idle(settle); err != nil {
				return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).
					Errorf("settle before the step failed: %w", err)
			}
		}
		var focusBefore *TreeSnapshot
		if st.FocusTrace {
			if focusBefore, err = c.Tree(opts.Timeout); err != nil {
				return eb.Build().Int("step", i+1).Errorf("unable to fetch the tree before a traced key: %w", err)
			}
		}
		if err = runStep(c, st, node, tree, opts); err != nil {
			return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).
				Errorf("step failed: %w", err)
		}
		if st.FocusTrace {
			// The sampling is the step's settle.
			samples, e := traceFocus(c, settle, opts.Timeout)
			if e != nil {
				return eb.Build().Int("step", i+1).Errorf("unable to trace focus after the key: %w", e)
			}
			if failures := FocusFailures(focusBefore, samples); len(failures) > 0 {
				return eb.Build().Int("step", i+1).Str("step_desc", st.describe()).Strs("focus", failures).
					Errorf("focus trace failed")
			}
			stale = true
			log.Info().Int("samples", len(samples)).Msg(st.describe())
			continue
		}
		// Every verb but a pure observation can move the UI, so the cached
		// tree is assumed stale unless the verb only read.
		if st.Do != "wait" && st.Do != "note" && st.Do != "capture" && st.Do != "tree" && st.Do != "expect" {
			stale = true
		}
		if !settleBefore(st.Do) {
			if err = settleAfter(); err != nil {
				return err
			}
		}
		log.Info().Msg(st.describe())
	}
	return nil
}

// writeTreeSidecar writes every node of a fresh tree beside the capture it
// follows. The path is derived from the one the host reported, so this assumes
// the host's dump directory is on this machine — which a scene run, the one
// caller that asks, guarantees by launching the host itself.
func writeTreeSidecar(c *Client, done *CaptureDone, opts RunOptions) (err error) {
	snap, err := c.Tree(opts.Timeout)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	if err = WriteTreeJSONL(&b, SelectNodes(snap, TreeFilter{Limit: math.MaxInt})); err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(done.GetPath()), SidecarFile(filepath.Base(done.GetPath()), SidecarTree))
	if err = os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		return eb.Build().Str("path", path).Errorf("unable to write the tree sidecar: %w", err)
	}
	opts.Logger.Info().Str("path", path).Uint64("pass", snap.GetPass()).
		Uint64("captureFrame", done.GetFrameIndex()).Int("nodes", len(snap.GetNodes())).
		Msg("tree sidecar written")
	return nil
}

// settleBefore reports whether a verb's settle runs before it rather than
// after. A capture's pause exists so the frame it takes has settled — an
// animation finished, a debounced fetch landed — which is only useful before
// the shot, and a `tree` is the same observation in text; every other verb
// settles afterwards, for what it set in motion.
func settleBefore(do string) bool {
	return do == "capture" || do == "tree"
}

// waitFor polls the tree until the step's anchor resolves to a node that is
// present and enabled, or the timeout runs out.
//
// The poll interval is short relative to a human gesture but long relative to a
// frame: each round trip costs the host one AccessKit tree build, and a wait is
// usually seconds long.
func waitFor(c *Client, st Step, opts RunOptions) (err error) {
	_, _, err = waitEnabled(c, st, opts)
	return
}

// waitEnabled is waitFor returning the node it found and the tree it found
// it in.
func waitEnabled(c *Client, st Step, opts RunOptions) (node *TreeNode, snap *TreeSnapshot, err error) {
	deadline := time.Now().Add(opts.Timeout)
	var last error
	for attempt := 0; ; attempt++ {
		if snap, err = c.Tree(opts.Timeout); err != nil {
			return nil, nil, err
		}
		n, e := Resolve(snap, st.locator())
		switch {
		case e != nil:
			last = e
		case n.GetFlags()&FlagDisabled != 0:
			last = disabledError(snap, n)
		default:
			return n, snap, nil
		}
		if time.Now().After(deadline) {
			return nil, nil, eb.Build().Int("attempts", attempt+1).
				Stringer("timeout", opts.Timeout).Errorf("still not ready before the timeout: %w", last)
		}
		if err = c.Idle(150 * time.Millisecond); err != nil {
			return nil, nil, err
		}
	}
}

// disabledError is the refusal for a disabled node, with its id and, when
// the tree is at hand, its path.
func disabledError(snap *TreeSnapshot, n *TreeNode) (err error) {
	b := eb.Build().Uint64("node", n.GetId())
	if snap != nil {
		b = b.Str("path", Path(snap, n))
	}
	return b.Errorf("node is present but disabled")
}

// typeInto focuses node, waits until the host reports it focused, sends the
// text and, on a text input, waits until the value changed.
//
// Focus first: text goes to whatever egui thinks is focused, which without
// this is whatever the previous step left. And wait for it: sent in the same
// pass as the text, an AccessKit focus request lands after egui's TextEdit
// has already passed over that pass's text events — an empty one handles them
// before it registers for focus — so the text went nowhere and nothing said
// so. Both checks turn that silent miss into an error.
func typeInto(c *Client, st Step, node *TreeNode, tree *TreeSnapshot, opts RunOptions) (err error) {
	id := node.GetId()
	// A disabled widget takes no focus, so the text could not land; say so
	// now rather than after the focus wait's timeout.
	if node.GetFlags()&FlagDisabled != 0 {
		return disabledError(tree, node)
	}
	if node.GetFlags()&FlagFocused == 0 {
		if err = c.FocusNode(id); err != nil {
			return err
		}
		if _, err = pollNode(c, id, opts.Timeout, func(n *TreeNode, snap *TreeSnapshot) bool {
			return n.GetFlags()&FlagFocused != 0 || snap.GetFocus() == id
		}); err != nil {
			return eb.Build().Uint64("node", id).Stringer("timeout", opts.Timeout).
				Errorf("focus did not move to the node: %w", err)
		}
	}
	before := node.GetValue()
	if err = c.TypeText(st.Text); err != nil {
		return err
	}
	if st.Text == "" || !IsEditableRole(node.GetRole()) {
		return nil
	}
	// The text landed when the value moved, or when it now reads as typed:
	// typing over a selection of the same text changes nothing.
	last, err := pollNode(c, id, opts.Timeout, func(n *TreeNode, _ *TreeSnapshot) bool {
		return n.GetValue() != before || n.GetValue() == st.Text
	})
	if err != nil {
		return eb.Build().Uint64("node", id).Str("read", last.GetValue()).Str("typed", st.Text).
			Errorf("the text did not reach the node: %w", err)
	}
	return nil
}

// pollNode fetches the tree until the node with id satisfies ok or timeout
// passes, at least once after one pass. It returns the node as last read.
func pollNode(c *Client, id uint64, timeout time.Duration, ok func(n *TreeNode, snap *TreeSnapshot) bool) (last *TreeNode, err error) {
	deadline := time.Now().Add(timeout)
	for attempt := 0; ; attempt++ {
		if err = c.Idle(100 * time.Millisecond); err != nil {
			return last, err
		}
		var snap *TreeSnapshot
		if snap, err = c.Tree(timeout); err != nil {
			return last, err
		}
		last = nil
		for _, n := range snap.GetNodes() {
			if n.GetId() == id {
				last = n
				break
			}
		}
		if last != nil && ok(last, snap) {
			return last, nil
		}
		if time.Now().After(deadline) {
			if last == nil {
				return nil, eb.Build().Int("attempts", attempt+1).Errorf("the node left the tree")
			}
			return last, eb.Build().Int("attempts", attempt+1).Errorf("still not so before the timeout")
		}
	}
}

// readInto polls the tree until the step's anchor resolves and its pattern
// matches, then binds the pattern's named groups.
func readInto(c *Client, st Step, opts RunOptions) (err error) {
	re, err := compilePattern(st.Pattern)
	if err != nil {
		return err
	}
	if st.On != "" && st.On != "value" && st.On != "name" {
		return eb.Build().Str("on", st.On).Errorf("read \"on\" is \"value\" or \"name\"")
	}
	deadline := time.Now().Add(opts.Timeout)
	var last error
	for attempt := 0; ; attempt++ {
		var snap *TreeSnapshot
		if snap, err = c.Tree(opts.Timeout); err != nil {
			return err
		}
		node, e := Resolve(snap, st.locator())
		if e != nil {
			last = e
		} else {
			text := node.GetValue()
			if st.On == "name" {
				text = node.GetName()
			}
			if opts.Vars.bindMatch(re, text) {
				return nil
			}
			last = eb.Build().Str("read", text).Str("pattern", st.Pattern).
				Errorf("the node's text does not match the pattern")
		}
		if time.Now().After(deadline) {
			return eb.Build().Int("attempts", attempt+1).
				Stringer("timeout", opts.Timeout).Errorf("nothing to read before the timeout: %w", last)
		}
		if err = c.Idle(150 * time.Millisecond); err != nil {
			return err
		}
	}
}

// Defaults for a `drag` step that sets neither: sixteen moves over 320 ms is
// a brisk pan — slow enough that a 20 fps host sees a handful of dragged
// frames, fast enough not to dominate a trace.
const (
	defaultDragSteps      = 16
	defaultDragDurationMs = 320
)

// fmtPoint renders a coordinate pair for a log line.
func fmtPoint(x, y float32) string {
	return "(" + strconv.FormatFloat(float64(x), 'f', -1, 32) + "," +
		strconv.FormatFloat(float64(y), 'f', -1, 32) + ")"
}

// requiresAnchor reports whether a verb is meaningless without a widget.
// `click` is deliberately absent: it falls back to a coordinate, which is the
// last rung of the ladder and the only way to reach a painter-only widget.
func requiresAnchor(do string) bool {
	switch do {
	case "type", "set_value", "focus", "scroll_into_view", "wait", "read":
		return true
	default:
		return false
	}
}

// pointerButton maps a step's button name to the wire's number. "left" and
// "right" are accepted because that is what a trace author types first.
func pointerButton(name string) (button uint32, err error) {
	switch name {
	case "", "primary", "left":
		return ButtonPrimary, nil
	case "secondary", "right":
		return ButtonSecondary, nil
	case "middle":
		return ButtonMiddle, nil
	case "extra1":
		return ButtonExtra1, nil
	case "extra2":
		return ButtonExtra2, nil
	default:
		return 0, eb.Build().Str("button", name).Errorf("unknown pointer button")
	}
}

func runStep(c *Client, st Step, node *TreeNode, tree *TreeSnapshot, opts RunOptions) (err error) {
	switch st.Do {
	case "click":
		button, e := pointerButton(st.Button)
		if e != nil {
			return e
		}
		if node != nil && st.WhenEnabled && node.GetFlags()&FlagDisabled != 0 {
			if node, _, err = waitEnabled(c, st, opts); err != nil {
				return err
			}
		}
		plain := button == ButtonPrimary && st.Count <= 1
		if node != nil && plain && !st.Pointer {
			// egui reads an action request only for an enabled widget: on a
			// disabled one the click would pass and do nothing, and the
			// scene fail later at a step that names something else. The
			// pointer rung presses a position and is left to press.
			if node.GetFlags()&FlagDisabled != 0 {
				return disabledError(tree, node)
			}
			return c.ClickNode(node.GetId())
		}
		// The coordinate rung: a painter-only target with no anchor, or an
		// anchored node actuated where it was drawn — see Step.Pointer.
		var x, y float32
		if node != nil {
			x, y = nodeCentre(node)
		} else if x, y, err = opts.Vars.offset(st, st.X, st.Y); err != nil {
			return err
		}
		return c.PointerClick(x, y, button, st.Count, st.Modifiers)
	case "hover":
		// Move the pointer without pressing. Coordinate-only, and for the
		// same reason `click` keeps that rung: a hover affordance drawn on the
		// painter lane — a heatmap cell, a plot's crosshair — has no
		// accessibility node to anchor on. Hover state is read from a register
		// one frame behind (ADR-0140), so a `capture` after this sees it.
		//
		// Without this verb no hover affordance in any imzero2 app was
		// reachable from a trace at all, which is how a heatmap shipped with
		// none: the tour could click a cell but never point at one.
		//
		// Anchored, it moves to the node's centre — a tooltip on a widget
		// that has a node (a footnote reference, a toolbar button) is then
		// reached by name rather than by a coordinate that goes stale.
		if node != nil {
			x, y := nodeCentre(node)
			return c.MoveMouse(x, y)
		}
		x, y, e := opts.Vars.offset(st, st.X, st.Y)
		if e != nil {
			return e
		}
		return c.MoveMouse(x, y)
	case "type":
		return typeInto(c, st, node, tree, opts)
	case "set_value":
		return c.SetNodeValue(node.GetId(), st.Text)
	case "focus":
		// egui takes a focus request only for an enabled widget, as it does
		// a click.
		if node.GetFlags()&FlagDisabled != 0 {
			return disabledError(tree, node)
		}
		return c.FocusNode(node.GetId())
	case "scroll_into_view":
		return c.ScrollNodeIntoView(node.GetId())
	case "key":
		return c.PressKey(st.Text, st.Modifiers)
	case "scroll":
		return c.Scroll(st.X, st.Y)
	case "drag":
		// A press, moves, a release — the gesture a pan, a slider or a
		// drag-to-select needs, which `click` cannot produce. Coordinate-only
		// like `hover`, for the same reason: the things worth dragging on the
		// painter lane (a map, a plot, a brush) have no node to anchor on.
		// Anchored, it starts at the node's centre and X, Y is the delta.
		x0, y0, x1, y1 := st.X, st.Y, st.ToX, st.ToY
		if node != nil {
			x0, y0 = nodeCentre(node)
			x1, y1 = x0+st.X, y0+st.Y
		} else {
			if x0, y0, err = opts.Vars.offset(st, x0, y0); err != nil {
				return err
			}
			if x1, y1, err = opts.Vars.offset(st, x1, y1); err != nil {
				return err
			}
		}
		steps, dur := st.Steps, st.DurationMs
		if steps <= 0 {
			steps = defaultDragSteps
		}
		if dur <= 0 {
			dur = defaultDragDurationMs
		}
		return c.Drag(x0, y0, x1, y1, steps, time.Duration(dur)*time.Millisecond)
	case "tree":
		// Always a fresh snapshot: the step exists to see what the steps before
		// it did, and the runner's cached tree predates them.
		snap, e := c.Tree(opts.Timeout)
		if e != nil {
			return e
		}
		return WriteTree(opts.Out, SelectNodes(snap, TreeFilter{
			Under: st.ID, Text: st.Text, Role: st.Role,
		}))
	case "capture":
		name := st.Text
		if name == "" {
			return eh.Errorf("capture step needs a name in \"text\"")
		}
		fonts := st.wants(SidecarSVGFonts)
		svg := fonts || st.wants(SidecarSVG)
		done, e := c.Capture(name, svg, fonts, opts.Timeout)
		if e != nil {
			return e
		}
		opts.Logger.Info().Str("path", done.GetPath()).
			Uint32("width", done.GetWidth()).Uint32("height", done.GetHeight()).
			Str("svg", done.GetSvgPath()).Uint64("frame", done.GetFrameIndex()).
			Msg("captured")
		if svg && done.GetSvgPath() == "" {
			return eb.Build().Str("path", done.GetPath()).
				Errorf("the host wrote the capture but not its svg sidecar (see the host log)")
		}
		if st.wants(SidecarTree) {
			return writeTreeSidecar(c, done, opts)
		}
		return nil
	case "expect":
		return opts.Vars.expect(st)
	case "cadence":
		return c.SetCadence(st.Cadence)
	case "resize":
		scale := st.Scale
		if scale <= 0 {
			scale = 1
		}
		return c.Resize(st.W, st.H, scale)
	case "sleep", "note":
		// `sleep` is served by the settle below; `note` is prose for the log.
		return nil
	default:
		return eb.Build().Str("do", st.Do).Errorf("unknown trace verb")
	}
}
