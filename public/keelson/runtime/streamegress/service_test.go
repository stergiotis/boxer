package streamegress_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress/sshfixture"
)

// echo answers with what it gets until the test ends.
func echo(t *testing.T) (addr string, port uint16) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}()
		}
	}()
	_, p, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	n, err := strconv.ParseUint(p, 10, 16)
	require.NoError(t, err)
	return ln.Addr().String(), uint16(n)
}

// host runs the service over list and returns the bus of an app that declares
// every endpoint of the protocol screen.
func host(t *testing.T, list string) (svc *streamegress.Service, bus *inprocbus.Inst, client app.BusI) {
	t.Helper()
	bus = inprocbus.NewInst(zerolog.Nop())
	svc, err := streamegress.NewService(t.Context(), bus, zerolog.Nop(), streamegress.Config{Sources: []streamegress.SourceSpec{{
		Protocol: "screen", Description: "test", Resolve: func() []streamegress.EndpointSpec { return streamegress.ParseList(list) },
	}}})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	cl := bus.NewClient("test.viewer", streamegress.ProtocolCaps("screen", "test"))
	t.Cleanup(func() { _ = cl.Close() })
	return svc, bus, cl
}

func last(t *testing.T, svc *streamegress.Service) (rec streamegress.StreamRecord) {
	t.Helper()
	recs := svc.Streams()
	require.NotEmpty(t, recs)
	return recs[len(recs)-1]
}

func roundTrip(t *testing.T, c net.Conn, b []byte) {
	t.Helper()
	require.NoError(t, c.SetDeadline(time.Now().Add(20*time.Second)))
	sent := make(chan error, 1)
	go func() {
		_, err := c.Write(b)
		sent <- err
	}()
	got := make([]byte, len(b))
	_, err := io.ReadFull(c, got)
	require.NoError(t, err)
	require.NoError(t, <-sent)
	require.True(t, bytes.Equal(b, got))
}

func TestOpenOnThisMachine(t *testing.T) {
	addr, port := echo(t)
	svc, _, client := host(t, "near=tcp://"+addr)

	c, err := streamegress.Open(t.Context(), client, "screen", "near", streamegress.Request{Purpose: "watch"})
	require.NoError(t, err)
	roundTrip(t, c, []byte("hello"))
	rec := last(t, svc)
	assert.Equal(t, streamegress.StateOpen, rec.State)
	assert.Equal(t, app.AppIdT("test.viewer"), rec.Sender)
	assert.Equal(t, "watch", rec.Purpose)
	assert.Equal(t, "tcp://"+addr, rec.Address)
	assert.False(t, rec.OpenedAt.IsZero())
	assert.True(t, rec.EndedAt.IsZero())
	require.NoError(t, c.Close())
	rec = last(t, svc)
	assert.Equal(t, streamegress.StateEnded, rec.State)
	assert.EqualValues(t, 5, rec.BytesIn)
	assert.EqualValues(t, 5, rec.BytesOut)
	assert.Empty(t, rec.Reason, "the app closed it")
	assert.False(t, rec.EndedAt.IsZero())
	_, err = c.Read(make([]byte, 1))
	assert.ErrorIs(t, err, net.ErrClosed)

	c, err = streamegress.Open(t.Context(), client, "screen", streamegress.EndpointLocal, streamegress.Request{Port: port})
	require.NoError(t, err)
	roundTrip(t, c, []byte("x"))
	assert.Equal(t, "tcp://"+addr, last(t, svc).Address, "the record names the port that was asked for")
	require.NoError(t, c.Close())
}

