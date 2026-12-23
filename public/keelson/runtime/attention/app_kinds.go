package attention

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// AppKindSpec describes an application-declared event kind on the attention
// scale (ADR-0434). App kinds can never enter ScaleWaiting.
type AppKindSpec struct {
	// Kind is a dot-namespaced lowercase ASCII identifier (for example
	// "mail.watched" or "mail.send-failed").
	Kind string
	// Label is the plain-language row label shown in the host attention grid.
	Label string
	// Default is the starting level on ScaleAttention (LevelData, LevelMessage,
	// or LevelHighlight). Waiting-scale levels are refused at registration.
	Default LevelE
	// Untrusted marks kinds whose notices carry externally authored text;
	// Notices.Notify forces Notice.Untrusted = true on every notice of this kind.
	Untrusted bool
}

var (
	appKindsMu sync.RWMutex
	appKinds   = map[string]AppKindSpec{}
)

// RegisterAppKind registers an application-declared attention-scale kind
// (ADR-0434 §SD1). Identical re-registration is idempotent; conflicting
// definitions, collisions with built-in kinds, invalid names, and any
// waiting-scale default are refused.
func RegisterAppKind(spec AppKindSpec) (err error) {
	spec.Kind = strings.TrimSpace(spec.Kind)
	spec.Label = strings.TrimSpace(spec.Label)
	if !validAppKindName(spec.Kind) {
		return eb.Build().Str("kind", spec.Kind).Errorf("app attention kind must be dot-namespaced lowercase ASCII (domain.event)")
	}
	if spec.Default.Scale() != ScaleAttention {
		return eb.Build().Str("kind", spec.Kind).Stringer("default", spec.Default).Errorf("app attention kind default must lie on ScaleAttention")
	}
	if isBuiltinKind(spec.Kind) {
		return eb.Build().Str("kind", spec.Kind).Errorf("app attention kind collides with a built-in kind")
	}
	appKindsMu.Lock()
	defer appKindsMu.Unlock()
	if prev, exists := appKinds[spec.Kind]; exists {
		if prev == spec {
			return nil
		}
		return eb.Build().Str("kind", spec.Kind).Errorf("conflicting registration for app attention kind")
	}
	appKinds[spec.Kind] = spec
	return nil
}

// RegisteredAppKinds returns a sorted snapshot of all registered app kinds.
func RegisteredAppKinds() (out []AppKindSpec) {
	appKindsMu.RLock()
	out = make([]AppKindSpec, 0, len(appKinds))
	for _, spec := range appKinds {
		out = append(out, spec)
	}
	appKindsMu.RUnlock()
	slices.SortFunc(out, func(a, b AppKindSpec) int {
		return cmp.Compare(a.Kind, b.Kind)
	})
	return out
}

func lookupAppKind(kind string) (spec AppKindSpec, ok bool) {
	appKindsMu.RLock()
	spec, ok = appKinds[kind]
	appKindsMu.RUnlock()
	return
}

// unregisterAppKindForTest removes a kind registered during a unit test.
func unregisterAppKindForTest(kind string) {
	appKindsMu.Lock()
	delete(appKinds, kind)
	appKindsMu.Unlock()
}

func isBuiltinKind(kind string) bool {
	if slices.Contains(hostKinds, kind) || slices.Contains(jobKinds, kind) ||
		slices.Contains(windowKinds, kind) || slices.Contains(queueKinds, kind) {
		return true
	}
	_, ok := agentrun.ParseKind(kind)
	return ok
}

func validAppKindName(kind string) bool {
	if kind == "" || len(kind) > 64 {
		return false
	}
	dot := strings.IndexByte(kind, '.')
	if dot <= 0 || dot == len(kind)-1 {
		return false
	}
	for _, seg := range strings.Split(kind, ".") {
		if len(seg) == 0 {
			return false
		}
		for i := 0; i < len(seg); i++ {
			b := seg[i]
			isLower := b >= 'a' && b <= 'z'
			isDigit := b >= '0' && b <= '9'
			isSep := b == '-' || b == '_'
			if i == 0 && !isLower {
				return false
			}
			if !isLower && !isDigit && !isSep {
				return false
			}
		}
	}
	return true
}
