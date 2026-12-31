package streamegress

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

const (
	// maxPending bounds the tokens nobody redeemed yet; the oldest go first.
	maxPending = 64
	// tokenLife is how long a token can be redeemed.
	tokenLife = time.Minute
	// maxRecords bounds the record of connections. Open ones are kept
	// whatever their number.
	maxRecords = 1024
	// dialTimeout bounds connecting to an address on this machine.
	dialTimeout = 5 * time.Second
)

// Config is the service's configuration.
type Config struct {
	// Sources is the registry to serve; nil is [Registered].
	Sources []SourceSpec
}

// Service answers `runtime.net.stream.open.<protocol>.<endpoint>` and opens
// the connections it granted (ADR-0447). It resolves the registry once, at
// construction.
type Service struct {
	log       zerolog.Logger
	endpoints []*endpoint
	bySubject map[string]*endpoint
	busClient *inprocbus.Client
	unsub     func()

	ctx  context.Context
	stop context.CancelFunc

	mu      sync.Mutex
	closed  bool
	streams []*stream
	next    uint64
	live    map[*conn]struct{}
}

// stream is one request and what became of it. The service's lock guards the
// fields that change; the counters are atomic.
type stream struct {
	id       uint64
	at       time.Time
	sender   app.AppIdT
	instance uint64
	protocol string
	endpoint string
	address  string
	purpose  string

	state           StateE
	opened, ended   time.Time
	reason          string
	received, wrote atomic.Uint64
}

// grant is a token the service handed out and nobody redeemed yet.
type grant struct {
	token string
	svc   *Service
	st    *stream
	addr  address
}

// pending holds the unredeemed grants of every service in the process, oldest
// first, so that [Open] finds the service behind a token.
var pending struct {
	mu     sync.Mutex
	grants []grant
}

// NewService resolves the endpoints and subscribes. The connections it opens
// end with ctx. The caller MUST invoke Close.
func NewService(ctx context.Context, bus *inprocbus.Inst, log zerolog.Logger, cfg Config) (s *Service, err error) {
	if bus == nil {
		return nil, eh.Errorf("streamegress: nil bus")
	}
	sources := cfg.Sources
	if sources == nil {
		sources = Registered()
	}
	s = &Service{
		log:       log.With().Str("app", string(ServiceAppId)).Logger(),
		endpoints: resolveSources(sources),
		bySubject: map[string]*endpoint{},
		live:      map[*conn]struct{}{},
	}
	for _, ep := range s.endpoints {
		if _, has := s.bySubject[ep.subject()]; !has {
			s.bySubject[ep.subject()] = ep
		}
	}
	s.ctx, s.stop = context.WithCancel(ctx)
	s.busClient = bus.NewClient(ServiceAppId, ServiceCaps())
	s.unsub, err = s.busClient.Subscribe(SubjectAll, s.handleOpen)
	if err != nil {
		s.stop()
		if cerr := s.busClient.Close(); cerr != nil {
			s.log.Warn().Err(cerr).Msg("streamegress: closing the bus client after a failed subscribe")
		}
		return nil, eh.Errorf("streamegress: subscribe: %w", err)
	}
	return s, nil
}

// Close stops answering, drops the tokens nobody redeemed and ends every
// connection. Safe to call more than once.
func (inst *Service) Close() {
	inst.mu.Lock()
	if inst.closed {
		inst.mu.Unlock()
		return
	}
	inst.closed = true
	live := make([]*conn, 0, len(inst.live))
	for c := range inst.live {
		live = append(live, c)
	}
	inst.mu.Unlock()

	inst.unsub()
	_ = inst.busClient.Close()
	pending.mu.Lock()
	kept := pending.grants[:0]
	for _, g := range pending.grants {
		if g.svc != inst {
			kept = append(kept, g)
		}
	}
	clear(pending.grants[len(kept):])
	pending.grants = kept
	pending.mu.Unlock()
	for _, c := range live {
		inst.note(c.st, "the host is closing")
		_ = c.Close()
	}
	inst.stop()
}

func (inst *Service) handleOpen(msg *app.Msg) {
	if msg.Reply == "" {
		inst.log.Warn().Str("subject", msg.Subject).Msg("streamegress: request without reply, dropping")
		return
	}
	protocol, name, _ := strings.Cut(strings.TrimPrefix(msg.Subject, SubjectPrefix), ".")
	st := &stream{at: time.Now().UTC(), sender: msg.Sender, instance: msg.SenderInstance, protocol: protocol, endpoint: name}
	rep := wireReply{V: wireVersion}
	addr, reason := inst.admit(msg, st)
	if reason == "" {
		rep.Token = inst.grant(st, addr)
	} else {
		rep.Refused, rep.Reason = true, reason
		st.state, st.reason, st.ended = StateRefused, reason, st.at
		inst.log.Warn().Str("sender", string(msg.Sender)).Str("subject", msg.Subject).Str("reason", reason).Msg("streamegress: refused")
	}
	inst.record(st)
	if err := buscodec.Reply(inst.busClient.Publish, msg.Reply, rep); err != nil {
		inst.log.Error().Err(err).Str("sender", string(msg.Sender)).Msg("streamegress: publish reply")
	}
}

