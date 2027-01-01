package carrierclient

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"github.com/rs/zerolog"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"google.golang.org/protobuf/proto"
)

// ErrPassiveSession is returned when an active-only operation (input, tree,
// capture, cadence, resize) is attempted on a connection the carrier admitted
// as ROLE_PASSIVE because another viewer already holds the session.
var ErrPassiveSession = errors.New("carrier session is passive (another viewer is active)")

// ErrSilent is returned by [Client.Next] when the host has sent nothing, not
// even a keepalive ping, for the time the caller allows.
var ErrSilent = errors.New("the carrier has gone silent")

// One-byte WebSocket message-type prefixes (ADR-0024 SD6). Mirrors
// `rust/imzero2/src/imzero2/inputproto.rs`; the prefixes are framing, not part
// of the protobuf schema, so they are the one thing here not generated.
const (
	prefixVideo   byte = 0x01
	prefixInput   byte = 0x02
	prefixSession byte = 0x03
	prefixMesh    byte = 0x04
	prefixAudio   byte = 0x05
)

// AccessKit action codes (ADR-0154 SD3), pinned by the wire rather than by
// AccessKit's own enum. Mirrors `treemap.rs`.
const (
	ActionClick          uint32 = 0
	ActionFocus          uint32 = 1
	ActionSetValue       uint32 = 2
	ActionScrollIntoView uint32 = 3
)

// TreeNode flag bits (ADR-0154 SD2).
const (
	FlagDisabled uint32 = 1
	FlagHidden   uint32 = 2
	FlagFocused  uint32 = 4
	FlagSelected uint32 = 8
	// FlagLive marks a live region, whose text a screen reader speaks when
	// it changes: what the app announced (ADR-0363 §M2, proposed).
	FlagLive uint32 = 16
)

// Client drives an imzero2 headless host over its remote-access carrier
// (ADR-0024) — the seam that needs no compositor, no browser and no
// `egui_inspection` port.
//
// Its request methods are *not* a viewer's: they count video access units and
// discard them. A viewer reads the stream with [Client.Next] instead. Pixels come back through [Client.Capture], which asks the host to
// write a PNG and tells us where it landed, so a caller chooses the moment
// rather than sifting a periodic frame dump.
//
// One goroutine may call the request methods; frame writes serialize internally.
type Client struct {
	ws  *wsConn
	log zerolog.Logger

	hello      *SessionHello
	roster     *Roster
	framesSeen uint64
}

// Config holds the connection parameters.
type Config struct {
	// URL of the carrier's WebSocket, e.g. "ws://127.0.0.1:8089/". Note the
	// carrier serves the viewer page on the same port and on port+1.
	URL string
	// Label shown in the host's roster (ADR-0086), for the operator's benefit
	// when a human viewer is watching the same host.
	Label string
	// DecodesVideo tells the host that this client shows the video it is
	// sent, so the host may let it take the session over (ADR-0086). A
	// caller that sets it reads the stream with [Client.Next].
	DecodesVideo bool
	// DialTimeout bounds the TCP connect and the opening handshake.
	DialTimeout time.Duration
	Logger      zerolog.Logger
}

// Connect dials the carrier and completes the session handshake: it announces
// itself, then waits for the host's SessionHello so the caller knows the stream
// geometry before it computes anything in logical points.
//
// The first connection to a carrier is admitted ACTIVE (ADR-0086), and only the
// active connection's input, tree requests and captures are honoured. If the
// carrier announces a roster placing this client in ROLE_PASSIVE, [Client.Role]
// and [Client.Roster] reflect it and active-only operations fail fast with
// [ErrPassiveSession]; taking the session from a human is deliberately not
// automatic.
func Connect(cfg Config) (inst *Client, err error) {
	return ConnectContext(context.Background(), cfg) //boxer:lint disable=CS020 reason="the form without a ctx; DialTimeout bounds it, and ConnectContext takes one"
}

// ConnectContext is [Connect] bounded by ctx.
func ConnectContext(ctx context.Context, cfg Config) (inst *Client, err error) {
	cfg = cfg.withDefaults()
	ws, err := wsDialContext(ctx, cfg.URL, cfg.DialTimeout)
	if err != nil {
		return nil, err
	}
	return hello(ctx, ws, cfg)
}

