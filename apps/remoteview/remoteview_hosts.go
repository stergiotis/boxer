package remoteview

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/net/loopback"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// Protocol is what the screens' endpoints speak: the carrier's WebSocket.
const Protocol = "screen"

const (
	defaultPort     = "8089"
	thisMachineText = "This machine"
	hostWidth       = 180
	portWidth       = 60
)

// ScreenHosts names the hosts a window can watch beside this machine's.
var ScreenHosts = env.NewString(env.Spec{
	Name: "BOXER_SCREEN_HOSTS",
	Description: "the headless hosts the remote viewer offers, as name=url entries separated by spaces; a url is " +
		"ssh://[user@]host[:port]/127.0.0.1:8089, the address as the SSH host sees it, or tcp://127.0.0.1:8089 for one on this machine",
	Category: env.CategoryE("boxer-remoteview"),
})

func init() {
	streamegress.Register(streamegress.SourceSpec{
		Protocol:    Protocol,
		Description: "Headless hosts whose screen the remote viewer shows",
		Resolve:     func() (specs []streamegress.EndpointSpec) { return streamegress.ParseList(ScreenHosts.Get()) },
	})
}

// target is the host the window is set to: an endpoint's name, and for this
// machine the port as typed.
type target struct {
	endpoint string
	port     string
}

func (inst target) local() (yes bool) { return inst.endpoint == streamegress.EndpointLocal }

// parsePort reads the port of a host on this machine.
func (inst target) parsePort() (port uint16, err error) {
	n, err := strconv.ParseUint(strings.TrimSpace(inst.port), 10, 16)
	if err != nil || n == 0 {
		return 0, eh.Errorf("the port is not a number from 1 to 65535")
	}
	return uint16(n), nil
}

// hostKey is the persisted key of the host the window connected to last.
const hostKey = "host"

// String is the target as it is stored, in the form of the seed variable.
func (inst target) String() (s string) {
	if inst.local() {
		return net.JoinHostPort("127.0.0.1", strings.TrimSpace(inst.port))
	}
	return inst.endpoint
}

// recallHost sets the window to the host it connected to last, without
// connecting. One that is no longer configured leaves it at this machine.
func (inst *App) recallHost() {
	if inst.storage == nil {
		return
	}
	raw, found, err := inst.storage.Get(inst.ioCtx, hostKey)
	if err == nil && found {
		var t target
		if t, err = parseSeed(string(raw), inst.hosts); err == nil {
			inst.target = t
		}
	}
	if err != nil {
		inst.log.Info().Err(err).Msg("remoteview: the last host is not offered again")
	}
}

func (inst *App) rememberHost() {
	if inst.storage == nil {
		return
	}
	if err := inst.storage.Set(inst.ioCtx, hostKey, []byte(inst.target.String())); err != nil {
		inst.log.Warn().Err(err).Msg("remoteview: the host was not stored")
	}
}

// reason says in a sentence, without its full stop, why there is no
// connection.
func reason(err error) (s string) {
	var refused *streamegress.RefusedError
	var ssh *streamegress.SSHError
	var timeout net.Error
	switch {
	case errors.Is(err, streamegress.ErrUnavailable):
		s = streamegress.ErrUnavailable.Error()
	case errors.As(err, &ssh):
		s = ssh.Error()
	case errors.As(err, &refused):
		s = refused.Error()
	case errors.Is(err, syscall.ECONNREFUSED):
		s = "nothing answers at this address"
	case errors.Is(err, carrierclient.ErrSilent):
		s = "the host has gone silent"
	case errors.Is(err, carrierwatch.ErrBehind):
		s = "the host does not take the input fast enough"
	case errors.Is(err, carrierwatch.ErrGap):
		s = "part of the video did not arrive"
	case errors.Is(err, carrierwatch.ErrNoPicture):
		s = "the host's video gives no picture here"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		s = "the host did not answer in time"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		s = "the host ended the connection"
	default:
		s = "there is no connection to the host"
	}
	first, size := utf8.DecodeRuneInString(s)
	return strings.TrimSuffix(string(unicode.ToUpper(first))+s[size:], ".")
}

// parseSeed reads the seed variable: the name of an endpoint, or the address
// of a host on this machine.
func parseSeed(seed string, hosts []streamegress.EndpointRecord) (t target, err error) {
	for _, h := range hosts {
		if h.Name == seed && h.Name != streamegress.EndpointLocal {
			return target{endpoint: seed, port: defaultPort}, nil
		}
	}
	host, port, err := net.SplitHostPort(seed)
	if err != nil {
		return t, eb.Build().Str("host", seed).Errorf("this is neither the name of a configured host nor a host and a port")
	}
	if !loopback.IsHost(host) {
		return t, eb.Build().Str("host", host).Errorf("an address has to be on this machine; a host on another one is configured by name")
	}
	return target{endpoint: streamegress.EndpointLocal, port: port}, nil
}

