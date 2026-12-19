package covscrape_test

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/keelson/runtime/covscrape"
	"github.com/stergiotis/boxer/public/keelson/runtime/sysmetricsbus"
)

func TestDefaultHostTokenMatchesSysmetrics(t *testing.T) {
	tok := covscrape.DefaultHostToken()
	assert.NotEmpty(t, tok)
	assert.Equal(t, sysmetricsbus.DefaultHostToken(), tok)
}

func TestStartCoverageSampler_NonCoverBuildFailsGracefully(t *testing.T) {
	// On a standard test binary built without -covermode=atomic, StartCoverageSampler
	// must fail cleanly so hosts can log and idle (ADR-0169 §SD1).
	sampler, stop, err := covscrape.StartCoverageSampler(t.Context(), nil, "test-host", time.Second, zerolog.Nop())
	if err != nil {
		assert.Nil(t, sampler)
		assert.Nil(t, stop)
		return
	}
	t.Cleanup(func() { _ = stop() })
	assert.NotNil(t, sampler)
}
