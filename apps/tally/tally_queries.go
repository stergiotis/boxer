package tally

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/fs/lading/ladingquery"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// location is one pane's pinned place in the store: a mount and a resolved
// snapshot instant.
type location struct {
	mount identifier.TaggedId
	snap  time.Time
}

func (l location) key() string {
	return fmt.Sprintf("%x@%d", l.mount.Value(), l.snap.UnixNano())
}

// scopePredicate restricts a relation to a directory subtree: everything
// under dir, or everything when dir is the root.
func scopePredicate(dir string) string {
	if dir == "" || dir == "." {
		return "1"
	}
	return "startsWith(path, " + ladingschema.QuoteLiteral(dir+"/") + ")"
}

// scope is the location as the shared statements name it.
func (l location) scope() ladingsql.Scope {
	return ladingsql.Scope{Mount: l.mount, Snap: l.snap}
}

// diffSQL is the Diff tab's statement: what changed under dir between two
// snapshots, or two mounts.
//
// Without times it leaves out an entry whose modification time is all that
// differs: a checkout or a copy gives every file a new one.
func diffSQL(newer, older location, dir string, times bool) string {
	return ladingquery.Diff(older.scope(), ladingquery.Place{Scope: newer.scope(), Under: dir, Limit: diffRowCap}, ladingquery.DiffBy{IgnoreTimes: !times})
}

// historySQL is one path across every complete snapshot of a mount, oldest
// first: the Versions tab of a cloud browser.
func historySQL(mount identifier.TaggedId, p string) string {
	return ladingquery.History(ladingquery.Place{Scope: ladingsql.Scope{Mount: mount}, Under: p})
}

// openInPlaySQL is what "Open in play" hands over: the pane's directory as a
// query the reader can edit — pasteable-complete, the mount and snapshot
// pinned as literals so the buffer stands on its own.
func openInPlaySQL(loc location, dir string) string {
	where := scopePredicate(dir)
	return fmt.Sprintf(`-- tally: %s at %s
SELECT path, is_dir, size, mtime, ext, content, text, lower(hex(content_hash)) AS hash
FROM fs(0x%X, %d)
WHERE %s
ORDER BY is_dir DESC, path
LIMIT 1000`,
		hexID(loc.mount), loc.snap.UTC().Format(time.RFC3339Nano),
		loc.mount.Value(), loc.snap.UnixNano(), where)
}

// rcloneMountCommand is the rclone invocation that mounts the pane's location
// read-only through the SFTP head (ADR-0198 §SD9).
func rcloneMountCommand(loc location, followLatest bool) string {
	snap := "latest"
	if !followLatest {
		snap = loc.snap.UTC().Format("20060102T150405.000000000Z")
	}
	return fmt.Sprintf(`rclone mount --read-only ':sftp,ssh="boxer fs sftp-stdio --mount 0x%X",shell_type=unix:/%s/%s' /mnt/tally`,
		loc.mount.Value(), hexID(loc.mount), snap)
}

// tableResult is a lane's result shaped for stringTable.
type tableResult struct {
	headers []string
	rows    [][]string
}

// runTable expands sql through the store's macros, over the layout cfg
// spells, and flattens every row to text. Off the render thread.
func runTable(ctx context.Context, exec recordstore.ExecutorI, cfg ladingsql.Config, sql string) (out tableResult, err error) {
	expanded, err := ladingsql.Expand(cfg, sql)
	if err != nil {
		return
	}
	for rec, qerr := range exec.QueryArrow(ctx, expanded) {
		if qerr != nil {
			err = qerr
			return
		}
		if out.headers == nil {
			for _, f := range rec.Schema().Fields() {
				out.headers = append(out.headers, f.Name)
			}
		}
		out.rows = appendRows(rec, out.rows)
		rec.Release()
		if ctx.Err() != nil {
			err = eh.Errorf("%w", ctx.Err())
			return
		}
	}
	return
}

func appendRows(rec arrow.RecordBatch, dst [][]string) [][]string {
	n := int(rec.NumRows())
	cols := int(rec.NumCols())
	for r := 0; r < n; r++ {
		row := make([]string, cols)
		for ci := 0; ci < cols; ci++ {
			row[ci] = gloss.FormatArrowElem(rec.Column(ci), int64(r))
		}
		dst = append(dst, row)
	}
	return dst
}

// columnIndex finds a header by name, -1 when absent.
func columnIndex(headers []string, name string) int {
	for i, h := range headers {
		if strings.EqualFold(h, name) {
			return i
		}
	}
	return -1
}
