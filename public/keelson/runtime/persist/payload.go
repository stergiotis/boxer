package persist

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/codec/persistreply"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// Subject grammar for runtime.persist per ADR-0026 §SD3:
//
//	runtime.persist.{alias}.{key}.{op}
const (
	SubjectPrefix = "runtime.persist."
	OpGet         = "get"
	OpSet         = "set"
	OpDelete      = "delete"
)

// SubjectFor builds the canonical request subject for (alias, key, op).
func SubjectFor(alias, key, op string) (subject string) {
	subject = SubjectPrefix + alias + "." + key + "." + op
	return
}

func validPersistedKey(k string) bool {
	if k == "" || k == "-" || k == "_" {
		return false
	}
	if strings.HasPrefix(k, ".") || strings.HasSuffix(k, ".") || strings.Contains(k, "..") {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c <= ' ' || c >= 0x7f || c == '*' || c == '>' {
			return false
		}
	}
	return true
}

// CapsFor builds the host-injected publish capabilities for an app's declared
// PersistedKeys. Exact keys receive per-key filters (runtime.persist.{alias}.{key}.*);
// prefix keys ending in '-' or '_' receive a bounded two-token filter enforced
// against PersistedKeys by Service. Malformed or wildcard keys are skipped.
func CapsFor(alias string, persistedKeys []string) (caps []app.SubjectFilter) {
	if alias == "" || len(persistedKeys) == 0 {
		return nil
	}
	hasPrefix := false
	for _, k := range persistedKeys {
		if !validPersistedKey(k) {
			continue
		}
		if strings.HasSuffix(k, "-") || strings.HasSuffix(k, "_") {
			hasPrefix = true
			continue
		}
		caps = append(caps, app.SubjectFilter{
			Pattern:   SubjectPrefix + alias + "." + k + ".*",
			Direction: app.CapDirectionPub,
			Reason:    "host-injected for declared PersistedKeys",
		})
	}
	if hasPrefix {
		caps = append(caps, app.SubjectFilter{
			Pattern:   SubjectPrefix + alias + ".*.*",
			Direction: app.CapDirectionPub,
			Reason:    "host-injected for declared PersistedKeys prefix",
		})
	}
	return caps
}

// KeyAllowed reports whether key is covered by declared PersistedKeys (exact
// match, or prefix match for validated keys ending in '-' or '_').
func KeyAllowed(declared []string, key string) bool {
	if !validPersistedKey(key) {
		return false
	}
	for _, k := range declared {
		if !validPersistedKey(k) {
			continue
		}
		if k == key {
			return true
		}
		if (strings.HasSuffix(k, "-") || strings.HasSuffix(k, "_")) && strings.HasPrefix(key, k) {
			return true
		}
	}
	return false
}

// PersistReply is the response envelope returned on every operation.
// Found and Value populate on a successful Get; Error populates on any
// failure. Set and Delete return an empty reply on success.
type PersistReply struct {
	Found bool   `json:"found,omitempty"`
	Value []byte `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// MarshalReply encodes a reply for transmission as Msg.Payload. The
// codec wire form (persistreply.PersistReply) lives in
// keelson/runtime/codec/persistreply; this helper handles the
// boundary translation so callers keep using the broker's native
// shape. The Error field maps to the cross-DTO `reason` vocabulary
// column.
func MarshalReply(r PersistReply) (b []byte, err error) {
	wire := persistreply.PersistReply{
		Found:  r.Found,
		Value:  r.Value,
		Reason: r.Error,
	}
	b, err = buscodec.Encode(wire)
	if err != nil {
		err = eh.Errorf("marshal persist reply: %w", err)
	}
	return
}

// UnmarshalReply is the inverse of MarshalReply.
func UnmarshalReply(b []byte) (r PersistReply, err error) {
	var wire persistreply.PersistReply
	wire, err = buscodec.Decode[persistreply.PersistReply](b)
	if err != nil {
		err = eh.Errorf("unmarshal persist reply: %w", err)
		return
	}
	r = PersistReply{
		Found: wire.Found,
		Value: wire.Value,
		Error: wire.Reason,
	}
	return
}
