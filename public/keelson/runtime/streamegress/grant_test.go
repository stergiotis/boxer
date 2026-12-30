package streamegress

import (
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

func TestTokens(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	svc, err := NewService(t.Context(), inprocbus.NewInst(zerolog.Nop()), zerolog.Nop(), Config{Sources: []SourceSpec{}})
	require.NoError(t, err)
	defer svc.Close()
	addr := address{target: ln.Addr().String()}
	mint := func(at time.Time) (token string) {
		st := &stream{at: at}
		svc.record(st)
		return svc.grant(st, addr)
	}

	token := mint(time.Now())
	c, err := redeem(t.Context(), token)
	require.NoError(t, err)
	require.NoError(t, c.Close())
	_, err = redeem(t.Context(), token)
	assert.Error(t, err, "a token works once")
	_, err = redeem(t.Context(), "")
	assert.Error(t, err)
	_, err = redeem(t.Context(), mint(time.Now().Add(-2*tokenLife)))
	assert.Error(t, err, "a token expires")

	first := mint(time.Now())
	for range maxPending {
		token = mint(time.Now())
	}
	_, err = redeem(t.Context(), first)
	assert.Error(t, err, "the oldest token goes when there are too many")
	svc.Close()
	_, err = redeem(t.Context(), token)
	assert.Error(t, err, "a closed service opens nothing")
}
