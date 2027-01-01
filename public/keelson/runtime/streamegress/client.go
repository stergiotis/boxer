package streamegress

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// replyTimeout bounds the wait for the service. A service in this process
// answers within the call; where nothing serves the subject the caller waits
// this long to learn it.
const replyTimeout = 2 * time.Second

// Request says what a connection is for.
type Request struct {
	// Purpose names why, for the table of connections.
	Purpose string
	// Port is the port on this machine, for [EndpointLocal] only.
	Port uint16
	// OnBehalfOf is set when an agent's call caused the request. The service
	// refuses those. Carry OperationCall.OnBehalfOf here.
	OnBehalfOf *app.OnBehalfOf
}

// RefusedError is a request the service declined.
type RefusedError struct {
	Reason string
}

func (inst *RefusedError) Error() (s string) { return inst.Reason }

// ErrUnavailable is wrapped by the error of [Open] when the request reached no
// service: the app has no bus, may not ask, or nothing serves connections.
var ErrUnavailable = errors.New("this application opens no connections")

// Final says of an error of [Open], or of the connection it returned, that
// trying again fails the same way until a person has changed something. A login
// counts, because servers lock out who repeats it.
func Final(err error) (yes bool) {
	if refused := (*RefusedError)(nil); errors.Is(err, ErrUnavailable) || errors.As(err, &refused) {
		return true
	}
	if ssh := (*SSHError)(nil); errors.As(err, &ssh) {
		switch ssh.Kind {
		case SSHFailureHostKeyUnknown, SSHFailureHostKeyChanged, SSHFailureLogin, SSHFailureForwardRefused:
			return true
		case SSHFailureTarget, SSHFailureOther:
		}
	}
	return false
}

// Open asks the host for a connection to an endpoint and opens it. The caller
// owns the connection and closes it. A refusal is a *[RefusedError]; a request
// that got no answer, as for an endpoint the manifest does not declare, wraps
// [ErrUnavailable].
//
// ctx bounds opening, not the connection. Over SSH the connection is returned
// while ssh is still connecting: see [ConnectBudget] for the first read, whose
// error is an *[SSHError] when ssh does not get there.
//
// It waits on the bus and the network, so it is called off the render path.
func Open(ctx context.Context, bus app.BusI, protocol string, endpoint string, r Request) (c net.Conn, err error) {
	if bus == nil {
		return nil, eh.Errorf("streamegress: the app has no bus: %w", ErrUnavailable)
	}
	if !ValidName(protocol) || !ValidName(endpoint) {
		return nil, &RefusedError{Reason: "the protocol or the endpoint has a name that none can have"}
	}
	req := wireRequest{V: wireVersion, Purpose: r.Purpose, Port: r.Port}
	if r.OnBehalfOf != nil {
		req.OnBehalfTask = r.OnBehalfOf.Task
		if req.OnBehalfTask == "" {
			req.OnBehalfTask = "unnamed"
		}
	}
	payload, err := buscodec.Encode(req)
	if err != nil {
		return nil, eh.Errorf("streamegress: encode: %w", err)
	}
	raw, err := app.RequestWithin(ctx, bus, replyTimeout, Subject(protocol, endpoint), payload)
	if err != nil {
		return nil, eb.Build().Str("protocol", protocol).Str("endpoint", endpoint).Errorf("unable to ask the host for a connection: %w", errors.Join(ErrUnavailable, err))
	}
	rep, err := buscodec.Decode[wireReply](raw)
	if err != nil {
		return nil, eh.Errorf("streamegress: decode: %w", err)
	}
	if rep.Refused {
		return nil, &RefusedError{Reason: rep.Reason}
	}
	return redeem(ctx, rep.Token)
}
