package chstore

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadWindow(t *testing.T) {
	assert.Equal(t, "", loadWindow(timeZero, timeZero))
	a := mustTime(t, "2026-11-01T00:00:00Z")
	b := mustTime(t, "2026-12-01T00:00:00+01:00")
	assert.Equal(t, "`ts:ts:z64:47::0:` >= toDateTime64('2026-11-01 00:00:00.000000000', 9, 'UTC') AND `ts:ts:z64:47::0:` < toDateTime64('2026-11-30 23:00:00.000000000', 9, 'UTC')", loadWindow(a, b))
}

var timeZero time.Time

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err)
	return v
}
