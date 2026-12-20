package eh

import (
	"github.com/fxamacker/cbor/v2"
)

// LookupFact returns the value stored under key in the structured data of
// err or of an error it wraps (the facts eb.Build attaches), decoded into
// T. The chain is searched outside in, depth first through joined errors,
// and the first error that carries key decides: ok is false when none
// does, or when that value does not decode into T.
func LookupFact[T any](err error, key string) (v T, ok bool) {
	var seen errorSet
	raw, found := lookupRaw(err, key, &seen)
	if !found {
		return
	}
	if factDecMode.Unmarshal(raw, &v) != nil {
		var zero T
		return zero, false
	}
	return v, true
}

func lookupRaw(err error, key string, seen *errorSet) (raw cbor.RawMessage, found bool) {
	if err == nil || !seen.add(err) {
		return
	}
	if esd, isData := err.(ErrorWithStructuredDataI); isData {
		if data := esd.GetCBORStructuredData(); len(data) > 0 {
			var facts map[string]cbor.RawMessage
			if factDecMode.Unmarshal(data, &facts) == nil {
				raw, found = facts[key]
				if found {
					return
				}
			}
		}
	}
	for _, child := range unwrapChildren(err) {
		raw, found = lookupRaw(child, key, seen)
		if found {
			return
		}
	}
	return
}
