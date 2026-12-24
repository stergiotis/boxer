package inprocbus

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// SubjectAllowed returns true iff dir is a valid non-zero direction bitmask
// (Pub, Sub, or Both) and every requested direction bit is satisfied by at
// least one structurally valid cap in caps.
//
//   - For Pub: subject must be concrete (ValidateSubject == nil) and matched
//     by a cap carrying CapDirectionPub.
//   - For Sub: subject must be a valid pattern (ValidatePattern == nil) that
//     does not overlap _INBOX (including wildcard patterns starting with '*'
//     or '>'), covered without wildcard escalation (PatternCovers) by a cap
//     carrying CapDirectionSub.
//   - For Both: both Pub and Sub must hold independently, so separate Pub and
//     Sub caps combine as an exact bitmask union.
func SubjectAllowed(caps []app.SubjectFilter, subject string, dir app.CapDirectionE) (allowed bool) {
	if !dir.IsValid() {
		return false
	}
	if dir&app.CapDirectionPub != 0 {
		if ValidateSubject(subject) != nil {
			return false
		}
		if !allowedPub(caps, subject) {
			return false
		}
	}
	if dir&app.CapDirectionSub != 0 {
		if ValidatePattern(subject) != nil || overlapsInbox(subject) {
			return false
		}
		if !allowedSub(caps, subject) {
			return false
		}
	}
	return true
}

func allowedPub(caps []app.SubjectFilter, subject string) bool {
	for _, c := range caps {
		if !c.Direction.IsValid() || c.Direction&app.CapDirectionPub == 0 {
			continue
		}
		if ValidatePattern(c.Pattern) != nil {
			continue
		}
		if Match(c.Pattern, subject) {
			return true
		}
	}
	return false
}

func allowedSub(caps []app.SubjectFilter, pattern string) bool {
	for _, c := range caps {
		if !c.Direction.IsValid() || c.Direction&app.CapDirectionSub == 0 {
			continue
		}
		if ValidatePattern(c.Pattern) != nil {
			continue
		}
		if PatternCovers(c.Pattern, pattern) {
			return true
		}
	}
	return false
}

// overlapsInbox reports whether pattern could match any _INBOX subject,
// including wildcard patterns whose first token is '*' or '>'.
func overlapsInbox(pattern string) bool {
	first, _, _ := strings.Cut(pattern, ".")
	return first == "" || first == app.SubjectRootInbox || first == "*" || first == ">"
}
