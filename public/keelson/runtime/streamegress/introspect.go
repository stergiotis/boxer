package streamegress

import (
	"context"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
)

// StateE is where a connection stands.
type StateE uint8

const (
	// StateGranted: the token was handed out and not redeemed.
	StateGranted StateE = iota
	StateOpen
	// StateEnded: closed, or never opened after it was granted.
	StateEnded
	StateRefused
)

func (inst StateE) String() (s string) {
	switch inst {
	case StateGranted:
		return "granted"
	case StateOpen:
		return "open"
	case StateEnded:
		return "ended"
	case StateRefused:
		return "refused"
	}
	return "?"
}

// StreamRecord is one connection the service was asked for (ADR-0447 §SD4).
type StreamRecord struct {
	Id             uint64
	At             time.Time
	Sender         app.AppIdT
	SenderInstance uint64
	Protocol       string
	Endpoint       string
	// Address is the endpoint as a URL, empty when it has none that reads.
	Address string
	Purpose string
	State   StateE
	// OpenedAt and EndedAt are zero before they happen.
	OpenedAt, EndedAt time.Time
	// BytesIn came from the other side and BytesOut went to it.
	BytesIn, BytesOut uint64
	// Reason is why it was refused or ended; empty when the app closed it.
	Reason string
}

// EndpointRecord is one endpoint as the host resolved it.
type EndpointRecord struct {
	Protocol    string
	Name        string
	Description string
	Address     string
	// Local says that the connection stays on this machine.
	Local bool
	// Error is why the endpoint cannot be used; empty when it can.
	Error string
}

// Streams returns the kept records, oldest first.
func (inst *Service) Streams() (recs []StreamRecord) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	recs = make([]StreamRecord, 0, len(inst.streams))
	for _, st := range inst.streams {
		recs = append(recs, StreamRecord{
			Id: st.id, At: st.at, Sender: st.sender, SenderInstance: st.instance, Protocol: st.protocol, Endpoint: st.endpoint,
			Address: st.address, Purpose: st.purpose, State: st.state, OpenedAt: st.opened, EndedAt: st.ended,
			BytesIn: st.received.Load(), BytesOut: st.wrote.Load(), Reason: st.reason,
		})
	}
	return
}

// Endpoints returns the endpoints as resolved, by protocol and in the order
// the deployment gives them.
func (inst *Service) Endpoints() (recs []EndpointRecord) { return recordsOf(inst.endpoints) }

// EndpointsOf resolves one protocol's endpoints from the registry, for an app
// that offers them for a choice.
func EndpointsOf(protocol string) (recs []EndpointRecord) {
	for _, src := range Registered() {
		if src.Protocol == protocol {
			return recordsOf(resolveSources([]SourceSpec{src}))
		}
	}
	return nil
}

func recordsOf(eps []*endpoint) (recs []EndpointRecord) {
	recs = make([]EndpointRecord, 0, len(eps))
	for _, ep := range eps {
		rec := EndpointRecord{Protocol: ep.protocol, Name: ep.name, Description: ep.description, Address: ep.address(), Local: ep.local()}
		if ep.err != nil {
			rec.Error = ep.err.Error()
		}
		recs = append(recs, rec)
	}
	return
}

// StreamsI is the read side the introspection providers need.
type StreamsI interface {
	Streams() []StreamRecord
	Endpoints() []EndpointRecord
}

// RegisterIntrospect registers keelson('streams') and
// keelson('stream_endpoints') over svc; nil leaves both empty rather than
// absent.
func RegisterIntrospect(reg *introspect.Registry, svc StreamsI) (err error) {
	if err = reg.Register(streamsProvider{svc: svc}); err != nil {
		return
	}
	return reg.Register(endpointsProvider{svc: svc})
}

type streamsProvider struct{ svc StreamsI }

func (streamsProvider) Name() string                         { return TableStreams }
func (streamsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (streamsProvider) Schema() *arrow.Schema                { return streamsTable(nil).Schema() }

func (p streamsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var rows []StreamRecord
	if p.svc != nil {
		rows = p.svc.Streams()
	}
	return streamsTable(rows).Build(proj, len(rows)), nil
}

func stamp(t time.Time) (s string) {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func streamsTable(rows []StreamRecord) *introspect.Table {
	return introspect.NewTable().
		Uint64("id", func(i int) uint64 { return rows[i].Id }).
		String("at", func(i int) string { return stamp(rows[i].At) }).
		String("app_id", func(i int) string { return string(rows[i].Sender) }).
		Uint64("instance_key", func(i int) uint64 { return rows[i].SenderInstance }).
		String("protocol", func(i int) string { return rows[i].Protocol }).
		String("endpoint", func(i int) string { return rows[i].Endpoint }).
		String("address", func(i int) string { return rows[i].Address }).
		String("purpose", func(i int) string { return rows[i].Purpose }).
		String("state", func(i int) string { return rows[i].State.String() }).
		String("opened_at", func(i int) string { return stamp(rows[i].OpenedAt) }).
		String("ended_at", func(i int) string { return stamp(rows[i].EndedAt) }).
		Uint64("bytes_in", func(i int) uint64 { return rows[i].BytesIn }).
		Uint64("bytes_out", func(i int) uint64 { return rows[i].BytesOut }).
		String("reason", func(i int) string { return rows[i].Reason })
}

type endpointsProvider struct{ svc StreamsI }

func (endpointsProvider) Name() string                         { return TableEndpoints }
func (endpointsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (endpointsProvider) Schema() *arrow.Schema                { return endpointsTable(nil).Schema() }

func (p endpointsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var rows []EndpointRecord
	if p.svc != nil {
		rows = p.svc.Endpoints()
	}
	return endpointsTable(rows).Build(proj, len(rows)), nil
}

func endpointsTable(rows []EndpointRecord) *introspect.Table {
	return introspect.NewTable().
		String("protocol", func(i int) string { return rows[i].Protocol }).
		String("name", func(i int) string { return rows[i].Name }).
		String("subject", func(i int) string { return Subject(rows[i].Protocol, rows[i].Name) }).
		String("description", func(i int) string { return rows[i].Description }).
		String("address", func(i int) string { return rows[i].Address }).
		Bool("local", func(i int) bool { return rows[i].Local }).
		String("error", func(i int) string { return rows[i].Error })
}
