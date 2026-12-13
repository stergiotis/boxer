// Package ladingquery writes the statements people ask of a snapshot store
// (ADR-0198 §7): find a file, search content, compare two snapshots, follow a
// path through them, sum a directory.
//
// They are text over the SQL surface's macros, which the caller expands with
// its own visibility ([github.com/stergiotis/boxer/public/fs/lading/ladingsql]),
// so a statement can also be shown to a reader and edited. The `boxer fs`
// commands and the browser both run these.
package ladingquery

import (
	"fmt"
	"strings"

	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
)

// Place is where a statement looks.
type Place struct {
	ladingsql.Scope
	// Under is a path of the snapshot: that node and everything below it.
	// Empty or the root key is the whole snapshot.
	Under string
	// WithSnap adds the snapshot instant to the columns, for a caller that
	// does not know which one it asked.
	WithSnap bool
	// Limit caps the rows; zero is no cap. A caller that has to say whether
	// it cut something asks for one more than it shows.
	Limit int
}

func (inst Place) columns() string {
	if inst.WithSnap {
		return "mount, snap, "
	}
	return "mount, "
}

func (inst Place) limit() string {
	if inst.Limit <= 0 {
		return ""
	}
	return fmt.Sprintf("\nLIMIT %d", inst.Limit)
}

// Under is the predicate for a node and everything below it, over the column
// `path`.
func Under(path string) string {
	if path == "" || path == ladingschema.RootKey {
		return "1"
	}
	return "(path = " + ladingschema.QuoteLiteral(path) + " OR startsWith(path, " + ladingschema.QuoteLiteral(path+"/") + "))"
}

// FindBy is what a file has to match. The zero value matches every file.
type FindBy struct {
	// Patterns are RE2s over the path, all of which have to match.
	Patterns []string
	// Ext is the extension with its dot, in lower case as the walker stores
	// it.
	Ext string
	// MinSize is in bytes.
	MinSize uint64
	// LargestFirst orders by size instead of by path.
	LargestFirst bool
}

// Find lists files: mount, path, size, mtime, ext, content, hash.
func Find(at Place, by FindBy) string {
	where := []string{"NOT is_dir", Under(at.Under)}
	for _, p := range by.Patterns {
		where = append(where, "match(path, "+ladingschema.QuoteLiteral(p)+")")
	}
	if by.Ext != "" {
		where = append(where, "ext = "+ladingschema.QuoteLiteral(by.Ext))
	}
	if by.MinSize > 0 {
		where = append(where, fmt.Sprintf("size >= %d", by.MinSize))
	}
	order := "mount, snap, path"
	if by.LargestFirst {
		order = "size DESC, " + order
	}
	return fmt.Sprintf(`SELECT %spath, size, mtime, ext, content, lower(hex(content_hash)) AS hash
FROM %s
WHERE %s
ORDER BY %s%s`, at.columns(), at.Call("fs"), strings.Join(where, "\n  AND "), order, at.limit())
}

// Grep lists the lines an RE2 matches: mount, path, lineno, line. Only files
// the walk marked as text take part, whose blocks end at a line's end, so a
// line is never split between two.
func Grep(at Place, pattern string) string {
	q := ladingschema.QuoteLiteral(pattern)
	// The empty piece after a block's last newline is the next block's first
	// line, not a line of this one.
	return fmt.Sprintf(`SELECT %spath, line0 + i - 1 AS lineno, line
FROM %s
ARRAY JOIN splitByChar('\n', data) AS line, arrayEnumerate(splitByChar('\n', data)) AS i
WHERE (mount, snap, path) IN (SELECT mount, snap, path FROM %s WHERE text AND %s)
  AND match(data, %s)
  AND match(line, %s)
  AND NOT (line = '' AND endsWith(data, '\n') AND i = 1 + countSubstrings(data, '\n'))
ORDER BY mount, snap, path, lineno%s`,
		at.columns(), at.Call("fsdata"), at.Call("fs"), Under(at.Under), q, q, at.limit())
}