func TestRefusals(t *testing.T) {
	svc, bus, client := host(t, "near=tcp://127.0.0.1:9 broken=tcp://10.0.0.1:9")
	ask := func(name string, r streamegress.Request) (reason string) {
		t.Helper()
		c, err := streamegress.Open(t.Context(), client, "screen", name, r)
		require.Nil(t, c)
		var refused *streamegress.RefusedError
		require.ErrorAs(t, err, &refused)
		rec := last(t, svc)
		assert.Equal(t, streamegress.StateRefused, rec.State)
		assert.Equal(t, refused.Reason, rec.Reason)
		assert.Equal(t, name, rec.Endpoint)
		return refused.Reason
	}
	assert.Contains(t, ask("nowhere", streamegress.Request{}), "no endpoint nowhere")
	assert.Contains(t, ask("broken", streamegress.Request{}), "must be on this machine")
	assert.Contains(t, ask("near", streamegress.Request{Port: 80}), "a port of its own")
	assert.Contains(t, ask(streamegress.EndpointLocal, streamegress.Request{}), "names no port")
	assert.Contains(t, ask("near", streamegress.Request{OnBehalfOf: &app.OnBehalfOf{}}), "agent")
	before := len(svc.Streams())

	other := bus.NewClient("test.other", streamegress.ClientCaps("screen", "near", "one endpoint only"))
	t.Cleanup(func() { _ = other.Close() })
	_, err := streamegress.Open(t.Context(), other, "screen", streamegress.EndpointLocal, streamegress.Request{Port: 9})
	require.Error(t, err)
	var refused *streamegress.RefusedError
	assert.False(t, errors.As(err, &refused), "the bus refuses what the manifest does not declare")
	assert.Len(t, svc.Streams(), before)

	_, err = streamegress.Open(t.Context(), client, "screen", "a.b", streamegress.Request{})
	assert.Error(t, err)
	_, err = streamegress.Open(t.Context(), nil, "screen", "near", streamegress.Request{})
	assert.Error(t, err)
}

func TestNothingListensHere(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	svc, _, client := host(t, "near=tcp://"+addr)
	_, err = streamegress.Open(t.Context(), client, "screen", "near", streamegress.Request{})
	require.Error(t, err)
	rec := last(t, svc)
	assert.Equal(t, streamegress.StateEnded, rec.State)
	assert.NotEmpty(t, rec.Reason)
	assert.True(t, rec.OpenedAt.IsZero())
}

func TestCloseEndsConnections(t *testing.T) {
	addr, _ := echo(t)
	svc, _, client := host(t, "near=tcp://"+addr)
	c, err := streamegress.Open(t.Context(), client, "screen", "near", streamegress.Request{})
	require.NoError(t, err)
	read := make(chan error, 1)
	go func() {
		_, err := c.Read(make([]byte, 1))
		read <- err
	}()
	svc.Close()
	svc.Close()
	select {
	case err = <-read:
		assert.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the read did not end with the service")
	}
	rec := last(t, svc)
	assert.Equal(t, streamegress.StateEnded, rec.State)
	assert.Equal(t, "the host is closing", rec.Reason)
	_, err = streamegress.Open(t.Context(), client, "screen", "near", streamegress.Request{})
	assert.Error(t, err)
}

func TestRecordsAreBoundedAndKeepWhatIsOpen(t *testing.T) {
	addr, _ := echo(t)
	svc, _, client := host(t, "near=tcp://"+addr)
	c, err := streamegress.Open(t.Context(), client, "screen", "near", streamegress.Request{Purpose: "first"})
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	for range 1100 {
		_, err = streamegress.Open(t.Context(), client, "screen", "nowhere", streamegress.Request{})
		require.Error(t, err)
	}
	recs := svc.Streams()
	assert.Len(t, recs, 1024)
	assert.Equal(t, "first", recs[0].Purpose)
	assert.EqualValues(t, 1101, recs[len(recs)-1].Id)
}

func TestTables(t *testing.T) {
	svc, _, client := host(t, "lab=ssh://lab/127.0.0.1:8089 broken")
	_, err := streamegress.Open(t.Context(), client, "screen", "broken", streamegress.Request{})
	require.Error(t, err)
	for _, s := range []streamegress.StreamsI{svc, nil} {
		reg := introspect.NewRegistry()
		require.NoError(t, streamegress.RegisterIntrospect(reg, s))
		for name, rows := range map[string]int64{streamegress.TableStreams: 1, streamegress.TableEndpoints: 3} {
			p, ok := reg.Lookup(name)
			require.True(t, ok, name)
			rec, err := p.Snapshot(t.Context(), introspect.Projection{})
			require.NoError(t, err)
			if s == nil {
				rows = 0
			}
			assert.Equal(t, rows, rec.NumRows(), name)
			rec.Release()
		}
	}
}

// sshProcesses counts the running ssh processes the fixture started.
func sshProcesses(t *testing.T, srv *sshfixture.Server) (n int) {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	require.NoError(t, err)
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, []byte(srv.Marker())) {
			n++
		}
	}
	return
}

