// Package pprofhttp serves net/http/pprof's handlers on a listener of its own:
// --pprofHttpListenAddress starts one in Apply and HandleExit (or Shutdown)
// stops it cleanly.
//
// It is a separate package from its parent because importing net/http/pprof
// pulls net/http and the crypto/TLS trees into a binary and registers
// /debug/pprof/* on http.DefaultServeMux from its init. A host that only wants
// a CPU profile written to a file imports the parent alone and pays for none
// of it.
//
// The handlers are registered on a mux this package owns rather than served off
// the default one, so the listener exposes exactly the pprof surface and not
// whatever else a host or one of its dependencies has registered globally. The
// paths are GET-only, as net/http/pprof itself has made them since Go 1.22.
package pprofhttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/pprof"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/net/loopback"
)

const (
	flagNameHttpListenAddress = "pprofHttpListenAddress"
	shutdownBudget            = 5 * time.Second
)

var (
	serverMu     sync.Mutex
	activeServer *http.Server
	activeDone   chan struct{}
)

// NewFlags returns a fresh slice carrying the listener address flag. The pprof
// surface has no authentication, and a profile or goroutine dump shows a
// process's memory and arguments: give it a loopback host unless something in
// front of the port decides who reaches it.
func NewFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:     flagNameHttpListenAddress,
			Category: "profiling",
			Usage:    "serve net/http/pprof on this address; the surface is unauthenticated",
		},
	}
}

// Flags is the default shared flag slice for CLI hosts.
var Flags = NewFlags()

// NewServeMux returns a mux carrying only net/http/pprof's handlers, for a host
// that wants to mount them on a listener it already runs.
func NewServeMux() (mux *http.ServeMux) {
	mux = http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	return
}

// Apply binds and starts the pprof HTTP listener when --pprofHttpListenAddress
// is set on cmd. A failed bind is logged and the command runs on without pprof:
// the listener is an optional diagnostic, and a port another process already
// holds should not stop the one that asked second.
func Apply(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd == nil || !cmd.IsSet(flagNameHttpListenAddress) {
		return nil
	}
	s := cmd.String(flagNameHttpListenAddress)
	if s == "" {
		return nil
	}
	ln, bindErr := loopback.Gate{Name: "pprofhttp"}.Listen(ctx, s)
	if bindErr != nil {
		log.Warn().Str("address", s).Err(bindErr).Msg("pprof http listener not started; continuing without it")
		return nil
	}
	boundAddr := ln.Addr().String()
	// No WriteTimeout: /debug/pprof/profile?seconds=N and the delta profiles
	// hold the response open for the requested duration, and any deadline
	// here would truncate exactly the long capture worth taking.
	server := &http.Server{
		Handler:           NewServeMux(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	done := make(chan struct{})

	serverMu.Lock()
	prev := activeServer
	prevDone := activeDone
	activeServer = server
	activeDone = done
	serverMu.Unlock()

	if prev != nil {
		closeOnceDone(prevDone)
		_ = prev.Close()
	}

	log.Info().Str("address", boundAddr).Msg("started pprof http listener")

	go func() {
		defer closeOnceDone(done)
		serveErr := server.Serve(ln)
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Error().Str("address", boundAddr).Err(serveErr).Msg("pprof http server stopped")
		}
	}()

	if ctx != nil && ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownBudget)
				_ = server.Shutdown(shutCtx)
				cancel()
			case <-done:
			}
		}()
	}
	return nil
}

func closeOnceDone(ch chan struct{}) {
	if ch == nil {
		return
	}
	select {
	case <-ch:
	default:
		close(ch)
	}
}

// Shutdown gracefully stops the active pprof HTTP listener, if any.
func Shutdown(ctx context.Context) (err error) {
	serverMu.Lock()
	srv := activeServer
	done := activeDone
	activeServer = nil
	activeDone = nil
	serverMu.Unlock()

	if srv == nil {
		return nil
	}
	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownBudget)
	defer cancel()
	err = srv.Shutdown(shutCtx)
	if done != nil {
		<-done
	}
	return err
}

// HandleExit shuts down any active pprof HTTP listener.
func HandleExit(ctx context.Context, cmd *cli.Command) (err error) {
	return Shutdown(ctx)
}
