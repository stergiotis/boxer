package streamegress

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/observability/eh"
)

// Whatever a connection fails with that a person has to settle is not tried
// again; a network that is away or a host that has not started yet is.
func TestFinal(t *testing.T) {
	wrap := func(err error) error { return eh.Errorf("reading: %w", err) }
	assert.True(t, Final(wrap(&RefusedError{Reason: "no"})))
	_, err := Open(t.Context(), nil, "screen", EndpointLocal, Request{})
	assert.True(t, Final(err), "no bus")
	for kind, want := range map[SSHFailureE]bool{
		SSHFailureOther: false, SSHFailureTarget: false,
		SSHFailureHostKeyUnknown: true, SSHFailureHostKeyChanged: true,
		SSHFailureLogin: true, SSHFailureForwardRefused: true,
	} {
		assert.Equal(t, want, Final(wrap(&SSHError{Kind: kind})), kind)
	}
	assert.False(t, Final(io.ErrUnexpectedEOF))
}
