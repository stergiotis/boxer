package trail

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

// The audit subject refuses what is not the sender's to write: another
// app's subject (both at the bus via scoped AuditClientCaps and at the service
// as defense in depth), and the recorder's own domain; a valid row on the
// app's own subject is taken (ADR-0327 §SD8).
func TestTheAuditSubjectIsTheSenders(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	rec := NewRecorder(nil, "run-1", zerolog.Nop())
	t.Cleanup(rec.Close)
	svc, err := NewAuditService(bus, zerolog.Nop(), rec)
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	ctx := context.Background()
	row := AuditEvent{Domain: "dmdm", Action: "vault-resolve", Outcome: OutcomeOk, Retention: "disclosure", Subject: 42}

	chat := NewAuditClient(bus.NewClient("app.chat", AuditClientCaps("app.chat", "test")), "app.chat")
	require.NoError(t, chat.Event(ctx, time.Time{}, "p-1", "art-15", row))

	// With scoped AuditClientCaps the bus itself blocks publishing to another app's audit subject.
	otherScoped := NewAuditClient(bus.NewClient("app.other", AuditClientCaps("app.other", "test")), "app.chat")
	err = otherScoped.Event(ctx, time.Time{}, "", "", row)
	assert.ErrorIs(t, err, inprocbus.ErrPermissionViolation)

	// Defense in depth: even with a broad cap, the service refuses writes to another app's subject.
	otherBroad := NewAuditClient(bus.NewClient("app.other", []app.SubjectFilter{{Pattern: AuditSubjectAll, Direction: app.CapDirectionPub}}), "app.chat")
	err = otherBroad.Event(ctx, time.Time{}, "", "", row)
	var refused *RefusedError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "own subject")

	trailRow := row
	trailRow.Domain = TrailDomain
	err = chat.Event(ctx, time.Time{}, "", "", trailRow)
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, "recorder's own")

	assert.Equal(t, "runtime.audit.app.chat", AuditSubjectOf("app.chat"))
	assert.Equal(t, "runtime.audit.elle.terminal", AuditSubjectOf("elle/terminal"), "a slash is a token boundary")
	term := NewAuditClient(bus.NewClient("elle/terminal", AuditClientCaps("elle/terminal", "test")), "elle/terminal")
	require.NoError(t, term.Event(ctx, time.Time{}, "", "", row), "an app id with a slash writes to its own subject")
	assert.Nil(t, AuditClientCaps("", "test"), "empty appId grants no cap")
	_, err = NewAuditService(nil, zerolog.Nop(), rec)
	assert.Error(t, err)
}
