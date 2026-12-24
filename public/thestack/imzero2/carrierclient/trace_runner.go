package carrierclient

import (
	"bytes"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// RunOptions tunes a trace run.
type RunOptions struct {
	// Timeout bounds each individual request to the host, and what a step
	// polls for, unless the step sets its own timeoutMs.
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

	runOpts := opts
	for i, st := range steps {
		opts = runOpts
		if st.TimeoutMs > 0 {
			opts.Timeout = time.Duration(st.TimeoutMs) * time.Millisecond
		}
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
		case st.Do == "click" && st.WhenEnabled && st.hasAnchor() && !opts.DryRun:
			// waitEnabled polls until the node appears and is enabled, so
			// resolving upfront would fail before the node arrives.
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
		if st.Do != "note" && st.Do != "capture" && st.Do != "tree" && st.Do != "expect" {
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
	if err = WriteTreeJSONL(&b, SelectNodes(snap, TreeFilter{Areas: true, Limit: math.MaxInt})); err != nil {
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

// lastTreeGrace is the least a polling step gives a tree request. The last
// one starts near the step's deadline; on a slow host it would otherwise end
// the step with a timeout of its own instead of what the step was waiting for.
const lastTreeGrace = 3 * time.Second

// remainingTimeout returns the time left before deadline, at least
// [lastTreeGrace].
func remainingTimeout(deadline time.Time) time.Duration {
	return max(time.Until(deadline), lastTreeGrace)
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
		if snap, err = c.Tree(remainingTimeout(deadline)); err != nil {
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
		if snap, err = c.Tree(remainingTimeout(deadline)); err != nil {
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
		if snap, err = c.Tree(remainingTimeout(deadline)); err != nil {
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
		if st.WhenEnabled && st.hasAnchor() && (node == nil || node.GetFlags()&FlagDisabled != 0) {
			if node, tree, err = waitEnabled(c, st, opts); err != nil {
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
			x, y = Center(node)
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
			x, y := Center(node)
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
			x0, y0 = Center(node)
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