func TestOpenOverSSH(t *testing.T) {
	srv := sshfixture.StartHere(t)
	addr, _ := echo(t)
	svc, _, client := host(t, "lab="+srv.URL(addr))

	ctx, cancel := context.WithCancel(t.Context())
	c, err := streamegress.Open(ctx, client, "screen", "lab", streamegress.Request{Purpose: "watch"})
	require.NoError(t, err)
	cancel()
	roundTrip(t, c, []byte("hello"))
	roundTrip(t, c, bytes.Repeat([]byte("0123456789abcdef"), 1<<18))
	assert.Equal(t, 1, srv.Forwards())
	assert.Equal(t, srv.URL(addr), c.RemoteAddr().String())
	assert.Equal(t, streamegress.StateOpen, last(t, svc).State, "ctx bounds opening, not the connection")

	require.NoError(t, c.SetReadDeadline(time.Now().Add(20*time.Millisecond)))
	_, err = c.Read(make([]byte, 1))
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	assert.True(t, os.IsTimeout(err))
	roundTrip(t, c, []byte("still there"))

	require.NoError(t, c.Close())
	require.NoError(t, c.Close())
	_, err = c.Read(make([]byte, 1))
	assert.ErrorIs(t, err, net.ErrClosed)
	rec := last(t, svc)
	assert.EqualValues(t, 5+11+16<<18, rec.BytesIn)
	assert.EqualValues(t, 5+11+16<<18, rec.BytesOut)
	assert.Empty(t, rec.Reason)
	require.Eventually(t, func() bool { return sshProcesses(t, srv) == 0 }, 5*time.Second, 20*time.Millisecond, "an ssh process is left")
}

func TestServiceCloseEndsSSH(t *testing.T) {
	srv := sshfixture.StartHere(t)
	addr, _ := echo(t)
	svc, _, client := host(t, "lab="+srv.URL(addr))
	c, err := streamegress.Open(t.Context(), client, "screen", "lab", streamegress.Request{})
	require.NoError(t, err)
	roundTrip(t, c, []byte("x"))
	require.Equal(t, 1, sshProcesses(t, srv))
	svc.Close()
	require.Eventually(t, func() bool { return sshProcesses(t, srv) == 0 }, 5*time.Second, 20*time.Millisecond, "an ssh process is left")
}

func TestSSHFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, srv *sshfixture.Server)
		target  string
		want    streamegress.SSHFailureE
	}{
		"unknown host":     {prepare: func(t *testing.T, s *sshfixture.Server) { s.ForgetHost(t) }, want: streamegress.SSHFailureHostKeyUnknown},
		"another host key": {prepare: func(t *testing.T, s *sshfixture.Server) { s.MistakeHost(t) }, want: streamegress.SSHFailureHostKeyChanged},
		"login refused":    {prepare: func(_ *testing.T, s *sshfixture.Server) { s.RefuseLogin() }, want: streamegress.SSHFailureLogin},
		"forwards are off": {prepare: func(_ *testing.T, s *sshfixture.Server) { s.ProhibitForwards() }, want: streamegress.SSHFailureForwardRefused},
		"nothing is there": {target: "127.0.0.1:1", want: streamegress.SSHFailureTarget},
	} {
		t.Run(name, func(t *testing.T) {
			srv := sshfixture.StartHere(t)
			target, _ := echo(t)
			if tc.target != "" {
				target = tc.target
			}
			if tc.prepare != nil {
				tc.prepare(t, srv)
			}
			svc, _, client := host(t, "lab="+srv.URL(target))
			c, err := streamegress.Open(t.Context(), client, "screen", "lab", streamegress.Request{})
			require.NoError(t, err)
			require.NoError(t, c.SetDeadline(time.Now().Add(20*time.Second)))
			_, err = c.Read(make([]byte, 1))
			var failure *streamegress.SSHError
			require.ErrorAs(t, err, &failure)
			assert.Equal(t, tc.want, failure.Kind, failure.Detail)
			assert.NotEmpty(t, failure.Detail)
			require.NoError(t, c.Close())
			assert.Equal(t, failure.Error(), last(t, svc).Reason)
			assert.Equal(t, 0, sshProcesses(t, srv))
		})
	}
}

func TestSSHConnectionDrops(t *testing.T) {
	srv := sshfixture.StartHere(t)
	addr, _ := echo(t)
	svc, _, client := host(t, "lab="+srv.URL(addr))
	c, err := streamegress.Open(t.Context(), client, "screen", "lab", streamegress.Request{})
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	roundTrip(t, c, []byte("x"))
	srv.DropConnections()
	require.NoError(t, c.SetDeadline(time.Now().Add(20*time.Second)))
	_, err = c.Read(make([]byte, 1))
	require.Error(t, err)
	require.False(t, os.IsTimeout(err))
	require.NoError(t, c.Close())
	assert.NotEmpty(t, last(t, svc).Reason)
}
