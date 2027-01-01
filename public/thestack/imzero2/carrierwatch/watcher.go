package carrierwatch

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

const (
	defaultDialTimeout = 5 * time.Second
	// defaultSilence is three of the host's five-second pings.
	defaultSilence = 15 * time.Second
	defaultLabel   = "carrierwatch"
	// trialTimeout bounds the test stream a decoder has to show first.
	trialTimeout = 10 * time.Second

	firstRetry = 500 * time.Millisecond
	lastRetry  = 10 * time.Second
)

// StateE is where a [Watcher] stands.
type StateE uint8

const (
	// StateConnecting: dialling, or waiting for the host's hello.
	StateConnecting StateE = iota
	// StateWaiting: connected, no picture of the current stream yet.
	StateWaiting
	// StateWatching: the newest picture is the host's screen.
	StateWatching
	// StateLost: the connection ended and is opened again after a while.
	StateLost
	// StateStopped: Run has returned.
	StateStopped
)

func (inst StateE) String() (s string) {
	switch inst {
	case StateConnecting:
		return "connecting"
	case StateWaiting:
		return "waiting"
	case StateWatching:
		return "watching"
	case StateLost:
		return "lost"
	case StateStopped:
		return "stopped"
	}
	return "?"
}

// ErrNoDecoder is wrapped by the error [Watcher.Run] returns when this
// machine's ffmpeg cannot decode what the host sends. Trying again does not
// help until one of the two changes.
var ErrNoDecoder = errors.New("no ffmpeg here decodes the host's video")

// ErrGap ends a connection whose stream skipped an access unit.
var ErrGap = errors.New("the video stream has a gap")

// ErrNoPicture ends a connection whose stream started and never gave a
// picture.
var ErrNoPicture = errors.New("the video stream gives no picture")

// Status is what a watcher knows about its session.
type Status struct {
	State StateE
	// Codec is the video codec of the current stream, or CodecUnknown.
	Codec videodecode.CodecE
	// WidthPx, HeightPx and PixelsPerPoint are the host's screen as its last
	// hello announced it; zero before the first.
	WidthPx, HeightPx int
	PixelsPerPoint    float32
	// Active says that this viewer holds the session, which is what the first
	// one to connect gets, whether or not it sends input.
	Active bool
	// Control says that this viewer wants to operate the host and InControl
	// that it does: what is sent now reaches the host. Between the two the
	// session is being asked for.
	Control, InControl bool
	// TakenAt is when another viewer last took the session while this one had
	// control, which ended it; zero after control was asked for again.
	TakenAt time.Time
	// ControlLost says that the connection ended while this viewer wanted
	// control, which ended it. It holds until control is asked for again or
	// [Watcher.LeaveControl] says that it is not wanted.
	ControlLost bool
	// HostCodecs are the video codecs the host says it can send, for
	// [Watcher.SetCodec]; none from a host that encodes none, or that is from
	// before it said so.
	HostCodecs []videodecode.CodecE
	// Decodes says of each codec tried so far whether this machine decodes it.
	// The rest is tried once the first stream has begun. Read only.
	Decodes map[videodecode.CodecE]bool
	// Cursor is the pointer shape the host asks for, a code of the carrier's
	// CursorShape. The host says it only to its active viewer.
	Cursor uint32
	// Viewers is how many are connected to the host, this one included.
	Viewers int
	// Connects counts established connections and Units the access units over
	// all of them.
	Connects uint64
	Units    uint64
	// Bytes are those of the pictures, over all connections.
	Bytes uint64
	// Mesh says that the host sends drawing commands; the screen is then
	// [Watcher.Mesh], not [Watcher.Picture].
	Mesh bool
	// Err is why the last connection ended, until a picture arrives.
	Err error
}

