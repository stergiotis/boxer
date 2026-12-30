package agent

import (
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// DestKindE classifies a grant destination capability into a closed tagged
// union (ADR-0438 §SD3). Every destination string parses into one of these
// kinds so reach classification, request validation, and prefix matching share
// a single source of truth.
type DestKindE uint8

const (
	// DestKindUnknown is an unrecognised destination class; conservatively
	// assigned ReachNetwork and matched only by exact string equality.
	DestKindUnknown DestKindE = iota
	// DestKindExact names a single resource or endpoint (keelson:<table>,
	// keelson-bundle:<alias>, git:<path>, clickhouse:<host:port>,
	// clickhouse-session:<host:port>, http:<name>, or bare llm).
	DestKindExact
	// DestKindConsent is a standing-consent prefix capability (publish:<prefix>,
	// expose:<prefix>) matched against target names on a delimiter boundary.
	DestKindConsent
	// DestKindNotify subscribes a task to an app's notifications (notify:<appId>).
	DestKindNotify
)

// DestinationCap is a parsed, validated grant destination capability.
type DestinationCap struct {
	Kind  DestKindE
	Class string
	Value string
	Raw   string
}

// ParseDestination parses and validates a grant destination string.
//
// Known classes are validated strictly:
//   - "llm" takes no value.
//   - "clickhouse:<host:port>" and "clickhouse-session:<host:port>" require a
//     non-empty host/endpoint.
//   - "publish:<prefix>" and "expose:<prefix>" require a non-empty publishable
//     identifier prefix ([A-Za-z_][A-Za-z0-9_]{0,63}).
//   - "keelson:<table>", "keelson-bundle:<alias>", "git:<path>", "http:<name>",
//     and "notify:<appId>" require a non-empty value.
//   - Any destination containing ".." is rejected.
//
// Unrecognised classes parse as DestKindUnknown with conservative ReachNetwork
// so forward-compatible classes never widen beneath a narrower ceiling.
// Even when err != nil, cap.Kind and cap.Class are populated so ReachOf can
// always classify reach.
func ParseDestination(raw string) (cap DestinationCap, err error) {
	cap.Raw = raw
	if strings.TrimSpace(raw) == "" {
		return cap, eh.Errorf("destination is empty")
	}
	if strings.Contains(raw, "..") {
		return cap, eh.Errorf("destination %q contains forbidden traversal segment", raw) //boxer:lint disable=CS013 reason="validation refusal returned directly to coordinator across the bus"
	}
	if raw == "llm" {
		cap.Kind = DestKindExact
		cap.Class = "llm"
		return cap, nil
	}
	class, val, hasColon := strings.Cut(raw, ":")
	cap.Class = class
	cap.Value = val
	if !hasColon {
		if strings.TrimSpace(raw) != raw {
			return cap, eh.Errorf("destination has leading or trailing whitespace")
		}
		cap.Kind = DestKindUnknown
		return cap, nil
	}
	if strings.TrimSpace(class) == "" {
		return cap, eh.Errorf("destination has empty class")
	}
	switch class {
	case "llm":
		cap.Kind = DestKindExact
		return cap, eh.Errorf("llm destination takes no target value")
	case "keelson", "keelson-bundle", "http":
		cap.Kind = DestKindExact
		if strings.TrimSpace(val) == "" {
			return cap, eh.New(raw + " names no target")
		}
	case app.ConsentClassGit:
		cap.Kind = DestKindConsent
		if strings.TrimSpace(val) == "" {
			return cap, eh.New(raw + " names no target")
		}
	case "clickhouse", "clickhouse-session":
		cap.Kind = DestKindExact
		if strings.TrimSpace(val) == "" {
			return cap, eh.New(raw + " names no endpoint, so it covers no run: ask for " + class + ":<host:port>, as a refusal or the window's state names it")
		}
	case app.ConsentClassPublish, "expose":
		cap.Kind = DestKindConsent
		valid := publishablePrefix(val)
		if valid != val || val == "" {
			what := "a publish"
			if class == "expose" {
				what = "an exposure"
			}
			why := raw + " can never cover " + what + ": a published name is at most 64 letters, digits and underscores, not starting with a digit, so no name starts with " + strconv.Quote(val)
			if valid != "" {
				why += "; ask for " + class + ":" + valid + " instead"
			}
			return cap, eh.New(why)
		}
	case "notify":
		cap.Kind = DestKindNotify
		if strings.TrimSpace(val) == "" {
			return cap, eh.New(raw + " names no app")
		}
	default:
		cap.Kind = DestKindUnknown
	}
	if strings.TrimSpace(raw) != raw {
		return cap, eh.Errorf("destination has leading or trailing whitespace")
	}
	return cap, nil
}

// Reach returns the reach class required for this destination. Unknown classes
// default conservatively to ReachNetwork.
func (inst DestinationCap) Reach() (r ReachE) {
	switch inst.Class {
	case "keelson", "keelson-bundle", app.ConsentClassPublish, app.ConsentClassGit, "notify":
		return ReachHost
	case "clickhouse", "clickhouse-session", "expose":
		return ReachData
	default:
		return ReachNetwork
	}
}

// String returns the canonical wire representation of the destination.
func (inst DestinationCap) String() (s string) {
	if inst.Raw != "" {
		return inst.Raw
	}
	if inst.Class == "llm" && inst.Value == "" {
		return "llm"
	}
	if inst.Class != "" {
		return inst.Class + ":" + inst.Value
	}
	return ""
}

// Matches reports whether this destination capability covers target.
// Exact, notify, and unknown destinations match only by exact equality.
// Consent prefix destinations match target under the same class when the
// target value matches Value on a delimiter boundary.
func (inst DestinationCap) Matches(target string) (ok bool) {
	if target == "" || strings.Contains(target, "..") {
		return false
	}
	if inst.Kind == DestKindConsent {
		prefix := inst.Class + ":"
		if !strings.HasPrefix(target, prefix) {
			return false
		}
		val := target[len(prefix):]
		if inst.Class == app.ConsentClassGit {
			return gitPathMatches(val, inst.Value)
		}
		return consentPrefixMatches(val, inst.Value)
	}
	return inst.String() == target
}

// MatchesConsentValue reports whether this destination covers an operation
// consent of class for argument value using symmetric delimiter boundaries
// (strict directory boundaries for git: paths).
func (inst DestinationCap) MatchesConsentValue(class string, value string) (ok bool) {
	if inst.Kind != DestKindConsent || class == "" || value == "" || strings.Contains(value, "..") {
		return false
	}
	if inst.Class != class || inst.Value == "" {
		return false
	}
	if inst.Class == app.ConsentClassGit {
		return gitPathMatches(value, inst.Value)
	}
	return consentPrefixMatches(value, inst.Value)
}

// gitPathMatches reports whether value equals prefix or lies strictly beneath
// prefix on a '/' directory boundary, preventing sibling-directory confusion
// such as "/srv/app" matching "/srv/app-prod" or "/srv/app_secrets".
func gitPathMatches(value string, prefix string) bool {
	if value == "" || prefix == "" || strings.Contains(value, "..") || strings.Contains(prefix, "..") {
		return false
	}
	if strings.ContainsRune(value, '\\') || strings.ContainsRune(prefix, '\\') {
		return false
	}
	norm := func(p string) string {
		if p == "/" {
			return "/"
		}
		t := strings.TrimRight(p, "/")
		if t == "" {
			return "/"
		}
		return t
	}
	v := norm(value)
	p := norm(prefix)
	if p == "/" {
		return strings.HasPrefix(v, "/")
	}
	return v == p || strings.HasPrefix(v, p+"/")
}

// consentPrefixMatches reports whether value equals prefix or extends it across
// a symmetric delimiter boundary ('/', ':', '_', '-', '.'), rejecting mid-token
// prefix confusion such as "pub" matching "public_secrets" while admitting
// "sales" matching "sales__orders" and "summary_" matching "summary_q3".
func consentPrefixMatches(value string, prefix string) bool {
	if prefix == "" || strings.Contains(prefix, "..") || !strings.HasPrefix(value, prefix) {
		return false
	}
	if len(value) == len(prefix) {
		return true
	}
	return isConsentDelimiter(prefix[len(prefix)-1]) || isConsentDelimiter(value[len(prefix)])
}

func isConsentDelimiter(b byte) bool {
	switch b {
	case '/', ':', '_', '-', '.':
		return true
	}
	return false
}

// publishablePrefix is the longest leading part of prefix that a published
// name can start with.
func publishablePrefix(prefix string) (valid string) {
	for i := 0; i < len(prefix) && i < 64; i++ {
		c := prefix[i]
		ok := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			break
		}
		valid = prefix[:i+1]
	}
	return
}
