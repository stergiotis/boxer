package carrierwatch

import (
	"context"
	"errors"
	"maps"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

// try finds out whether this machine decodes codec and remembers it. A trial
// that ctx ended says nothing about the machine.
func (inst *Watcher) try(ctx context.Context, codec videodecode.CodecE) (err error) {
	if inst.Status().Decodes[codec] {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, trialTimeout)
	err = videodecode.Trial(tctx, codec, inst.cfg.Decoder)
	cancel()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	inst.update(func(st *Status) {
		// Statuses given out share the map, so it is replaced and not written.
		decodes := maps.Clone(st.Decodes)
		if decodes == nil {
			decodes = map[videodecode.CodecE]bool{}
		}
		decodes[codec] = err == nil
		st.Decodes = decodes
	})
	return err
}

// tryRest tries the codecs the stream did not need, and then tells the host
// what this machine decodes.
func (inst *Watcher) tryRest(ctx context.Context) {
	for _, codec := range videodecode.Codecs() {
		if _, known := inst.Status().Decodes[codec]; known {
			continue
		}
		if err := inst.try(ctx, codec); ctx.Err() != nil {
			return
		} else if err != nil {
			inst.cfg.Logger.Debug().Err(err).Stringer("codec", codec).Msg("carrierwatch: this machine does not decode a codec")
		}
	}
	inst.mu.Lock()
	inst.reportDecoders()
	inst.mu.Unlock()
}

// reportDecoders tells the host what this viewer can show, which is what the
// host's own codec control offers. The host listens to its active viewer only,
// so it is said again to whoever makes this one active. inst.mu is held.
func (inst *Watcher) reportDecoders() {
	if inst.out == nil || !inst.status.Active {
		return
	}
	// Webgl2 stands for the drawing commands, which need no decoder here.
	caps := &carrierclient.DecodeCapabilities{Webgl2: true}
	for _, codec := range videodecode.Codecs() {
		if ok, known := inst.status.Decodes[codec]; known {
			caps.Codecs = append(caps.Codecs, &carrierclient.CodecCapability{Codec: codec.WebCodec(), Supported: ok})
		}
	}
	inst.out.put(outgoing{control: &carrierclient.SessionControl{
		Control: &carrierclient.SessionControl_DecodeCapabilities{DecodeCapabilities: caps},
	}})
}

// hostCodecs reads the codecs a hello offers, without those this version does
// not know.
func hostCodecs(names []string) (codecs []videodecode.CodecE) {
	for _, name := range names {
		if codec, ok := videodecode.CodecNamed(name); ok {
			codecs = append(codecs, codec)
		}
	}
	return codecs
}

// SetLane asks the host to send its screen as drawing commands or as video, to
// every viewer. Without control it does nothing and returns false. A host that
// follows answers with a new stream, whose lane Status.Mesh then has; one that
// cannot, or does not know the request, does not answer. The host picks the
// video codec; [Watcher.SetCodec] names one.
func (inst *Watcher) SetLane(meshes bool) (sent bool) {
	return inst.queue(laneRequest(&carrierclient.SetLane{Meshes: meshes}))
}

// SetCodec asks for video in codec, and is otherwise like [Watcher.SetLane].
// Codecs to ask for are those of Status.HostCodecs which Status.Decodes has as
// true: one this machine does not decode would end the watch, so it is refused.
func (inst *Watcher) SetCodec(codec videodecode.CodecE) (sent bool) {
	if !inst.Status().Decodes[codec] {
		return false
	}
	return inst.queue(laneRequest(&carrierclient.SetLane{Codec: codec.Name()}))
}

func laneRequest(lane *carrierclient.SetLane) (msg outgoing) {
	return outgoing{control: &carrierclient.SessionControl{Control: &carrierclient.SessionControl_SetLane{SetLane: lane}}}
}

// noDecoder is the error for a stream that cannot be shown here.
func noDecoder(err error) error { return errors.Join(ErrNoDecoder, err) }
