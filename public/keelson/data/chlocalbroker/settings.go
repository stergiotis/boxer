package chlocalbroker

import (
	"errors"
	"math"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// settingsPrelude validates req.Settings and emits SET statements for the
// safe allowlisted execution-bound settings. Server-only metadata settings
// (log_comment, replace_running_query, session_id) are accepted as no-ops so
// callers sharing queryengine.Request across chserver and chlocal stay
// compatible. Any other setting is rejected rather than silently ignored.
func settingsPrelude(settings map[string]string) (prelude string, err error) {
	if len(settings) == 0 {
		return
	}
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	var readonly string
	for _, k := range keys {
		v := strings.TrimSpace(settings[k])
		switch k {
		case "log_comment", "replace_running_query", "session_id":
			// Server-side telemetry/cancellation settings; no-op on ephemeral
			// clickhouse-local workers.
			continue
		case "readonly":
			if v != "0" && v != "1" && v != "2" {
				err = eb.Build().Str("setting", k).Str("value", v).Errorf("chlocalbroker: invalid readonly setting value")
				return "", err
			}
			readonly = "SET readonly = " + v + ";\n"
		case "max_threads", "max_block_size", "max_query_size":
			n, perr := strconv.ParseUint(v, 10, 64)
			if perr != nil || n == 0 {
				err = eb.Build().Str("setting", k).Str("value", v).Errorf("chlocalbroker: setting must be a positive integer")
				return "", err
			}
			b.WriteString("SET ")
			b.WriteString(k)
			b.WriteString(" = ")
			b.WriteString(strconv.FormatUint(n, 10))
			b.WriteString(";\n")
		case "max_result_rows":
			n, perr := strconv.ParseUint(v, 10, 64)
			if perr != nil {
				err = eb.Build().Str("setting", k).Str("value", v).Errorf("chlocalbroker: setting must be a non-negative integer")
				return "", err
			}
			b.WriteString("SET max_result_rows = ")
			b.WriteString(strconv.FormatUint(n, 10))
			b.WriteString(";\n")
		case "max_execution_time":
			f, perr := strconv.ParseFloat(v, 64)
			if perr != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
				err = eb.Build().Str("setting", k).Str("value", v).Errorf("chlocalbroker: setting must be a non-negative number")
				return "", err
			}
			b.WriteString("SET max_execution_time = ")
			b.WriteString(strconv.FormatFloat(f, 'f', -1, 64))
			b.WriteString(";\n")
		case "result_overflow_mode":
			if v != "throw" && v != "break" {
				err = eb.Build().Str("setting", k).Str("value", v).Errorf("chlocalbroker: result_overflow_mode must be throw or break")
				return "", err
			}
			b.WriteString("SET result_overflow_mode = '")
			b.WriteString(v)
			b.WriteString("';\n")
		default:
			err = eb.Build().Str("setting", k).Errorf("chlocalbroker: unsupported chlocal setting")
			return "", err
		}
	}
	// Last: once readonly is 1 the server takes no further SET.
	prelude = b.String() + readonly
	return
}

// exitCodeOf extracts the subprocess exit status from err when it wraps an
// *exec.ExitError; otherwise returns 0.
func exitCodeOf(err error) (code int32) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = int32(exitErr.ExitCode())
	}
	return
}
