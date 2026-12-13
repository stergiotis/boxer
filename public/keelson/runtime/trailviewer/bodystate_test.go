package trailviewer

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// Over clickhouse-local: a message whose text was never kept, one whose
// text a ditch of its app removed and one whose text went without a ditch
// event read differently, and a ditch of another app is not named.
func TestWhyAMessageHasNoTextOverLocal(t *testing.T) {
	exec, ctx := localTrail(t)
	rec := trail.NewRecorder(exec, "run-1", zerolog.Nop())
	defer rec.Close()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	look := 24 * time.Hour
	write := func(offset time.Duration, appId app.AppIdT, call, retention string, bytes uint64, text string) {
		c := trail.Context{Origin: rec.OriginOf(appId, 3)}
		ts := at.Add(offset)
		body := option.None[trail.LlmMessageBody]()
		if text != "" {
			body = option.Some(trail.LlmMessageBody{Content: text})
		}
		require.NoError(t, rec.LlmMessage(ctx, ts, c, trail.LlmMessage{CallId: call, Role: "user", Sensitivity: "open", Bytes: bytes}, body))
		if retention != "" {
			require.NoError(t, rec.LlmCall(ctx, ts, c, trail.LlmCall{CallId: call, Purpose: "p", Sensitivity: "open", Model: "m", EndpointHost: "h",
				FinishReason: "stop", Retention: retention}))
		}
	}
	write(1*time.Second, "apps/a", "not-asked", callRetentionNotAsked, 11, "")
	write(2*time.Second, "apps/a", "refused", callRetentionNotKept, 12, "")
	write(3*time.Second, "apps/a", "ditched", callRetentionKept, 5, "hello")
	write(4*time.Second, "apps/a", "silent", callRetentionKept, 0, "")
	write(5*time.Second, "apps/b", "gone", callRetentionKept, 13, "")
	write(6*time.Second, "apps/b", "kept", callRetentionKept, 4, "text")
	write(7*time.Second, "apps/b", "orphan", "", 14, "")
	require.NoError(t, rec.Flush(ctx))
	require.NoError(t, rec.DitchBodies(ctx, "apps/a"))

	p, err := newProbe(&Source{Exec: exec, Run: func() string { return "run-1" }}, string(manifest.Id), 1)
	require.NoError(t, err)
	rows, err := p.listRows(ctx, listQuery{Case: Case{Kind: CaseRun, Value: "run-1"}, From: at, To: at.Add(2 * time.Hour), Limit: 100})
	require.NoError(t, err)
	states := map[string]*BodyState{}
	var ditch uint64
	for i := range rows {
		r := &rows[i]
		b, berr := p.bodyOf(ctx, r, look)
		require.NoError(t, berr)
		switch {
		case r.Kind == kindLlmMessage:
			states[r.ParentRef] = b
		case r.Subject == "trail.ditch":
			ditch = r.Id
			assert.Nil(t, b, "only a message has a text to miss")
		}
	}
	require.Len(t, states, 7)
	require.NotZero(t, ditch)
	for call, want := range map[string]BodyStateE{"not-asked": BodyNotKept, "refused": BodyNotKept, "ditched": BodyDitched,
		"silent": BodyNone, "gone": BodyGone, "orphan": BodyUnknown} {
		require.NotNil(t, states[call], call)
		assert.Equal(t, want, states[call].State, call)
	}
	assert.Nil(t, states["kept"], "a row with its text needs no reason")
	assert.Equal(t, ditch, states["ditched"].DitchId)
	assert.Equal(t, uint64(5), states["ditched"].Bytes, "the size survives the ditch")
	assert.True(t, states["ditched"].DitchTs.After(at))
}

func TestTheBodyStateInWords(t *testing.T) {
	format := func(ts time.Time) string { return ts.Format(time.RFC3339) }
	for want, b := range map[string]BodyState{
		"The message had no text.": {State: BodyNone},
		"Text not kept (7 bytes): the call did not ask for its text to be kept.":                                           {State: BodyNotKept, Bytes: 7, Retention: callRetentionNotAsked},
		"Text not kept (7 bytes): the call asked for it, and the host did not keep it.":                                    {State: BodyNotKept, Bytes: 7, Retention: callRetentionNotKept},
		"Text ditched (7 bytes): it was kept, and removed on 2026-10-31T12:00:00Z (event id 9).":                           {State: BodyDitched, Bytes: 7, DitchId: 9, DitchTs: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)},
		"Text gone (7 bytes): it was kept and is no longer on the row. The trail records no ditch within 1h0m0s after it.": {State: BodyGone, Bytes: 7, Lookback: time.Hour},
		"No text on the row (7 bytes). Whether it was kept is not known: its model call was not found.":                    {State: BodyUnknown, Bytes: 7},
		"No text on the row (7 bytes). Whether it was kept is not known: its model call's retention reads \"ops\".":        {State: BodyUnknown, Bytes: 7, Retention: "ops"},
	} {
		assert.Equal(t, want, b.Line(format))
	}
}
