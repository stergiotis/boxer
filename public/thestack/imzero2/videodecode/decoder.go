package videodecode

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

const (
	// maxSidePx and maxAreaPx bound a picture: its size is the remote host's
	// to announce, and four bytes per pixel are allocated for it.
	maxSidePx = 16384
	maxAreaPx = 8192 * 4320
	// diagnosticBytes is how much of ffmpeg's error output is kept.
	diagnosticBytes = 4 << 10
	// endGrace is how long ffmpeg may take to leave after it was killed.
	endGrace = 2 * time.Second
	// rawBuffers is how many pictures are between ffmpeg and the caller: one
	// being read, one being converted.
	rawBuffers = 2
)

// Picture is one decoded picture. It is not written to again once a caller
// has it.
type Picture struct {
	W, H int
	// Seq counts the pictures of the decoder, from 1.
	Seq uint64
	// At is when the picture was complete.
	At time.Time
	// Pixels are W·H values 0xRRGGBBAA, row by row from the top.
	Pixels []uint32
}

// CommandFunc builds the ffmpeg process for a set of arguments. The process
// ends with ctx.
type CommandFunc func(ctx context.Context, args ...string) (cmd *exec.Cmd, err error)

// Ffmpeg is the default [CommandFunc]: the ffmpeg of the program registry, run
// as this user.
func Ffmpeg(ctx context.Context, args ...string) (cmd *exec.Cmd, err error) {
	return extbin.Ffmpeg.Command(ctx, extbin.Opts{}, args...)
}

// arguments is ffmpeg's command line. Each option before `-i` keeps it from
// reading ahead. The `-threads 1` after it belongs to the rawvideo encoder,
// which otherwise works on several pictures at a time and holds the last one
// back until another follows. The scale filter fixes the size of what is
// written, so a stream that is not the announced size arrives scaled instead of
// shifting every picture after it. `-xerror` makes damage end the process, though only
// once its input moves again; see [tail].
func arguments(layout planes) (args []string) {
	return []string{
		"-hide_banner", "-loglevel", "error", "-xerror",
		"-probesize", "32", "-analyzeduration", "0",
		"-threads", "1", "-flags", "low_delay",
		"-f", "ivf", "-i", "pipe:0",
		"-fps_mode", "passthrough",
		"-vf", layout.scale(),
		"-threads", "1", "-flush_packets", "1",
		"-f", "rawvideo", "-pix_fmt", layout.pixFmt(), "pipe:1",
	}
}

// Options is what a [Decoder] may be given besides its stream's geometry.
type Options struct {
	// Command starts ffmpeg; nil is [Ffmpeg].
	Command CommandFunc
	// OnPicture is called, from a goroutine of the decoder, after a picture
	// became the newest. It must not block and must not call the decoder's
	// Close.
	OnPicture func()
}

// Decoder decodes one stream of one codec and one size. [Decoder.Decode] and
// [Decoder.Close] belong to one goroutine; the others may be called from any.
type Decoder struct {
	layout    planes
	stdin     io.WriteCloser
	scratch   []byte
	index     uint64
	onPicture func()
	cancel    context.CancelFunc
	diag      *diagnostics
	done      chan struct{}
	// spare is a picture no caller has seen; only the converting goroutine
	// touches it.
	spare *Picture

	mu     sync.Mutex
	newest *Picture
	taken  bool
	seq    uint64
	err    error
}

