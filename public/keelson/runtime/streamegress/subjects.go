// Package streamegress is connections to named endpoints as a keelson
// capability (ADR-0447): the `runtime.net.stream.open.<protocol>.<endpoint>`
// request family a hosted app asks for a connection through, the host-wide
// registry of sources the endpoints come from, and the host-side service that
// dials.
//
// An endpoint is a name for an address on this machine or for one an SSH host
// can reach. The deployment names them; an app declares the ones it uses in
// its manifest ([ClientCaps], [ProtocolCaps]), and the bus's publish check is
// the enforcement. The reply to a request is a token that [Open] redeems in
// this process for a [net.Conn]. The bytes never travel on the bus.
package streamegress

import (
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

// ServiceAppId is the identity the host's service holds on the bus.
const ServiceAppId app.AppIdT = "runtime.stream"

const (
	// SubjectPrefix precedes the protocol and the endpoint name.
	SubjectPrefix = "runtime.net.stream.open."
	// SubjectAll is the service's subscription pattern.
	SubjectAll = "runtime.net.stream.open.*.*"
)

// EndpointLocal is the endpoint every protocol has: a port on this machine
// that the request names.
const EndpointLocal = "local"

// The introspection tables: TableStreams has the connections this process
// was asked for, and TableEndpoints the one of the endpoints as resolved.
const (
	TableStreams   = "streams"
	TableEndpoints = "stream_endpoints"
)

// ConnectBudget is how long a caller should allow between [Open] and the
// first bytes from the other side. A connection over SSH is handed out while
// ssh is still connecting and logging in, maybe through a jump host, so its
// first read waits for that.
const ConnectBudget = 20 * time.Second

// Subject is the request subject for an endpoint of a protocol.
func Subject(protocol string, endpoint string) (subject string) {
	return SubjectPrefix + protocol + "." + endpoint
}

// ServiceCaps is what the host's service holds: the requests to serve and
// the inboxes to answer on.
func ServiceCaps() (caps []app.SubjectFilter) {
	return []app.SubjectFilter{
		{Pattern: SubjectAll, Direction: app.CapDirectionSub, Reason: "stream: serve requests for a connection"},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub, Reason: "stream: reply to inboxes"},
	}
}

// ClientCaps is what an app declares in Manifest.Caps for one endpoint.
func ClientCaps(protocol string, endpoint string, reason string) (caps []app.SubjectFilter) {
	return []app.SubjectFilter{
		{Pattern: Subject(protocol, endpoint), Direction: app.CapDirectionPub, Reason: reason},
	}
}

// ProtocolCaps is what an app declares for every endpoint of one protocol,
// for an app that lets a person choose among them.
func ProtocolCaps(protocol string, reason string) (caps []app.SubjectFilter) {
	return ClientCaps(protocol, "*", reason)
}
