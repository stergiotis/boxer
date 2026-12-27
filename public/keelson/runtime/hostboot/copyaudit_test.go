package hostboot

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

func TestACopyFromAClosedRunIsAValidAuditEvent(t *testing.T) {
	cr := clipboardbroker.CopyRecord{Digest: agentrun.ContentDigest("text"), Level: uint8(agentrun.LevelOwnModel), Source: "chat:the message", Plaintext: true, Bytes: 4, ClosedRun: 7, FromInstance: 3}
	row := copyRow(cr)
	row.PrincipalBy, row.OriginBy = trail.PrincipalByNone, "host" // the recorder's to set
	require.NoError(t, row.Validate())
	assert.Equal(t, trail.OutcomeOk, row.Outcome)
	assert.Equal(t, []string{"7", "3"}, row.RefValues)
	assert.Contains(t, row.AttrValues, cr.Digest)
	assert.Contains(t, row.AttrValues, "plaintext")

	cr.Plaintext, cr.Refused, cr.Reason = false, true, "above the clearance"
	row = copyRow(cr)
	row.PrincipalBy, row.OriginBy = trail.PrincipalByNone, "host"
	require.NoError(t, row.Validate())
	assert.Equal(t, trail.OutcomeDenied, row.Outcome)
	assert.Contains(t, row.AttrValues, "above the clearance")

	cr.Refused, cr.Reason, cr.Handle = false, "", clipboardbroker.HandlePrefix+"abc"
	for _, v := range copyRow(cr).AttrValues {
		assert.NotContains(t, v, "abc", "the row does not hold the key to the text")
	}
}

// A trail that is not durable refuses the copy only where it is required.
func TestTheCopyAuditFollowsTrailRequired(t *testing.T) {
	cr := clipboardbroker.CopyRecord{Plaintext: true, ClosedRun: 7}
	rec := trail.NewRecorder(nil, "run-1", zerolog.Nop())
	t.Cleanup(rec.Close)
	require.NoError(t, copyAuditOf(rec)(t.Context(), cr))

	envtest.Set(t, trail.RequiredEnv, "true")
	required := trail.NewRecorder(nil, "run-1", zerolog.Nop())
	t.Cleanup(required.Close)
	require.Error(t, copyAuditOf(required)(t.Context(), cr))
}
