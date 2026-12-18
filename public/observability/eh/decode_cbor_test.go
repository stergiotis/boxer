//go:build binary_log

package eh

import (
	"fmt"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

func decodeZerologRecord(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var v any
	if err := factDecMode.Unmarshal(raw, &v); err != nil {
		t.Fatalf("output is not valid CBOR: %v", err)
	}
	norm, ok := normalizeCBORValue(v).(map[string]any)
	if !ok {
		t.Fatalf("expected CBOR map at root, got %T", v)
	}
	return norm
}

func normalizeCBORValue(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeCBORValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeCBORValue(val)
		}
		return out
	case uint64:
		return float64(x)
	case int64:
		return float64(x)
	case cbor.Tag:
		return normalizeCBORValue(x.Content)
	default:
		return v
	}
}
