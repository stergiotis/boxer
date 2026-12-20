package inprocbus

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// SubjectAllowed returns true if any cap in caps with a matching direction
// covers the given subject under NATS-style pattern matching. dir is the
// caller's intent (CapDirectionPub when publishing, CapDirectionSub when
// subscribing); a cap with CapDirectionBoth satisfies either.
//
// Subscribing to _INBOX.* subjects via public Subscribe is always refused,
// even when a client's cap slice names _INBOX: reply inboxes are bound
// internally by Request/OpenInbox so no client can eavesdrop on another's
// replies.
func SubjectAllowed(caps []app.SubjectFilter, subject string, dir app.CapDirectionE) (allowed bool) {
	if dir == app.CapDirectionSub && (subject == app.SubjectRootInbox || strings.HasPrefix(subject, InboxPrefix)) {
		return false
	}
	for _, c := range caps {
		if !directionAllows(c.Direction, dir) {
			continue
		}
		if dir == app.CapDirectionSub {
			if PatternCovers(c.Pattern, subject) {
				allowed = true
				return
			}
		} else if Match(c.Pattern, subject) {
			allowed = true
			return
		}
	}
	return
}

func directionAllows(have, want app.CapDirectionE) (ok bool) {
	if have == app.CapDirectionBoth {
		ok = true
		return
	}
	ok = have == want
	return
}
