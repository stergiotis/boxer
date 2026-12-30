package carrierwatch

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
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
	// StateNoVideo: connected to a host that sends drawing commands instead
	// of video. It turns into StateWaiting if the host switches.
	StateNoVideo
	// StateLost: the connection ended and is opened again at Status.RetryAt.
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
	case StateNoVideo:
		return "no video"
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
	// Cursor is the pointer shape the host asks for, a code of the carrier's
	// CursorShape. The host says it only to its active viewer.
	Cursor uint32
	// Viewers is how many are connected to the host, this one included.
	Viewers int
	// Connects counts established connections, Units the access units and
	// Bytes their size, over all of them.
	Connects uint64
	Units    uint64
	Bytes    uint64
	// Err is why the last connection ended, until a picture arrives.
	Err error
	// RetryAt is when StateLost ends.
	RetryAt time.Time
}

// Config says what to watch and how.
type Config struct {
	// Address is the host's carrier: "127.0.0.1:8089" or a ws:// URL.
	Address string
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
	// DialTimeout bounds connecting and Silence how long a connection may
	// carry nothing at all; zero takes 5 s and 15 s.
	DialTimeout time.Duration
	Silence     time.Duration
	Logger      zerolog.Logger
}

// Watcher watches one host.
type Watcher struct {
	cfg Config
	url string

	// tried holds the codecs whose trial passed; only Run touches it.
	tried map[videodecode.CodecE]bool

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
}

// ParseAddress turns what a person types into the carrier's URL. It accepts a
// host and port, with or without ws://, on this machine only.
func ParseAddress(address string) (u *url.URL, err error) {
	raw := strings.TrimSpace(address)
	if raw == "" {
		return nil, eh.Errorf("the address is empty; give a host and port such as 127.0.0.1:8089")
	}
	if !strings.Contains(raw, "://") {
		raw = "ws://" + raw
	}
	u, err = url.Parse(raw)
	if err != nil {
		return nil, eh.Errorf("unable to read the address: %w", err)
	}
	if u.Scheme != "ws" {
		return nil, eb.Build().Str("scheme", u.Scheme).Errorf("only ws:// addresses can be watched")
	}
	if u.Port() == "" {
		return nil, eh.Errorf("the address has no port; give a host and port such as 127.0.0.1:8089")
	}
	if name := u.Hostname(); name != "localhost" {
		if ip := net.ParseIP(name); ip == nil || !ip.IsLoopback() {
			return nil, eb.Build().Str("host", name).
				Errorf("only a host on this machine can be watched, because the connection has no encryption and no login; bring a remote port here with an SSH tunnel")
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

// New checks the configuration; [Watcher.Run] connects.
func New(cfg Config) (inst *Watcher, err error) {
	u, err := ParseAddress(cfg.Address)
	if err != nil {
		return nil, err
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
	return &Watcher{cfg: cfg, url: u.String(), tried: map[videodecode.CodecE]bool{}}, nil
}

// URL is the address the watcher connects to.
func (inst *Watcher) URL() (u string) { return inst.url }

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
// a connection ends; only an address where that cannot help, one whose video
// this machine is unable to decode, makes it return an error.
func (inst *Watcher) Run(ctx context.Context) (err error) {
	defer func() {
		inst.update(func(st *Status) {
			st.State, st.Err = StateStopped, err
			st.Control, st.InControl = false, false
		})
	}()
	wait := firstRetry
	for {
		before := inst.Status().Units
		inst.update(func(st *Status) { st.State = StateConnecting })
		err = inst.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrNoDecoder) {
			return err
		}
		if inst.Status().Units > before {
			wait = firstRetry
		}
		inst.cfg.Logger.Debug().Err(err).Str("url", inst.url).Dur("wait", wait).Msg("carrierwatch: connection ended")
		inst.update(func(st *Status) {
			st.State, st.Err, st.RetryAt = StateLost, err, time.Now().Add(wait)
			st.Active, st.Viewers = false, 0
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
	client, err := carrierclient.ConnectContext(ctx, carrierclient.Config{
		URL: inst.url, Label: inst.cfg.Label, DecodesVideo: true,
		DialTimeout: inst.cfg.DialTimeout, Logger: inst.cfg.Logger,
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
	inst.setRole(r.GetYouRole() == carrierclient.Role_ROLE_ACTIVE)
	inst.status.Viewers = int(r.GetCount())
	inst.mu.Unlock()
	inst.changed()
}

// startStream replaces the decoder by one for the stream a hello announces.
func (inst *Watcher) startStream(ctx context.Context, hello *carrierclient.SessionHello) (err error) {
	inst.closeDecoder()
	codec, err := videodecode.CodecOf(hello.GetCodec())
	noVideo := errors.Is(err, videodecode.ErrNoVideo)
	w, h := int(hello.GetWidthPx()), int(hello.GetHeightPx())
	inst.update(func(st *Status) {
		st.State = StateWaiting
		if noVideo {
			st.State, st.Err = StateNoVideo, nil
		}
		st.Codec, st.WidthPx, st.HeightPx, st.PixelsPerPoint = codec, w, h, hello.GetPixelsPerPoint()
	})
	if noVideo {
		return nil
	}
	if err != nil {
		return errors.Join(ErrNoDecoder, err)
	}
	if !inst.tried[codec] {
		tctx, cancel := context.WithTimeout(ctx, trialTimeout)
		err = videodecode.Trial(tctx, codec, inst.cfg.Decoder)
		cancel()
		if err != nil {
			return errors.Join(ErrNoDecoder, err)
		}
		inst.tried[codec] = true
	}
	dec, err := videodecode.Open(ctx, codec, w, h, videodecode.Options{Command: inst.cfg.Decoder, OnPicture: inst.pictureArrived})
	if err != nil {
		return err
	}
	inst.mu.Lock()
	inst.dec = dec
	inst.mu.Unlock()
	return nil
}

// pictureArrived runs on the decoder's goroutine.
func (inst *Watcher) pictureArrived() {
	inst.mu.Lock()
	inst.status.State, inst.status.Err = StateWatching, nil
	inst.mu.Unlock()
	inst.changed()
}

// closeDecoder ends the current decoder and keeps its last picture. It waits
// for the decoder without holding the lock, which pictureArrived takes.
func (inst *Watcher) closeDecoder() {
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