// DiffBy is what makes two entries of one path differ.
type DiffBy struct {
	// IgnoreTimes leaves a modification time out of it, for two trees that
	// were written at different times, such as two checkouts. What is left
	// is the kind, the size, the digest and a link's target.
	IgnoreTimes bool
}

// Diff classifies every path that is not the same in two snapshots, of one
// mount or of two, as added, removed or modified: path, change, and the size,
// modification time and digest before and after, which are null on the side
// that lacks the path. Each scope names one snapshot of one mount. The
// subtree and the cap are the newer place's.
//
// A side that lacks the path reads as an empty one, which holds only under
// join_use_nulls = 0, a setting a session can change, so the statement pins it.
func Diff(older ladingsql.Scope, newer Place, by DiffBy) string {
	// A directory's size is the source's bookkeeping and no content.
	modified := "n.node_kind != o.node_kind OR n.link_target != o.link_target OR n.content_hash != o.content_hash OR (NOT n.is_dir AND n.size != o.size)"
	if !by.IgnoreTimes {
		modified += " OR n.mtime != o.mtime"
	}
	under := Under(newer.Under)
	return fmt.Sprintf(`SELECT if(n.path != '', n.path, o.path) AS path,
       multiIf(o.path = '', 'added', n.path = '', 'removed',
               %s, 'modified', 'same') AS change,
       if(o.path = '', NULL, o.size) AS size_before,
       if(n.path = '', NULL, n.size) AS size_after,
       if(o.path = '', NULL, o.mtime) AS mtime_before,
       if(n.path = '', NULL, n.mtime) AS mtime_after,
       if(o.path = '', NULL, lower(hex(o.content_hash))) AS hash_before,
       if(n.path = '', NULL, lower(hex(n.content_hash))) AS hash_after
FROM (SELECT * FROM %s WHERE %s) AS n
FULL OUTER JOIN (SELECT * FROM %s WHERE %s) AS o ON n.path = o.path
WHERE change != 'same'
ORDER BY path%s
SETTINGS join_use_nulls = 0`, modified, newer.Call("fs"), under, older.Call("fs"), under, newer.limit())
}

// History is one path in every complete snapshot of the place's mount, oldest
// first: snap, node_kind, size, mtime, content_hash, content, expires_at.
func History(at Place) string {
	at.AllSnapshots = true
	path := at.Under
	if path == "" {
		path = ladingschema.RootKey
	}
	return fmt.Sprintf(`SELECT snap, node_kind, size, mtime, lower(hex(content_hash)) AS content_hash, content, expires_at
FROM %s
WHERE path = %s
ORDER BY snap%s`, at.Call("fs"), ladingschema.QuoteLiteral(path), at.limit())
}

// Usage sums every directory's files, recursively, in one pass: mount,
// directory, bytes, files, largest first. The root's row is the total. A file
// whose content is referenced counts with its full size.
func Usage(at Place) string {
	having := "1"
	if at.Under != "" && at.Under != ladingschema.RootKey {
		having = fmt.Sprintf("directory = %s OR startsWith(directory, %s)", ladingschema.QuoteLiteral(at.Under), ladingschema.QuoteLiteral(at.Under+"/"))
	}
	group := strings.TrimSuffix(at.columns(), ", ")
	return fmt.Sprintf(`SELECT %sdirectory, sum(size) AS bytes, count() AS files
FROM %s
ARRAY JOIN arrayConcat(['.'], arrayMap(k -> arrayStringConcat(arraySlice(splitByChar('/', path), 1, k), '/'), range(1, depth))) AS directory
WHERE NOT is_dir AND %s
GROUP BY %s, directory
HAVING %s
ORDER BY bytes DESC, directory%s`, at.columns(), at.Call("fs"), Under(at.Under), group, having, at.limit())
}
