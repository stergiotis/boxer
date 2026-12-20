//go:build !binary_log

package eh

import (
	"encoding/json"
	"testing"
)

func decodeZerologRecord(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("output is not valid JSON: %v\nOutput: %s", err, string(raw))
	}
	return m
}