// Config says what to watch and how.
type Config struct {
	// Open opens a connection to the host's carrier, once per attempt. ctx
	// bounds opening it. The carrier has neither encryption nor a login, so
	// it is Open's matter that the connection has both or stays on this
	// machine.
	Open func(ctx context.Context) (conn net.Conn, err error)
	// Final says of the error that ended an attempt that trying again would
	// end the same way; Run then returns it. Nil is never.
	Final func(err error) (yes bool)
	// Label names this viewer in the host's roster.
	Label string
	// Decoder starts ffmpeg; nil is [videodecode.Ffmpeg].
	Decoder videodecode.CommandFunc
	// OnChange is called after the status or the picture changed, from
	// goroutines of the watcher. It must not block.
	OnChange func()
	// OnClipboard gets the text an application on the host copied while this
	// viewer was in control. It is called from the goroutine that reads the
	// connection and must not block.
	OnClipboard func(text string)
	// DialTimeout bounds opening a connection, and then the handshake over
	// it. Silence is how long a connection may carry nothing at all, and how
	// long a stream may go without its first picture. Zero takes 5 s and 15 s.
	DialTimeout time.Duration
	Silence     time.Duration
	Logger      zerolog.Logger
}

// Watcher watches one host.
type Watcher struct {
	cfg Config

	// trials is the one goroutine that runs [Watcher.tryRest], and
	// startTrials starts it; only Run touches startTrials.
	trials      sync.WaitGroup
	startTrials func()

	mu     sync.Mutex
	status Status
	// out is the queue of the current connection, nil between two.
	out *outbox
	// dec is the decoder of the current stream; last is the final picture of
	// the one before it, shown until the new one has any.
	dec  *videodecode.Decoder
	last *videodecode.Picture
	// shown counts the pictures of earlier decoders, so that a picture's
	// Version never repeats.
	shown uint64
	// since is when the current connection gave its first picture, or zero.
	since time.Time

	// mesh is the screen of the current stream, touched only by Run, and
	// meshShown the newest one that had a frame.
	mesh      *MeshScreen
	meshShown *MeshScreen

	// first is the index of the keyframe the current stream started at. Run
	// writes it before the decoder gets that frame.
	first atomic.Uint64
	// stall ends a stream without a picture; only Run touches it.
	stall *time.Timer
}

// New checks the configuration; [Watcher.Run] connects.
func New(cfg Config) (inst *Watcher, err error) {
	if cfg.Open == nil {
		return nil, eh.Errorf("carrierwatch: nothing opens a connection")
	}
	if cfg.Label == "" {
		cfg.Label = defaultLabel
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = defaultDialTimeout
	}
	if cfg.Silence <= 0 {
		cfg.Silence = defaultSilence
	}
	return &Watcher{cfg: cfg}, nil
}

// Status returns the current status.
func (inst *Watcher) Status() (st Status) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.status
}

// Picture returns the newest picture and a version that grows with every new
// one, also across connections. ok is false before the first. After a
// connection was lost it is the last one received, so read it together with
// [Watcher.Status].
func (inst *Watcher) Picture() (pic *videodecode.Picture, version uint64, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.dec != nil {
		if pic, ok = inst.dec.Newest(); ok {
			return pic, inst.shown + pic.Seq, true
		}
	}
	return inst.last, inst.shown, inst.last != nil
}

// Run watches until ctx ends, and then returns nil. It connects again whenever
// a connection ends. It returns an error where that cannot help: for a host
// whose video this machine is unable to decode, and for what Config.Final says.
func (inst *Watcher) Run(ctx context.Context) (err error) {
	defer func() {
		inst.update(func(st *Status) {
			st.State, st.Err = StateStopped, err
			st.Control, st.InControl = false, false
		})
	}()
	trialCtx, endTrials := context.WithCancel(ctx)
	defer inst.trials.Wait()
	defer endTrials()
	inst.startTrials = sync.OnceFunc(func() {
		inst.trials.Go(func() { inst.tryRest(trialCtx) })
	})
	wait := firstRetry
	for {
		inst.update(func(st *Status) { st.State = StateConnecting })
		err = inst.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrNoDecoder) || (inst.cfg.Final != nil && inst.cfg.Final(err)) {
			return err
		}
		if inst.lasted() {
			wait = firstRetry
		}
		inst.cfg.Logger.Debug().Err(err).Dur("wait", wait).Msg("carrierwatch: connection ended")
		inst.update(func(st *Status) {
			st.State, st.Err = StateLost, err
			st.Active, st.Viewers = false, 0
			st.ControlLost = st.ControlLost || st.Control
			st.Control, st.InControl, st.Cursor = false, false, 0
		})
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = min(wait*2, lastRetry)
	}
}