// ConnectOver is [ConnectContext] over a connection that is open already. The
// client owns conn from here on, and closes it when connecting fails.
// Config.URL is not used; Config.DialTimeout bounds the two handshakes.
func ConnectOver(ctx context.Context, conn net.Conn, cfg Config) (inst *Client, err error) {
	cfg = cfg.withDefaults()
	ws, err := wsHandshake(ctx, conn, "localhost", "/", cfg.DialTimeout)
	if err != nil {
		return nil, err
	}
	return hello(ctx, ws, cfg)
}

func (inst Config) withDefaults() (cfg Config) {
	cfg = inst
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 5 * time.Second
	}
	if cfg.Label == "" {
		cfg.Label = "carrierclient"
	}
	return cfg
}

// hello completes the session handshake over ws, which it closes when that
// fails.
func hello(ctx context.Context, ws *wsConn, cfg Config) (inst *Client, err error) {
	inst = &Client{ws: ws, log: cfg.Logger}
	// webcodecs=false is the honest answer for a driver — it decodes nothing —
	// and it keeps the host from offering it a takeover it cannot use well.
	err = inst.sendControl(&SessionControl{
		Control: &SessionControl_ClientHello{ClientHello: &ClientHello{
			Webcodecs: cfg.DecodesVideo,
			Label:     cfg.Label,
		}},
	})
	if err != nil {
		_ = ws.close()
		return nil, err
	}
	// The hello is the host's first control message; wait for it so callers can
	// rely on Hello() being populated.
	deadline := time.Now().Add(cfg.DialTimeout)
	if d, has := ctx.Deadline(); has && d.Before(deadline) {
		deadline = d
	}
	// Closing, not a read deadline: the next read sets its own over that.
	stopCancel := context.AfterFunc(ctx, func() { _ = ws.conn.Close() })
	defer stopCancel()
	for inst.hello == nil {
		if err = ctx.Err(); err != nil {
			_ = ws.close()
			return nil, err
		}
		if _, err = inst.pump(deadline); err != nil {
			_ = ws.close()
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, eh.Errorf("unable to read session hello: %w", err)
		}
	}
	return inst, nil
}

// Hello returns the stream geometry the host announced, refreshed whenever it
// re-announces (a resize or a codec switch).
func (inst *Client) Hello() *SessionHello { return inst.hello }

// Roster returns the latest roster announcement from the carrier, or nil if
// none has been received yet.
func (inst *Client) Roster() *Roster { return inst.roster }

// Role returns this connection's role from the latest roster announcement, or
// Role_ROLE_ACTIVE when no roster has been received yet.
func (inst *Client) Role() Role {
	if inst.roster == nil {
		return Role_ROLE_ACTIVE
	}
	return inst.roster.GetYouRole()
}

func (inst *Client) requireActive() error {
	if inst.Role() == Role_ROLE_PASSIVE {
		return ErrPassiveSession
	}
	return nil
}

// passiveCatchUp is how long a passive client reads what the host has sent
// before it refuses an active-only operation.
const passiveCatchUp = 50 * time.Millisecond

// refreshActive is requireActive for the start of an operation: a roster that
// made this client active may have arrived and not been read yet, since
// nothing reads the connection between two calls.
func (inst *Client) refreshActive() (err error) {
	deadline := time.Now().Add(passiveCatchUp)
	for inst.requireActive() != nil {
		if time.Now().After(deadline) {
			return ErrPassiveSession
		}
		if _, err = inst.pump(deadline); err != nil {
			if errors.Is(err, errIdleTimeout) {
				return ErrPassiveSession
			}
			return err
		}
	}
	return nil
}

// Close tears the connection down.
func (inst *Client) Close() (err error) { return inst.ws.close() }

// sendControl frames and sends one session-control message.
func (inst *Client) sendControl(msg *SessionControl) (err error) {
	return inst.send(prefixSession, msg)
}

// SendInput sends one input event.
func (inst *Client) SendInput(ev *InputEvent) (err error) {
	if err = inst.refreshActive(); err != nil {
		return err
	}
	return inst.send(prefixInput, ev)
}

