//go:build integration

package chclient

import (
	"context"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPing_LiveServer exercises Ping against the CH the CLICKHOUSE_* entries
// name, localhost by default.
//
// It lives in the integration lane (ENGINEERING_PRACTICES §4) rather than
// beside the httptest-backed unit tests: it needs a real server, and the lane
// runs serially because its members share one. The rest of chclient_test.go
// stands up its own httptest server per test and stays in the default lane.
func TestPing_LiveServer(t *testing.T) {
	cfg := ConfigFromEnv()
	c := New(cfg, nil)
	if err := c.Ping(context.Background()); err != nil {
		t.Skipf("ClickHouse not reachable at %s: %v", cfg.URL, err)
	}
}

// A value sent as external data stays out of the server's query_log and
// text_log; the same value bound as a parameter is in query_log, which
// shows the test can see a leak at all.
func TestQueryExternal_StaysOutOfTheServersLogs(t *testing.T) {
	ctx := context.Background()
	cfg := ConfigFromEnv()
	c := New(cfg, nil)
	if err := c.Ping(ctx); err != nil {
		t.Skipf("ClickHouse not reachable at %s: %v", cfg.URL, err)
	}
	ext := "extmarker" + strconv.FormatInt(time.Now().UnixNano(), 36)
	par := "parmarker" + strconv.FormatInt(time.Now().UnixNano(), 36)

	body, err := c.QueryExternal(ctx, "SELECT count() FROM words WHERE w != ''", []ExternalTable{
		{Name: "words", Structure: "w String", Format: "TSV", Body: strings.NewReader(ext + "\n")},
	}, nil)
	require.NoError(t, err)
	got, _ := io.ReadAll(body)
	_ = body.Close()
	assert.Equal(t, "1", strings.TrimSpace(string(got)))

	body, err = c.QueryParams(ctx, "SELECT {w:String} != ''", map[string]string{"w": par})
	require.NoError(t, err)
	_ = body.Close()

	require.NoError(t, c.Exec(ctx, "SYSTEM FLUSH LOGS"))
	count := func(table, column, marker string) string {
		b, qerr := c.Query(ctx, "SELECT count() FROM system."+table+" WHERE event_time > now() - 600 AND position("+column+", '"+marker+"') > 0")
		if qerr != nil {
			t.Skipf("system.%s not readable: %v", table, qerr)
		}
		defer func() { _ = b.Close() }()
		out, _ := io.ReadAll(b)
		return strings.TrimSpace(string(out))
	}
	assert.NotEqual(t, "0", count("query_log", "query", par), "a bound parameter is in query_log")
	assert.Equal(t, "0", count("query_log", "query", ext), "external data is not in query_log")
	assert.Equal(t, "0", count("text_log", "message", ext), "external data is not in text_log")
}

// A row that does not parse is quoted in the server's error; the error the
// caller gets holds the code, not the row.
func TestQueryExternal_AParseErrorDoesNotQuoteTheRow(t *testing.T) {
	ctx := context.Background()
	cfg := ConfigFromEnv()
	c := New(cfg, nil)
	if err := c.Ping(ctx); err != nil {
		t.Skipf("ClickHouse not reachable at %s: %v", cfg.URL, err)
	}
	marker := "notanumber" + strconv.FormatInt(time.Now().UnixNano(), 36)
	body, err := c.QueryExternal(ctx, "SELECT sum(n) FROM t", []ExternalTable{
		{Name: "t", Structure: "n UInt64", Format: "TSV", Body: strings.NewReader(marker + "\n")},
	}, nil)
	if err == nil {
		_ = body.Close()
		t.Fatal("a row that does not parse was taken")
	}
	assert.Contains(t, err.Error(), "Code: ")
	assert.NotContains(t, err.Error(), marker)
}
