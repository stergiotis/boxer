package loadstudy

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTruncateUnixInterval(t *testing.T) {
	// Step 7 does not divide 62135596800 (the Go zero-time to Unix-epoch offset),
	// so time.Time.Truncate would misalign against ClickHouse's toStartOfInterval.
	raw := time.Unix(1_700_000_005, 0).UTC()
	got := truncateUnixInterval(raw, 7)
	assert.Equal(t, int64(0), got.Unix()%7)
	assert.False(t, got.After(raw))
	assert.Less(t, raw.Unix()-got.Unix(), int64(7))
}

func TestMetricSQLFiltersMaxPlausibleBeforeSum(t *testing.T) {
	from := time.Unix(1_700_000_000, 0).UTC()
	to := from.Add(time.Hour)
	sql := metricSQL([]Channel{
		{Name: "net_rx", Prefix: "NetworkReceiveBytes_", MaxPlausible: 1e12},
		{Name: "cpu_user", Metric: "OSUserTimeNormalized"},
	}, from, to, 10)
	assert.Contains(t, sql, "startsWith(metric, 'NetworkReceiveBytes_') AND value < 1e+12")
	assert.Contains(t, sql, "metric = 'OSUserTimeNormalized'")
}

func TestChannelValidation(t *testing.T) {
	assert.Error(t, validateChannels([]Channel{{Name: "", Metric: "M"}}))
	assert.Error(t, validateChannels([]Channel{{Name: "a", Metric: "M"}, {Name: "a", Metric: "M2"}}))
	assert.Error(t, validateChannels([]Channel{{Name: "a"}}))
	assert.Error(t, validateChannels([]Channel{{Name: "a", Metric: "M", Prefix: "P"}}))
	assert.Error(t, validateChannels([]Channel{{Name: "a", Metric: "M", MaxPlausible: -1}}))
	assert.Error(t, validateChannels([]Channel{{Name: "a", Metric: "M", MaxPlausible: math.NaN()}}))
	assert.NoError(t, validateChannels(DefaultChannels))
}

func TestDescribeAndLabelledFractionEdgeCases(t *testing.T) {
	assert.Equal(t, 0.0, LabelledFraction(nil))
	assert.Equal(t, 0.0, LabelledFraction([]bool{}))
	assert.InDelta(t, 0.5, LabelledFraction([]bool{true, false}), 1e-12)

	// Large constant series must report Constant == true without cancellation drift.
	dConst := Describe([]float64{1e15, 1e15, 1e15, 1e15})
	assert.True(t, dConst.Constant)
	assert.Equal(t, 0.0, dConst.StdDev)

	// Distinct values with tiny spread must report Constant == false (Min != Max).
	dTiny := Describe([]float64{1.0, 1.0 + 1e-15})
	assert.False(t, dTiny.Constant)
}

func TestClientNilHTTPAndMalformedTSVPropagation(t *testing.T) {
	// Nil client rejected cleanly.
	var nilClient *Client
	_, err := nilClient.QueryTSV(context.Background(), "SELECT 1")
	require.Error(t, err)

	// Client with HTTP == nil falls back to http.DefaultClient and propagates parse errors.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-a-timestamp\tcpu_user\t1.0\n"))
	}))
	defer srv.Close()

	client := &Client{Endpoint: srv.URL, HTTP: nil}
	from := time.Unix(1_700_000_000, 0).UTC()
	_, err = Extract(context.Background(), client, Spec{
		From:        from,
		To:          from.Add(2 * time.Minute),
		StepSeconds: 60,
		Channels:    []Channel{{Name: "cpu_user", Metric: "OSUserTimeNormalized"}},
	})
	require.Error(t, err)
}
