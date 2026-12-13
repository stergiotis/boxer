package ladingfs

import (
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// addressUsage is the address as a command's usage line names it.
const addressUsage = "MOUNT[@SNAPSHOT][:PATH]"

// addressHelp is the part of a command's description that says what an address
// is. Every reading verb takes one, so every one of them says it.
const addressHelp = "An address is MOUNT[@SNAPSHOT][:PATH]. " +
	"MOUNT is the mount's id, decimal or 0x-prefixed hex, or the name recorded for it. " +
	"SNAPSHOT is latest (what a missing one means), latest~1 for the one before it and so on, or an instant: " +
	"RFC 3339 as these commands print it, the directory name the SFTP head gives it, or Unix nanoseconds. " +
	"PATH is slash-separated and relative to the snapshot's root; a missing one is the root. " +
	"`boxer fs mounts` and `boxer fs snapshots` list what there is to name."

// sftpStamp is how the SFTP head names a snapshot's directory.
const sftpStamp = "20060102T150405.000000000Z"

// wildcard is every mount, or every snapshot, where a verb takes them all.
const wildcard = "*"

// snapRef is the snapshot part of an address before anyone asked what the
// mount holds. The zero value is the newest.
type snapRef struct {
	all bool
	// back counts from the newest: 0 is it, 1 the one before.
	back int
	// at names an instant; zero where back or all do the naming.
	at time.Time
}

// address is one MOUNT[@SNAPSHOT][:PATH] as written.
type address struct {
	text string
	// mount is empty where none was written, which only a dump of one mount
	// allows.
	mount string
	snap  snapRef
	// named is whether a snapshot was written at all.
	named bool
	path  string
}

// parseAddress takes an address apart. An instant in RFC 3339 has colons of
// its own, so the path begins at the last colon that leaves a snapshot in
// front of it.
func parseAddress(text string) (a address, err error) {
	a = address{text: text, path: ladingschema.RootKey}
	at := strings.IndexAny(text, "@:")
	if at < 0 {
		a.mount = text
		return
	}
	a.mount = text[:at]
	rest := text[at+1:]
	if text[at] == '@' {
		a.named = true
		snapText, pathText, hasPath := rest, "", false
		snap, ok := parseSnap(snapText)
		for !ok {
			colon := strings.LastIndexByte(snapText, ':')
			if colon < 0 {
				err = eb.Build().Str("address", text).Str("snapshot", rest).
					Errorf("the part after @ names no snapshot; it is latest, latest~N, * or an instant such as 2026-08-20T10:15:00.5Z")
				return
			}
			snapText, pathText, hasPath = rest[:colon], rest[colon+1:], true
			snap, ok = parseSnap(snapText)
		}
		a.snap = snap
		if !hasPath {
			return
		}
		rest = pathText
	}
	a.path, err = parsePath(rest)
	if err != nil {
		err = eb.Build().Str("address", text).Errorf("%w", err)
	}
	return
}

// parsePath reads a path of a snapshot. A leading or trailing slash is
// forgiven; a path that leaves the snapshot is not.
func parsePath(text string) (p string, err error) {
	for seg := range strings.SplitSeq(text, "/") {
		if seg == ".." {
			err = eh.Errorf("the path leaves the snapshot")
			return
		}
	}
	p = strings.TrimPrefix(path.Clean("/"+text), "/")
	if p == "" {
		p = ladingschema.RootKey
	}
	return
}

// parseSnap reads the snapshot part of an address.
func parseSnap(text string) (snap snapRef, ok bool) {
	if text == wildcard {
		return snapRef{all: true}, true
	}
	if text == "latest" {
		return snapRef{}, true
	}
	if n, isBack := strings.CutPrefix(text, "latest~"); isBack {
		back, err := strconv.ParseUint(n, 10, 31)
		return snapRef{back: int(back)}, err == nil
	}
	// A shorter number is more likely a time in another unit than a snapshot
	// taken before 2001.
	if nanos, err := strconv.ParseInt(text, 10, 64); err == nil && len(text) == 19 {
		return snapRef{at: time.Unix(0, nanos).UTC()}, true
	}
	for _, layout := range []string{time.RFC3339Nano, sftpStamp, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
		if t, err := time.Parse(layout, text); err == nil {
			return snapRef{at: t.UTC()}, true
		}
	}
	return
}
