package windowopen_test

import (
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/launchreply"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/launchrequest"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

func TestCapsAndErrors(t *testing.T) {
	oc := windowopen.OpenCap("open details")
	assert.Equal(t, windowopen.OpenSubject, oc.Pattern)
	assert.Equal(t, app.CapDirectionPub, oc.Direction)
	assert.Equal(t, "open details", oc.Reason)

	rc := windowopen.RaiseCap("raise conversation")
	assert.Equal(t, windowopen.RaiseSubject, rc.Pattern)
	assert.Equal(t, app.CapDirectionPub, rc.Direction)
	assert.Equal(t, "raise conversation", rc.Reason)

	ref := &windowopen.RefusedError{Act: "open", Reason: "unknown app"}
	assert.Equal(t, "windowhost: open refused: unknown app", ref.Error())
}

func TestRequestOpenAndRaise_NilAndValidation(t *testing.T) {
	_, err := windowopen.RequestOpen(t.Context(), nil, "example.test/app", "", nil)
	assert.ErrorContains(t, err, "no bus wired")

	_, err = windowopen.RequestOpenKind(t.Context(), nil, "", nil)
	assert.ErrorContains(t, err, "no config kind")

	err = windowopen.RequestRaise(t.Context(), nil, 1)
	assert.ErrorContains(t, err, "no bus wired")
}

func TestRequestOpenAndRaise_RoundTrip(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	bus.SetRequestTimeout(time.Second)

	host := bus.NewClient("runtime.windowhost", []app.SubjectFilter{
		{Pattern: windowopen.OpenSubject, Direction: app.CapDirectionSub},
		{Pattern: windowopen.RaiseSubject, Direction: app.CapDirectionSub},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub},
	})
	defer func() { _ = host.Close() }()

	_, err := host.Subscribe(windowopen.OpenSubject, func(msg *app.Msg) {
		req, derr := buscodec.Decode[launchrequest.LaunchRequest](msg.Payload)
		if derr != nil {
			return
		}
		var rep launchreply.LaunchReply
		if req.TargetAppId == "example.test/refused" {
			rep.Reason = "not allowed"
		} else {
			rep.WindowKey = 42
		}
		b, _ := buscodec.Encode(rep)
		_ = host.Publish(msg.Reply, b)
	})
	require.NoError(t, err)

	_, err = host.Subscribe(windowopen.RaiseSubject, func(msg *app.Msg) {
		req, derr := buscodec.Decode[windowopen.RaiseRequest](msg.Payload)
		if derr != nil {
			return
		}
		var rep launchreply.LaunchReply
		if req.Window != 42 {
			rep.Reason = "not your window"
		}
		b, _ := buscodec.Encode(rep)
		_ = host.Publish(msg.Reply, b)
	})
	require.NoError(t, err)

	caller := bus.NewClient("example.test/caller", []app.SubjectFilter{
		windowopen.OpenCap("test"),
		windowopen.RaiseCap("test"),
	})
	defer func() { _ = caller.Close() }()

	key, err := windowopen.RequestOpen(t.Context(), caller, "example.test/ok", "", nil)
	require.NoError(t, err)
	assert.Equal(t, uint64(42), key)

	key, err = windowopen.RequestOpenKind(t.Context(), caller, "demo.launch", []byte{1, 2})
	require.NoError(t, err)
	assert.Equal(t, uint64(42), key)

	_, err = windowopen.RequestOpen(t.Context(), caller, "example.test/refused", "", nil)
	var refused *windowopen.RefusedError
	require.True(t, errors.As(err, &refused))
	assert.Equal(t, "open", refused.Act)
	assert.Equal(t, "not allowed", refused.Reason)

	require.NoError(t, windowopen.RequestRaise(t.Context(), caller, 42))

	err = windowopen.RequestRaise(t.Context(), caller, 99)
	require.True(t, errors.As(err, &refused))
	assert.Equal(t, "raise", refused.Act)
	assert.Equal(t, "not your window", refused.Reason)
}
