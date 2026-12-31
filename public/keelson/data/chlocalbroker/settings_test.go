package chlocalbroker

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettingsPrelude(t *testing.T) {
	p, err := settingsPrelude(nil)
	require.NoError(t, err)
	assert.Empty(t, p)

	// Server-only telemetry settings are accepted as no-ops.
	p, err = settingsPrelude(map[string]string{
		"log_comment":           `{"k":"v"}`,
		"replace_running_query": "1",
		"session_id":            "s1",
	})
	require.NoError(t, err)
	assert.Empty(t, p)

	// Safe execution settings emit deterministic SET statements.
	p, err = settingsPrelude(map[string]string{
		"readonly":             "2",
		"max_result_rows":      "100",
		"result_overflow_mode": "break",
		"max_execution_time":   "5.5",
		"max_threads":          "2",
		"max_block_size":       "4096",
		"max_query_size":       "1048576",
	})
	require.NoError(t, err)
	assert.Equal(t,
		"SET max_block_size = 4096;\n"+
			"SET max_execution_time = 5.5;\n"+
			"SET max_query_size = 1048576;\n"+
			"SET max_result_rows = 100;\n"+
			"SET max_threads = 2;\n"+
			"SET result_overflow_mode = 'break';\n"+
			"SET readonly = 2;\n",
		p,
	)

	// Invalid values and unsupported settings are rejected.
	for _, tc := range []map[string]string{
		{"readonly": "3"},
		{"readonly": "1; DROP TABLE t"},
		{"max_threads": "0"},
		{"max_block_size": "-1"},
		{"max_query_size": "0"},
		{"max_result_rows": "-5"},
		{"max_execution_time": "NaN"},
		{"result_overflow_mode": "evil"},
		{"allow_experimental_foo": "1"},
		{"max_memory_usage": "999999999999"},
	} {
		_, err := settingsPrelude(tc)
		assert.Error(t, err, "settings=%v", tc)
	}
}

func TestExitCodeOf(t *testing.T) {
	assert.Equal(t, int32(0), exitCodeOf(nil))
	assert.Equal(t, int32(0), exitCodeOf(errors.New("plain error")))

	err := exec.Command("sh", "-c", "exit 42").Run()
	require.Error(t, err)
	assert.Equal(t, int32(42), exitCodeOf(err))
}