// PostInput sends one input event without reading the connection and without
// looking at the role, so it may be called while another goroutine is in
// [Client.Next]. The host ignores input from a client that is not active.
func (inst *Client) PostInput(ev *InputEvent) (err error) { return inst.send(prefixInput, ev) }

// PostControl sends one session control under the rules of [Client.PostInput].
func (inst *Client) PostControl(ctl *SessionControl) (err error) { return inst.sendControl(ctl) }

func (inst *Client) send(prefix byte, msg proto.Message) (err error) {
	body, err := proto.Marshal(msg)
	if err != nil {
		return eh.Errorf("unable to marshal wire message: %w", err)
	}
	framed := make([]byte, 0, 1+len(body))
	framed = append(framed, prefix)
	framed = append(framed, body...)
	return inst.ws.writeBinary(framed)
}

// pump reads one message and folds it into the client's state, returning the
// session control it carried (nil for video, mesh, and audio frames, which are
// discarded).
func (inst *Client) pump(deadline time.Time) (ctl *SessionControl, err error) {
	payload, err := inst.ws.readBinary(deadline)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, nil
	}
	prefix, body := payload[0], payload[1:]
	switch prefix {
	case prefixVideo, prefixMesh:
		// Not a viewer: the stream is counted so a caller can tell the host is
		// producing, and otherwise discarded.
		inst.framesSeen++
		return nil, nil
	case prefixAudio:
		// Audio lane frames are ignored by the headless driver.
		return nil, nil
	case prefixSession:
		return inst.foldControl(body)
	default:
		inst.log.Debug().Int("prefix", int(prefix)).Msg("unknown carrier message prefix")
		return nil, nil
	}
}

// foldControl decodes one session control and folds it into the client's state.
func (inst *Client) foldControl(body []byte) (ctl *SessionControl, err error) {
	ctl = &SessionControl{}
	if err = proto.Unmarshal(body, ctl); err != nil {
		return nil, eh.Errorf("unable to decode session control: %w", err)
	}
	switch c := ctl.GetControl().(type) {
	case *SessionControl_Hello:
		inst.hello = c.Hello
		inst.log.Debug().
			Uint32("widthPx", c.Hello.GetWidthPx()).
			Uint32("heightPx", c.Hello.GetHeightPx()).
			Float32("pixelsPerPoint", c.Hello.GetPixelsPerPoint()).
			Msg("carrier session hello")
	case *SessionControl_Roster:
		inst.roster = c.Roster
		inst.log.Debug().
			Str("role", c.Roster.GetYouRole().String()).
			Uint32("count", c.Roster.GetCount()).
			Msg("carrier session roster")
	}
	return ctl, nil
}

// Message is one message of the carrier as [Client.Next] returns it. At most
// one field is set; a message of a lane the viewer does not read (mesh, audio)
// or of a kind this build does not know sets none.
type Message struct {
	// Control is a session control. A hello or a roster in it is also folded
	// into [Client.Hello] and [Client.Roster].
	Control *SessionControl
	// Video is one access unit of the video lane, in decoding order.
	Video *VideoChunk
	// Mesh is one message of the mesh lane, from its kind byte on.
	Mesh []byte
}

// Next returns the next message of the stream, for a client that shows it
// rather than driving the host. It fails with [ErrSilent] once nothing at all,
// the host's keepalive pings included, has arrived for the given time; a quiet
// screen is not silence. Do not mix it with the request methods, which discard
// the video they read past.
func (inst *Client) Next(silence time.Duration) (msg Message, err error) {
	var payload []byte
	since := time.Now()
	for {
		payload, err = inst.ws.readBinary(since.Add(silence))
		if err == nil {
			break
		}
		if !errors.Is(err, errIdleTimeout) {
			return msg, err
		}
		// readBinary answers pings without returning, so the deadline can
		// pass on a connection that is alive.
		if !inst.ws.lastFrame.After(since) {
			return msg, ErrSilent
		}
		since = inst.ws.lastFrame
	}
	if len(payload) == 0 {
		return msg, nil
	}
	switch prefix, body := payload[0], payload[1:]; prefix {
	case prefixVideo:
		inst.framesSeen++
		msg.Video = &VideoChunk{}
		if err = proto.Unmarshal(body, msg.Video); err != nil {
			return Message{}, eh.Errorf("unable to decode video chunk: %w", err)
		}
	case prefixMesh:
		inst.framesSeen++
		msg.Mesh = body
	case prefixSession:
		msg.Control, err = inst.foldControl(body)
	}
	return msg, err
}