// Open starts a decoder. It ends with ctx, or when it is closed.
func Open(ctx context.Context, codec CodecE, w int, h int, opts Options) (inst *Decoder, err error) {
	if codec.fourcc() == "" {
		return nil, eb.Build().Uint8("codec", uint8(codec)).Errorf("unable to decode this codec")
	}
	if w <= 0 || h <= 0 || w > maxSidePx || h > maxSidePx || w*h > maxAreaPx {
		return nil, eb.Build().Int("width", w).Int("height", h).Errorf("unable to decode pictures of this size")
	}
	command := opts.Command
	if command == nil {
		command = Ffmpeg
	}
	ctx, cancel := context.WithCancel(ctx)
	ok := false
	defer func() {
		if !ok {
			cancel()
		}
	}()
	layout := planesOf(codec, w, h)
	cmd, err := command(ctx, arguments(layout)...)
	if err != nil {
		return nil, eh.Errorf("unable to find a program to decode video: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, eh.Errorf("unable to pipe to the decoder: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, eh.Errorf("unable to pipe from the decoder: %w", err)
	}
	inst = &Decoder{
		layout: layout, stdin: stdin, cancel: cancel, onPicture: opts.OnPicture,
		scratch: appendIvfHeader(nil, codec, w, h),
		diag:    &diagnostics{Tail: extbin.Tail{Max: diagnosticBytes}, onFirst: func() { _ = stdin.Close() }},
		done:    make(chan struct{}),
	}
	cmd.Stderr = inst.diag
	cmd.WaitDelay = endGrace
	if err = cmd.Start(); err != nil {
		return nil, eb.Build().Str("program", cmd.Path).Errorf("unable to start the decoder: %w", err)
	}
	ok = true
	go inst.read(cmd, stdout)
	return inst, nil
}

// Decode hands one access unit over. It blocks while ffmpeg is behind, and
// fails once the process has ended. A missing unit is not always noticed:
// ffmpeg decodes H.264 and VP9 past one without a word, so the caller checks
// that its stream has no gaps.
func (inst *Decoder) Decode(au []byte) (err error) {
	// The header travels with the first unit: one write, one buffer.
	inst.scratch = appendIvfFrame(inst.scratch, inst.index, au)
	inst.index++
	_, err = inst.stdin.Write(inst.scratch)
	inst.scratch = inst.scratch[:0]
	if err != nil {
		inst.cancel()
		<-inst.done
		if ended := inst.Err(); ended != nil {
			return ended
		}
		return eh.Errorf("unable to hand video to the decoder: %w", err)
	}
	return nil
}

// Newest returns the latest picture; ok is false before the first.
func (inst *Decoder) Newest() (pic *Picture, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.newest == nil {
		return nil, false
	}
	inst.taken = true
	return inst.newest, true
}

// Done is closed when the process has ended.
func (inst *Decoder) Done() (done <-chan struct{}) { return inst.done }

// Err is why the process ended; nil while it runs and after Close.
func (inst *Decoder) Err() (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.err
}

// Close ends the process and waits for it.
func (inst *Decoder) Close() {
	inst.cancel()
	_ = inst.stdin.Close()
	<-inst.done
	inst.mu.Lock()
	inst.err = nil
	inst.mu.Unlock()
}

// read takes pictures off the process until its output ends. They are converted
// beside it, so that ffmpeg does not wait for that; the work per picture is
// linear in its pixels.
func (inst *Decoder) read(cmd *exec.Cmd, stdout io.Reader) {
	defer close(inst.done)
	full, empty := make(chan []byte, rawBuffers), make(chan []byte, rawBuffers)
	for range rawBuffers {
		empty <- make([]byte, inst.layout.bytes())
	}
	var converter sync.WaitGroup
	converter.Go(func() {
		for raw := range full {
			inst.publish(raw)
			empty <- raw
			if inst.onPicture != nil {
				inst.onPicture()
			}
		}
	})
	var rErr error
	for {
		raw := <-empty
		if _, rErr = io.ReadFull(stdout, raw); rErr != nil {
			break
		}
		full <- raw
	}
	close(full)
	converter.Wait()
	// The process is leaving by itself, and its own exit status says more than
	// a kill would; it is killed only if it stays.
	stay := time.AfterFunc(endGrace, inst.cancel)
	wErr := cmd.Wait()
	stay.Stop()
	inst.cancel()
	err := errors.Join(rErr, wErr)
	if said := inst.diag.String(); said != "" {
		first, _, _ := strings.Cut(said, "\n")
		err = eb.Build().Str("ffmpeg", said).Errorf("the decoder stopped: %w", errors.Join(errors.New(first), err))
	} else {
		err = eh.Errorf("the decoder stopped: %w", err)
	}
	inst.mu.Lock()
	inst.err = err
	inst.mu.Unlock()
}

// publish makes raw the newest picture. A picture nobody took is written over
// by a later one, so a window that is not drawn costs no allocation.
func (inst *Decoder) publish(raw []byte) {
	pic := inst.spare
	inst.spare = nil
	if pic == nil {
		pic = &Picture{W: inst.layout.w, H: inst.layout.h, Pixels: make([]uint32, inst.layout.w*inst.layout.h)}
	}
	inst.layout.toPixels(pic.Pixels, raw)
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if !inst.taken {
		inst.spare = inst.newest
	}
	inst.seq++
	pic.Seq, pic.At = inst.seq, time.Now()
	inst.newest, inst.taken = pic, false
}

// Trial decodes the stored stream of a codec and reports whether every picture
// of it arrives while the input stays open, which is what a live stream needs.
// A decoder that holds one back would leave a screen that has come to rest
// outdated.
func Trial(ctx context.Context, codec CodecE, command CommandFunc) (err error) {
	units, err := fixture(codec)
	if err != nil {
		return err
	}
	arrived := make(chan struct{}, len(units))
	dec, err := Open(ctx, codec, fixtureW, fixtureH, Options{Command: command, OnPicture: func() {
		select {
		case arrived <- struct{}{}:
		default:
		}
	}})
	if err != nil {
		return err
	}
	defer dec.Close()
	for _, au := range units {
		if err = dec.Decode(au); err != nil {
			return eb.Build().Stringer("codec", codec).Errorf("unable to decode a test stream: %w", err)
		}
	}
	for i := range units {
		select {
		case <-arrived:
		case <-dec.Done():
			return eb.Build().Stringer("codec", codec).Errorf("unable to decode a test stream: %w", dec.Err())
		case <-ctx.Done():
			return eb.Build().Stringer("codec", codec).Int("pictures", i).Int("expected", len(units)).
				Errorf("the decoder holds pictures of a test stream back: %w", ctx.Err())
		}
	}
	return nil
}

// diagnostics keeps the end of ffmpeg's error output, and calls onFirst when
// there is any. ffmpeg says at once that a unit is damaged but leaves only
// after its reader returns, which on a screen at rest waits for a unit nobody
// sends; ending the input there lets it go.
type diagnostics struct {
	extbin.Tail
	onFirst func()
	once    sync.Once
}

func (inst *diagnostics) Write(p []byte) (n int, err error) {
	if len(p) > 0 {
		inst.once.Do(inst.onFirst)
	}
	return inst.Tail.Write(p)
}