// admit decides a request and fills in what st says of it. An empty reason
// admits it.
func (inst *Service) admit(msg *app.Msg, st *stream) (addr address, reason string) {
	req, err := buscodec.Decode[wireRequest](msg.Payload)
	if err != nil {
		return addr, "malformed request: " + err.Error()
	}
	st.purpose = req.Purpose
	ep, ok := inst.bySubject[msg.Subject]
	if !ok {
		return addr, "this host has no endpoint " + st.endpoint + " for " + st.protocol
	}
	st.address = ep.address()
	switch {
	case ep.err != nil:
		return addr, "endpoint " + ep.name + " cannot be used: " + ep.err.Error()
	case req.OnBehalfTask != "":
		return addr, "an agent's work does not open connections"
	case ep.anyPort && req.Port == 0:
		return addr, "the request names no port on this machine"
	case !ep.anyPort && req.Port != 0:
		return addr, "endpoint " + ep.name + " has a port of its own"
	}
	addr = ep.addr
	if ep.anyPort {
		addr = address{target: net.JoinHostPort("127.0.0.1", strconv.Itoa(int(req.Port)))}
		st.address = addr.String()
	}
	return addr, ""
}

// grant mints the token that redeems st. It carries nothing: it is a key, not
// a description.
func (inst *Service) grant(st *stream, addr address) (token string) {
	token = rand.Text()
	pending.mu.Lock()
	defer pending.mu.Unlock()
	pending.grants = append(pending.grants, grant{token: token, svc: inst, st: st, addr: addr})
	if over := len(pending.grants) - maxPending; over > 0 {
		pending.grants = append(pending.grants[:0:0], pending.grants[over:]...)
	}
	return token
}

// record adds st, dropping the oldest record that is not of an open
// connection when there are too many.
func (inst *Service) record(st *stream) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.next++
	st.id = inst.next
	inst.streams = append(inst.streams, st)
	if len(inst.streams) <= maxRecords {
		return
	}
	for i, old := range inst.streams {
		if old.state != StateOpen {
			inst.streams = append(inst.streams[:i], inst.streams[i+1:]...)
			return
		}
	}
}

// redeem opens the granted connection and forgets the token.
func redeem(ctx context.Context, token string) (c net.Conn, err error) {
	var g grant
	pending.mu.Lock()
	for i := range pending.grants {
		if pending.grants[i].token == token {
			g = pending.grants[i]
			pending.grants = append(pending.grants[:i:i], pending.grants[i+1:]...)
			break
		}
	}
	pending.mu.Unlock()
	if g.svc == nil {
		return nil, eh.Errorf("streamegress: the grant is not one this process can redeem")
	}
	if time.Since(g.st.at) > tokenLife {
		return nil, eh.Errorf("streamegress: the grant has expired")
	}
	return g.svc.open(ctx, g.st, g.addr)
}

func (inst *Service) open(ctx context.Context, st *stream, addr address) (c net.Conn, err error) {
	var raw net.Conn
	if addr.overSSH() {
		// ssh lives as long as the service, not as long as the wish to open.
		raw, err = startSSH(inst.ctx, addr)
	} else {
		d := net.Dialer{Timeout: dialTimeout}
		raw, err = d.DialContext(ctx, "tcp", addr.target)
	}
	if err == nil && ctx.Err() != nil {
		_ = raw.Close()
		err = ctx.Err()
	}
	now := time.Now().UTC()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err == nil && inst.closed {
		_ = raw.Close()
		err = net.ErrClosed
	}
	if err != nil {
		st.state, st.ended, st.reason = StateEnded, now, err.Error()
		return nil, err
	}
	st.state, st.opened = StateOpen, now
	out := &conn{Conn: raw, svc: inst, st: st}
	inst.live[out] = struct{}{}
	inst.log.Info().Str("sender", string(st.sender)).Str("protocol", st.protocol).Str("endpoint", st.endpoint).
		Str("address", st.address).Uint64("stream", st.id).Msg("streamegress: opened")
	return out, nil
}

// note keeps the first reason a connection ended for.
func (inst *Service) note(st *stream, reason string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if st.reason == "" && st.state == StateOpen {
		st.reason = reason
	}
}

func (inst *Service) ended(c *conn) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if _, open := inst.live[c]; !open {
		return
	}
	delete(inst.live, c)
	c.st.state, c.st.ended = StateEnded, time.Now().UTC()
	inst.log.Info().Str("sender", string(c.st.sender)).Str("endpoint", c.st.endpoint).Uint64("stream", c.st.id).
		Uint64("bytesIn", c.st.received.Load()).Uint64("bytesOut", c.st.wrote.Load()).Str("reason", c.st.reason).Msg("streamegress: ended")
}

// conn counts what a connection carries and tells the service when it ends.
type conn struct {
	net.Conn
	svc *Service
	st  *stream
}

func (inst *conn) Read(p []byte) (n int, err error) {
	n, err = inst.Conn.Read(p)
	inst.st.received.Add(uint64(n))
	inst.noteEnd(err)
	return
}

func (inst *conn) Write(p []byte) (n int, err error) {
	n, err = inst.Conn.Write(p)
	inst.st.wrote.Add(uint64(n))
	inst.noteEnd(err)
	return
}

func (inst *conn) noteEnd(err error) {
	switch {
	case err == nil, errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, net.ErrClosed):
	case errors.Is(err, io.EOF):
		inst.svc.note(inst.st, "the other side closed it")
	default:
		inst.svc.note(inst.st, err.Error())
	}
}

func (inst *conn) Close() (err error) {
	inst.svc.ended(inst)
	return inst.Conn.Close()
}
