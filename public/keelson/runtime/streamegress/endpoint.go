package streamegress

import (
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
	"github.com/stergiotis/boxer/public/net/loopback"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// EndpointSpec is one endpoint as the deployment writes it.
type EndpointSpec struct {
	// Name is the subject token, [a-z0-9_-]+.
	Name string
	// URL is tcp://<loopback address>:<port> or
	// ssh://[user@]host[:port]/<address>:<port>.
	URL string
}

// SourceSpec registers where the endpoints of a protocol come from.
type SourceSpec struct {
	// Protocol is the subject token, [a-z0-9_-]+, for what is spoken there.
	Protocol string
	// Description says what the protocol is for, for the stream_endpoints
	// table.
	Description string
	// Resolve returns the endpoints beside [EndpointLocal]. It runs when the
	// host starts, so it can read the environment registry (ADR-0009).
	Resolve func() (specs []EndpointSpec)
}

// ParseList reads endpoints from the form an environment variable carries:
// name=url entries separated by white space. An entry without a url is kept,
// so that it is listed with its error instead of being lost.
func ParseList(list string) (specs []EndpointSpec) {
	for entry := range strings.FieldsSeq(list) {
		name, raw, _ := strings.Cut(entry, "=")
		specs = append(specs, EndpointSpec{Name: name, URL: raw})
	}
	return
}

var tokenRe = regexp.MustCompile(`^[a-z0-9_-]+$`)

// ValidName says name can be a subject token.
func ValidName(name string) (ok bool) { return tokenRe.MatchString(name) }

// Host and user names reach the ssh command line and, through it, the
// commands a person's SSH configuration builds from them, so only what names
// are made of passes, and nothing that reads as an option.
var (
	hostRe = regexp.MustCompile(`^[A-Za-z0-9_.:][A-Za-z0-9_.:-]*$`)
	userRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.+-]*$`)
)

// address is a parsed endpoint URL.
type address struct {
	// sshHost is empty for an address on this machine.
	sshHost string
	sshUser string
	sshPort string
	// target is host:port, as this machine or the SSH host sees it.
	target string
}

func (inst address) overSSH() (yes bool) { return inst.sshHost != "" }

// destination is the SSH host as a person gives it to ssh.
func (inst address) destination() (s string) {
	if inst.sshUser != "" {
		return inst.sshUser + "@" + inst.sshHost
	}
	return inst.sshHost
}

// String is the address as a URL.
func (inst address) String() (s string) {
	if !inst.overSSH() {
		return "tcp://" + inst.target
	}
	host := inst.sshHost
	switch {
	case inst.sshPort != "":
		host = net.JoinHostPort(host, inst.sshPort)
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	if inst.sshUser != "" {
		host = inst.sshUser + "@" + host
	}
	return "ssh://" + host + "/" + inst.target
}

// parseAddress reads an endpoint URL. Its errors never quote the URL, which
// may hold a password someone wrote into it by mistake.
func parseAddress(raw string) (a address, err error) {
	if raw == "" {
		return a, eh.Errorf("the endpoint has no address; write name=ssh://host/127.0.0.1:8089")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return a, eh.Errorf("the address does not read as a URL")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return a, eh.Errorf("the address has more than a host and a target")
	}
	if _, has := u.User.Password(); has {
		return a, eh.Errorf("the address holds a password; ssh takes its keys from the agent or from files")
	}
	switch u.Scheme {
	case "tcp":
		if u.User != nil || (u.Path != "" && u.Path != "/") {
			return a, eh.Errorf("a tcp:// address is a host and a port")
		}
		if a.target, err = parseTarget(u.Host); err != nil {
			return a, err
		}
		if !loopback.IsHost(u.Hostname()) {
			return address{}, eh.Errorf("a tcp:// address must be on this machine, because the connection has no encryption; use ssh:// for another one")
		}
		return a, nil
	case "ssh":
		if !hostRe.MatchString(u.Hostname()) {
			return a, eh.Errorf("the SSH host is missing or not a host name")
		}
		if user := u.User.Username(); user != "" && !userRe.MatchString(user) {
			return a, eh.Errorf("the SSH user has characters a user name does not have; set it in the SSH configuration instead")
		}
		if u.Port() != "" && !validPort(u.Port()) {
			return a, eh.Errorf("the SSH port is not a port number")
		}
		target, terr := parseTarget(strings.TrimPrefix(u.Path, "/"))
		if terr != nil {
			return a, terr
		}
		return address{sshHost: u.Hostname(), sshUser: u.User.Username(), sshPort: u.Port(), target: target}, nil
	}
	return a, eh.Errorf("the address starts with neither tcp:// nor ssh://")
}

func parseTarget(raw string) (target string, err error) {
	host, port, err := net.SplitHostPort(raw)
	if err != nil || !hostRe.MatchString(host) || !validPort(port) {
		return "", eh.Errorf("the address to connect to is not a host and a port such as 127.0.0.1:8089")
	}
	return net.JoinHostPort(host, port), nil
}

func validPort(s string) (ok bool) {
	n, err := strconv.ParseUint(s, 10, 16)
	return err == nil && n > 0
}

var registry struct {
	mu    sync.Mutex
	specs []SourceSpec
}

// Register adds a source to the host-wide registry from a package's init. A
// bad or duplicate protocol is recorded as a registration failure, which
// stops a host from starting (ADR-0396 §2).
func Register(spec SourceSpec) {
	registration.Fail("streamegress.Register", Add(spec))
}

// Add is [Register] returning the refusal instead of recording it.
func Add(spec SourceSpec) (err error) {
	if !ValidName(spec.Protocol) {
		return eb.Build().Str("protocol", spec.Protocol).Errorf("streamegress: invalid protocol name %q", spec.Protocol) //boxer:lint disable=CS013 reason="a registration or manifest refusal is read as text when a host refuses to start: the name it refuses belongs in the message"
	}
	if spec.Resolve == nil {
		return eb.Build().Str("protocol", spec.Protocol).Errorf("streamegress: protocol %q has no resolve function", spec.Protocol) //boxer:lint disable=CS013 reason="a registration or manifest refusal is read as text when a host refuses to start: the name it refuses belongs in the message"
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for _, s := range registry.specs {
		if s.Protocol == spec.Protocol {
			return eb.Build().Str("protocol", spec.Protocol).Errorf("streamegress: protocol %q is registered twice", spec.Protocol) //boxer:lint disable=CS013 reason="a registration or manifest refusal is read as text when a host refuses to start: the name it refuses belongs in the message"
		}
	}
	registry.specs = append(registry.specs, spec)
	return nil
}

// Registered returns the registry, sorted by protocol.
func Registered() (specs []SourceSpec) {
	registry.mu.Lock()
	specs = slices.Clone(registry.specs)
	registry.mu.Unlock()
	slices.SortFunc(specs, func(a, b SourceSpec) int { return strings.Compare(a.Protocol, b.Protocol) })
	return
}

// endpoint is one endpoint as resolved. err is why it cannot be served;
// requests to it are refused with this reason.
type endpoint struct {
	protocol    string
	name        string
	description string
	addr        address
	// anyPort marks [EndpointLocal], whose port the request names.
	anyPort bool
	err     error
}

func (inst *endpoint) subject() (s string) { return Subject(inst.protocol, inst.name) }

// address is the endpoint's address for a table; empty when it has none that
// reads.
func (inst *endpoint) address() (s string) {
	switch {
	case inst.anyPort:
		return "tcp://127.0.0.1"
	case inst.addr.target == "":
		return ""
	}
	return inst.addr.String()
}

// local says that a connection to the endpoint stays on this machine.
func (inst *endpoint) local() (yes bool) {
	return inst.anyPort || (inst.addr.target != "" && !inst.addr.overSSH())
}

// resolveSources lists the endpoints of every source, in source order and
// with [EndpointLocal] first. Entries that cannot be served are listed too.
func resolveSources(sources []SourceSpec) (eps []*endpoint) {
	for _, src := range sources {
		eps = append(eps, &endpoint{protocol: src.Protocol, name: EndpointLocal, description: src.Description, anyPort: true})
		seen := map[string]bool{EndpointLocal: true}
		for _, spec := range src.Resolve() {
			ep := &endpoint{protocol: src.Protocol, name: spec.Name, description: src.Description}
			switch {
			case !ValidName(spec.Name):
				ep.err = eh.Errorf("the name has characters other than a-z, 0-9, _ and -")
			case spec.Name == EndpointLocal:
				ep.err = eh.Errorf("the name local stands for this machine and cannot be given")
			case seen[spec.Name]:
				ep.err = eh.Errorf("the name is given twice, and the first one counts")
			default:
				ep.addr, ep.err = parseAddress(spec.URL)
			}
			seen[spec.Name] = true
			eps = append(eps, ep)
		}
	}
	return
}

// DeclaredEndpoint is an endpoint as the cell declaration lists it
// (ADR-0312 §SD1).
type DeclaredEndpoint struct {
	Protocol string
	Name     string
	// Local says that the connection stays on this machine, so the endpoint
	// is no sink.
	Local bool
}

// DeclaredEndpoints resolves every registered source for the cell
// declaration, before any service starts. An endpoint that cannot be served
// is left out: no byte reaches it.
func DeclaredEndpoints() (out []DeclaredEndpoint) {
	for _, ep := range resolveSources(Registered()) {
		if ep.err == nil {
			out = append(out, DeclaredEndpoint{Protocol: ep.protocol, Name: ep.name, Local: ep.local()})
		}
	}
	return
}