// lasted says that the connection which just ended was a good one, so that the
// next failure is a new one. A picture is not enough: a stream that breaks
// right after its first would otherwise be opened twice a second for good, with
// a login each time over SSH.
func (inst *Watcher) lasted() (yes bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return !inst.since.IsZero() && time.Since(inst.since) >= lastRetry
}

func (inst *Watcher) update(f func(st *Status)) {
	inst.mu.Lock()
	f(&inst.status)
	inst.mu.Unlock()
	inst.changed()
}

func (inst *Watcher) changed() {
	if inst.cfg.OnChange != nil {
		inst.cfg.OnChange()
	}
}

// session is one connection, from dialling to its end.
func (inst *Watcher) session(ctx context.Context) (err error) {
	inst.mu.Lock()
	inst.since = time.Time{}
	inst.mu.Unlock()
	dialCtx, cancel := context.WithTimeout(ctx, inst.cfg.DialTimeout)
	conn, err := inst.cfg.Open(dialCtx)
	cancel()
	if err != nil {
		return err
	}
	client, err := carrierclient.ConnectOver(ctx, conn, carrierclient.Config{
		Label: inst.cfg.Label, DecodesVideo: true, DialTimeout: inst.cfg.DialTimeout, Logger: inst.cfg.Logger,
	})
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer func() {
		if stop() {
			_ = client.Close()
		}
	}()
	defer inst.closeDecoder()
	endSending := inst.startSending(client)
	defer func() { err = endSending(err) }()
	inst.update(func(st *Status) { st.Connects++ })
	if err = inst.startStream(ctx, client.Hello()); err != nil {
		return err
	}
	inst.startTrials()
	inst.foldRoster(client.Roster())
	var next uint64
	started := false
	for {
		var msg carrierclient.Message
		if msg, err = client.Next(inst.cfg.Silence); err != nil {
			return err
		}
		switch {
		case msg.Control != nil:
			switch ctl := msg.Control.GetControl().(type) {
			case *carrierclient.SessionControl_Hello:
				// The cadence travels in the hello too, so one may repeat
				// the stream it announces; the host starts a new one anyway.
				started = false
				if err = inst.startStream(ctx, ctl.Hello); err != nil {
					return err
				}
			case *carrierclient.SessionControl_Roster:
				inst.foldRoster(ctl.Roster)
			case *carrierclient.SessionControl_CursorShape:
				inst.update(func(st *Status) { st.Cursor = ctl.CursorShape.GetShape() })
			case *carrierclient.SessionControl_Clipboard:
				if inst.cfg.OnClipboard != nil && inst.Status().InControl {
					inst.cfg.OnClipboard(ctl.Clipboard.GetText())
				}
			}
		case msg.Mesh != nil:
			if err = inst.meshArrived(msg.Mesh); err != nil {
				return err
			}
		case msg.Video != nil:
			v := msg.Video
			if inst.dec == nil {
				continue
			}
			switch {
			case v.GetKeyframe():
			case !started:
				// Nothing to refer to yet.
				continue
			case v.GetFrameIndex() != next:
				return eb.Build().Uint64("expected", next).Uint64("got", v.GetFrameIndex()).Errorf("unable to go on: %w", ErrGap)
			}
			if !started {
				inst.first.Store(v.GetFrameIndex())
				inst.expectPicture(client)
			}
			started, next = true, v.GetFrameIndex()+1
			inst.mu.Lock()
			inst.status.Units++
			inst.status.Bytes += uint64(len(v.GetData()))
			inst.mu.Unlock()
			if err = inst.dec.Decode(v.GetData()); err != nil {
				return err
			}
		}
	}
}

