package audiotrack

import (
	"context"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/audio/decode"
)

// OpenFile opens a recording on disk as a track: the format is sniffed, every
// reader gets its own decoder through [decode.Reopener], the peaks cache is
// keyed by the file's identity, and the pyramid builds in the background so
// the call returns as soon as the header is read. opts.Reopen, opts.Identity
// and opts.Background are set by this function; the other options are the
// caller's.
//
// ctx bounds the open and probe; once OpenFile returns, the opened decoders
// and background workers live until [Track.Close].
func OpenFile(ctx context.Context, path string, opts Options) (inst *Track, kind decode.KindE, err error) {
	if ctx == nil {
		return nil, decode.KindUnknown, eh.New("nil context")
	}
	if err = ctx.Err(); err != nil {
		return nil, decode.KindUnknown, err
	}
	trackCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stopOpenCancel := context.AfterFunc(ctx, cancel)

	src, kind, err := decode.Open(trackCtx, path)
	if err != nil {
		stopOpenCancel()
		cancel()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, kind, eb.Build().Str("path", path).Errorf("open recording cancelled: %w", ctxErr)
		}
		return nil, kind, err
	}
	opts.Reopen = decode.Reopener(path)
	opts.Background = true
	if opts.Identity == nil && !opts.NoCache {
		id, idErr := decode.Identity(path)
		if idErr != nil {
			// Without an identity the track still opens; it just builds
			// every time.
			log.Debug().Err(idErr).Str("path", path).Msg("audio track: no cache identity for this file")
		} else {
			opts.Identity = &id
		}
	}
	inst, err = openWithTrackContext(ctx, trackCtx, cancel, stopOpenCancel, src, opts)
	if err != nil {
		return nil, kind, eb.Build().Stringer("kind", kind).Errorf("unable to open the file as a track: %w", err)
	}
	return inst, kind, nil
}