// Idle keeps the connection serviced for d: it pumps and discards whatever
// the carrier sends — answering its keepalive pings on the way — and returns
// once d has elapsed. A plain time.Sleep leaves the pings unanswered and the
// carrier reaps an unresponsive peer after its keepalive window (about ten
// seconds), so every pause in a trace goes through here. A connection the
// carrier closes, or that stalls mid-frame, is an error.
func (inst *Client) Idle(d time.Duration) (err error) {
	deadline := time.Now().Add(d)
	for {
		if _, err = inst.pump(deadline); err == nil {
			continue
		}
		switch {
		case errors.Is(err, errIdleTimeout):
			return nil
		case err == io.EOF:
			return eh.Errorf("carrier closed the connection")
		case os.IsTimeout(err):
			return eh.Errorf("carrier stalled mid-frame")
		default:
			return err
		}
	}
}

// awaitControl pumps until a control message satisfies want, or the deadline
// passes. Everything else seen on the way is folded in as usual. When
// activeOnly is true, a Roster announcing ROLE_PASSIVE fails immediately with
// ErrPassiveSession instead of waiting for a reply that will not arrive.
func (inst *Client) awaitControl(
	deadline time.Time,
	activeOnly bool,
	want func(*SessionControl) bool,
) (ctl *SessionControl, err error) {
	for {
		ctl, err = inst.pump(deadline)
		if err != nil {
			if err == io.EOF {
				return nil, eh.Errorf("carrier closed the connection")
			}
			if os.IsTimeout(err) {
				return nil, eh.Errorf("timed out waiting for the carrier")
			}
			return nil, err
		}
		if ctl != nil && want(ctl) {
			return ctl, nil
		}
		if activeOnly {
			if err = inst.requireActive(); err != nil {
				return nil, err
			}
		}
	}
}

// Tree asks for the accessibility tree and returns the next snapshot
// (ADR-0154 SD1).
//
// The request also switches AccessKit generation on host-side for as long as
// something is asking, so the first call costs a pass more than later ones.
func (inst *Client) Tree(timeout time.Duration) (snap *TreeSnapshot, err error) {
	if err = inst.refreshActive(); err != nil {
		return nil, err
	}
	err = inst.sendControl(&SessionControl{
		Control: &SessionControl_TreeRequest{TreeRequest: &TreeRequest{}},
	})
	if err != nil {
		return nil, err
	}
	ctl, err := inst.awaitControl(time.Now().Add(timeout), true, func(c *SessionControl) bool {
		_, ok := c.GetControl().(*SessionControl_TreeSnapshot)
		return ok
	})
	if err != nil {
		return nil, eh.Errorf("unable to read tree snapshot: %w", err)
	}
	return ctl.GetTreeSnapshot(), nil
}

// Capture asks the host to write the current frame as a PNG under its dump
// directory and returns the acknowledgement (ADR-0154 SD4). With svg set the
// host also writes the frame's shapes as an SVG of the same basename, from the
// same pass (ADR-0266 (proposed) §SD5); the acknowledgement's SvgPath is empty
// when that export did not land, and the caller decides whether that fails.
// With svgFonts set as well, the SVG embeds a subset of each used font and
// renders the same without them installed; off, it names the families, which
// is all a program reading the text needs, at a fraction of the bytes.
//
// The host reduces name to a basename and owns the directory, so the path it
// reports back may differ from what was asked for; use the returned path.
// A host with no IMZERO2_HEADLESS_DUMP_DIR ignores the request, which surfaces
// here as a timeout.
func (inst *Client) Capture(name string, svg bool, svgFonts bool, timeout time.Duration) (done *CaptureDone, err error) {
	if err = inst.refreshActive(); err != nil {
		return nil, err
	}
	err = inst.sendControl(&SessionControl{
		Control: &SessionControl_CaptureRequest{CaptureRequest: &CaptureRequest{Name: name, Svg: svg, SvgFonts: svg && svgFonts}},
	})
	if err != nil {
		return nil, err
	}
	ctl, err := inst.awaitControl(time.Now().Add(timeout), true, func(c *SessionControl) bool {
		_, ok := c.GetControl().(*SessionControl_CaptureDone)
		return ok
	})
	if err != nil {
		return nil, eb.Build().Str("name", name).
			Errorf("unable to read capture acknowledgement (is IMZERO2_HEADLESS_DUMP_DIR set?): %w", err)
	}
	return ctl.GetCaptureDone(), nil
}