// ownScreen refuses the carrier this process itself is served on: the window
// would show itself, and every picture it draws would cause the next. address
// is the endpoint's, which says nothing of an SSH host that leads back here.
func ownScreen(address string, listen string) (err error) {
	rest, ok := strings.CutPrefix(address, "tcp://")
	if !ok || listen == "" {
		return nil
	}
	_, watched, err := net.SplitHostPort(rest)
	if err != nil {
		return nil // this machine without a port
	}
	_, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return nil // not an address a carrier can be on
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil
	}
	// The carrier is on the port it is given and on the next one.
	if watched == strconv.Itoa(port) || watched == strconv.Itoa(port+1) {
		return eb.Build().Str("listen", listen).Errorf("this is the address this window itself is served on")
	}
	return nil
}

// opener is what the watcher connects with: the runtime opens the connection.
func (inst *App) opener(t target, listen string) (open func(ctx context.Context) (net.Conn, error), err error) {
	req := streamegress.Request{Purpose: "show the host's screen"}
	address := ""
	if t.local() {
		if req.Port, err = t.parsePort(); err != nil {
			return nil, err
		}
		address = "tcp://127.0.0.1:" + strconv.Itoa(int(req.Port))
	} else {
		for _, h := range inst.hosts {
			if h.Name == t.endpoint {
				if h.Error != "" {
					return nil, eb.Build().Str("endpoint", h.Name).Errorf("this host is not configured in a usable way: %w", errors.New(h.Error))
				}
				address = h.Address
				break
			}
		}
	}
	if err = ownScreen(address, listen); err != nil {
		return nil, err
	}
	bus := inst.bus
	return func(ctx context.Context) (net.Conn, error) {
		return streamegress.Open(ctx, bus, Protocol, t.endpoint, req)
	}, nil
}

func hostText(name string) (s string) {
	if name == streamegress.EndpointLocal {
		return thisMachineText
	}
	return name
}

// tipHost is about the choice while a host is watched.
const tipHost = "Choosing another host connects to it."

// renderHost draws the choice of a host; while one is watched, choosing another
// changes to it. It reports that Enter was pressed in the port's field.
func (inst *App) renderHost(live bool) (entered bool) {
	c.Label("Host").Selectable(false).Send()
	switch {
	case len(inst.hosts) < 2:
		c.Label(hostText(inst.target.endpoint)).Selectable(false).Send()
	case live:
		for range c.HoverText(tipHost).KeepIter() {
			if inst.chooseHost() {
				inst.connect()
			}
		}
	default:
		inst.chooseHost()
	}
	if !inst.target.local() {
		return false
	}
	if live {
		c.Label("Port " + inst.target.port).Selectable(false).Send()
		return false
	}
	c.Label("Port").Selectable(false).Send()
	c.TextEdit(inst.ids.PrepareStr("port"), inst.target.port, false).
		AccessibleName("Port").
		HintText(defaultPort).
		DesiredWidth(portWidth).
		CaptureKeys(uint64(keycodes.MaskOf(keycodes.Enter))).
		SendRespVal(&inst.target.port)
	handle := widgethandle.Make(inst.ids.PrepareStr("port").Derive())
	return len(c.CurrentApplicationState.StateManager.GetCapturedKeys(handle)) > 0
}

// chooseHost draws the list and says that another host was chosen.
func (inst *App) chooseHost() (changed bool) {
	for range c.ComboBox(inst.ids.PrepareStr("host"), c.WidgetText().Text("").Keep(), c.WidgetText().Text(hostText(inst.target.endpoint)).Keep()).Width(hostWidth).KeepIter() {
		seen := map[string]bool{}
		for _, h := range inst.hosts {
			if seen[h.Name] {
				continue // listed for its error, which the service's table shows
			}
			seen[h.Name] = true
			chosen := h.Name == inst.target.endpoint
			if c.Button(inst.ids.PrepareStr("host-"+h.Name), c.Atoms().Text(hostText(h.Name)).Keep()).
				Selected(chosen).FrameWhenInactive(!chosen).Frame(true).SendResp().HasPrimaryClicked() && !chosen {
				inst.target.endpoint, changed = h.Name, true
			}
		}
	}
	return changed
}