func (inst *Watcher) foldRoster(r *carrierclient.Roster) {
	if r == nil {
		return
	}
	inst.mu.Lock()
	was := inst.status.Active
	inst.setRole(r.GetYouRole() == carrierclient.Role_ROLE_ACTIVE)
	if !was {
		inst.reportDecoders()
	}
	inst.status.Viewers = int(r.GetCount())
	inst.mu.Unlock()
	inst.changed()
}

// startStream replaces the decoder by one for the stream a hello announces.
func (inst *Watcher) startStream(ctx context.Context, hello *carrierclient.SessionHello) (err error) {
	inst.closeDecoder()
	inst.mesh = nil
	codec, err := videodecode.CodecOf(hello.GetCodec())
	mesh := errors.Is(err, videodecode.ErrNoVideo)
	w, h := int(hello.GetWidthPx()), int(hello.GetHeightPx())
	inst.update(func(st *Status) {
		st.State = StateWaiting
		st.Mesh = mesh
		st.Codec, st.WidthPx, st.HeightPx, st.PixelsPerPoint = codec, w, h, saneScale(hello.GetPixelsPerPoint())
		st.HostCodecs = hostCodecs(hello.GetVideoCodecs())
	})
	if mesh {
		inst.mesh = newMeshScreen()
		return nil
	}
	if err != nil {
		return noDecoder(err)
	}
	if err = inst.try(ctx, codec); err != nil {
		return noDecoder(err)
	}
	dec, err := videodecode.Open(ctx, codec, w, h, videodecode.Options{Command: inst.cfg.Decoder, OnPicture: inst.pictures()})
	if err != nil {
		return err
	}
	inst.mu.Lock()
	inst.dec = dec
	inst.mu.Unlock()
	return nil
}

// saneScale is a host's pixels per point within the range a host lays its
// screen out in, and 1 for none.
func saneScale(v float32) (scale float32) {
	if !(v > 0) { // also NaN
		return 1
	}
	return min(max(v, 0.25), 4)
}

// expectPicture ends the connection if the stream that just started gives no
// picture in time. A decoder may take what it cannot use without a word.
func (inst *Watcher) expectPicture(client *carrierclient.Client) {
	inst.mu.Lock()
	out := inst.out
	inst.mu.Unlock()
	inst.stall = time.AfterFunc(inst.cfg.Silence, func() {
		if inst.Status().State == StateWaiting {
			out.fail(eh.Errorf("unable to go on: %w", ErrNoPicture))
			_ = client.Close() // ends the reading side
		}
	})
}

// pictures returns what a stream's decoder calls for each picture. It tells the
// host how far this viewer is, so that the host does not send faster than this
// machine decodes. The decoder gives one picture per unit, in order, so they
// are counted from the keyframe the stream started at.
func (inst *Watcher) pictures() (arrived func()) {
	inst.mu.Lock()
	out := inst.out
	inst.mu.Unlock()
	var n uint64
	return func() {
		out.report(inst.first.Load() + n)
		n++
		inst.pictureArrived()
	}
}

// pictureArrived runs on the decoder's goroutine.
func (inst *Watcher) pictureArrived() {
	inst.mu.Lock()
	if inst.since.IsZero() {
		inst.since = time.Now()
	}
	inst.status.State, inst.status.Err = StateWatching, nil
	inst.meshShown = nil
	inst.mu.Unlock()
	inst.changed()
}

// closeDecoder ends the current decoder and keeps its last picture. It waits
// for the decoder without holding the lock, which pictureArrived takes.
func (inst *Watcher) closeDecoder() {
	if inst.stall != nil {
		inst.stall.Stop()
		inst.stall = nil
	}
	inst.mu.Lock()
	dec := inst.dec
	inst.mu.Unlock()
	if dec == nil {
		return
	}
	dec.Close()
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.dec = nil
	if pic, ok := dec.Newest(); ok {
		inst.last = pic
		inst.shown += pic.Seq
	}
}