// ClickNode actuates a widget by node id, with no coordinates involved
// (ADR-0154 SD3).
func (inst *Client) ClickNode(nodeID uint64) (err error) {
	return inst.action(nodeID, ActionClick, "")
}

// FocusNode moves keyboard focus to a node.
func (inst *Client) FocusNode(nodeID uint64) (err error) {
	return inst.action(nodeID, ActionFocus, "")
}

// SetNodeValue sets a widget's value directly — sliders and drag values take a
// numeric string, text edits the literal text.
func (inst *Client) SetNodeValue(nodeID uint64, value string) (err error) {
	return inst.action(nodeID, ActionSetValue, value)
}

// ScrollNodeIntoView brings a node into the visible area, which is how a driver
// reaches a widget the layout has scrolled away.
func (inst *Client) ScrollNodeIntoView(nodeID uint64) (err error) {
	return inst.action(nodeID, ActionScrollIntoView, "")
}

func (inst *Client) action(nodeID uint64, action uint32, value string) (err error) {
	return inst.SendInput(&InputEvent{
		Event: &InputEvent_AccesskitAction{AccesskitAction: &AccessKitAction{
			NodeId: nodeID,
			Action: action,
			Value:  value,
		}},
	})
}

// MoveMouse and ClickAt are the coordinate fallback, for painter-only widgets
// (a timeline, a treemap, a map) that have no accessibility node at all.
// Prefer the node actions above wherever a node exists: a coordinate that has
// gone stale still lands somewhere, and the wrong widget answers.
func (inst *Client) MoveMouse(x, y float32) (err error) {
	return inst.SendInput(&InputEvent{
		Event: &InputEvent_MouseMove{MouseMove: &MouseMove{X: x, Y: y}},
	})
}

// ClickAt presses and releases the primary button at a position. The events are
// sent back to back; the host applies every event queued since the last pass in
// one batch, so egui sees the press and release together.
func (inst *Client) ClickAt(x, y float32) (err error) {
	return inst.PointerClick(x, y, ButtonPrimary, 1, 0)
}

// Pointer buttons, in the wire's numbering — egui::PointerButton order, which
// is not the DOM's (see MouseButton in input.proto).
const (
	// ButtonPrimary is the left button on a right-handed mouse.
	ButtonPrimary uint32 = 0
	// ButtonSecondary is the button that opens a context menu.
	ButtonSecondary uint32 = 1
	// ButtonMiddle is the wheel button.
	ButtonMiddle uint32 = 2
	// ButtonExtra1 is the first side button, "back" by convention.
	ButtonExtra1 uint32 = 3
	// ButtonExtra2 is the second side button, "forward" by convention.
	ButtonExtra2 uint32 = 4
)

// PointerClick is [Client.ClickAt] with the button, the click count and the
// held modifiers chosen: a secondary click opens a context menu, count 2 is a
// double click. There is no AccessKit action for either, so these are
// positions even when the caller started from a node. The presses of a
// multi-click go out back to back like a single click's; egui counts clicks by
// the time between them, and events of one pass share a timestamp.
func (inst *Client) PointerClick(x, y float32, button uint32, count int, modifiers uint32) (err error) {
	if err = inst.MoveMouse(x, y); err != nil {
		return err
	}
	if count < 1 {
		count = 1
	}
	for i := 0; i < count; i++ {
		for _, pressed := range []bool{true, false} {
			err = inst.SendInput(&InputEvent{
				Event: &InputEvent_MouseButton{MouseButton: &MouseButton{
					X: x, Y: y, Button: button, Pressed: pressed, Modifiers: modifiers,
				}},
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// TypeText sends printable text to the focused widget.
func (inst *Client) TypeText(text string) (err error) {
	return inst.SendInput(&InputEvent{
		Event: &InputEvent_Text{Text: &TextInput{Text: text}},
	})
}

// PressKey sends a key down/up pair. Names follow the browser's
// KeyboardEvent.key, which is also what egui::Key::from_name accepts
// ("Enter", "ArrowDown", "A").
func (inst *Client) PressKey(key string, modifiers uint32) (err error) {
	for _, pressed := range []bool{true, false} {
		err = inst.SendInput(&InputEvent{
			Event: &InputEvent_Key{Key: &KeyEvent{
				Key: key, Pressed: pressed, Modifiers: modifiers,
			}},
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Scroll sends a wheel delta in points at the current pointer position.
func (inst *Client) Scroll(dx, dy float32) (err error) {
	return inst.SendInput(&InputEvent{
		Event: &InputEvent_MouseWheel{MouseWheel: &MouseWheel{Dx: dx, Dy: dy}},
	})
}

// Drag presses the primary button at (x0, y0), moves the pointer to (x1, y1)
// in `steps` evenly spaced moves spread over `dur`, and releases there. The
// press goes out on its own and every move waits its share of `dur` via
// [Client.Idle] so keepalive pings are answered during long drags. steps < 1
// becomes one move; dur <= 0 sends the moves without pausing.
func (inst *Client) Drag(x0, y0, x1, y1 float32, steps int, dur time.Duration) (err error) {
	if err = inst.MoveMouse(x0, y0); err != nil {
		return err
	}
	if err = inst.mouseButton(x0, y0, true); err != nil {
		return err
	}
	path := dragPath(x0, y0, x1, y1, steps)
	var pause time.Duration
	if dur > 0 {
		pause = dur / time.Duration(len(path))
	}
	for _, p := range path {
		if pause > 0 {
			if err = inst.Idle(pause); err != nil {
				return err
			}
		}
		if err = inst.MoveMouse(p[0], p[1]); err != nil {
			return err
		}
	}
	return inst.mouseButton(x1, y1, false)
}

func (inst *Client) mouseButton(x, y float32, pressed bool) (err error) {
	return inst.SendInput(&InputEvent{
		Event: &InputEvent_MouseButton{MouseButton: &MouseButton{
			X: x, Y: y, Button: 0, Pressed: pressed,
		}},
	})
}

// dragPath is the `steps` pointer positions a drag from (x0, y0) to (x1, y1)
// visits after the press, the last of them the end point itself. steps < 1 is
// treated as 1.
func dragPath(x0, y0, x1, y1 float32, steps int) (path [][2]float32) {
	if steps < 1 {
		steps = 1
	}
	path = make([][2]float32, steps)
	for i := 1; i <= steps; i++ {
		t := float32(i) / float32(steps)
		path[i-1] = [2]float32{x0 + (x1-x0)*t, y0 + (y1-y0)*t}
	}
	return
}

// SetCadence switches the host's render cadence: 0 = continuous, 1 = reactive.
//
// Reactive is the default and the right one for a served deployment, but a
// driver waiting on an animation or a debounced fetch may want the host
// producing steadily.
func (inst *Client) SetCadence(cadence uint32) (err error) {
	if err = inst.requireActive(); err != nil {
		return err
	}
	return inst.sendControl(&SessionControl{
		Control: &SessionControl_SetCadence{SetCadence: &SetCadence{Cadence: cadence}},
	})
}

// Resize asks the host for a different logical viewport. The host clamps and
// re-announces its hello, which [Client.Hello] then reflects.
func (inst *Client) Resize(width, height, scale float32) (err error) {
	if err = inst.requireActive(); err != nil {
		return err
	}
	return inst.sendControl(&SessionControl{
		Control: &SessionControl_ViewportResize{ViewportResize: &ViewportResize{
			LogicalWidth: width, LogicalHeight: height, PixelScale: scale,
		}},
	})
}
