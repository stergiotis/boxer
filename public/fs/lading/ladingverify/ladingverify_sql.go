package ladingverify

import (
	"fmt"
	"strings"

	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
)

// settings is what every statement of this package ends in. The checks read a
// missing side of a join as zero or as an empty string, which holds only under
// join_use_nulls = 0, a setting a session can change.
const settings = "\nSETTINGS join_use_nulls = 0"

// checkSQL renders one check over a scope given as the two macro arguments, as
// a statement with the columns mount, snap, path and detail and a row per
// finding. The text of detail is the one [Rows] writes.
//
// [CheckIndex] is not among them: it reads the tables themselves, see
// [indexSQL].
func checkSQL(check CheckE, mount string, snap string) (sql string) {
	args := mount + ", " + snap
	entries, blocks := "fs("+args+")", "fsdata("+args+")"
	switch check {
	case CheckTotals:
		return fmt.Sprintf(`SELECT s.mount AS mount, s.snap AS snap, '%s' AS path,
  concat('the commit record counts ', toString(s.snap_entries), ' entries and ', toString(s.snap_bytes),
         ' bytes; the rows are ', toString(r.entries), ' and ', toString(r.bytes)) AS detail
FROM (SELECT DISTINCT mount, snap, snap_entries, snap_bytes FROM fssnap(%s)) AS s
LEFT JOIN (
  SELECT mount, snap, count() AS entries, sumIf(size, path != '%s') AS bytes
  FROM %s GROUP BY mount, snap
) AS r ON r.mount = s.mount AND r.snap = s.snap
WHERE r.entries != s.snap_entries OR r.bytes != s.snap_bytes`, ladingschema.RootKey, args, ladingschema.RootKey, entries)
	case CheckDuplicate:
		return fmt.Sprintf(`SELECT mount, snap, path, concat(toString(count()), ' entry rows') AS detail
FROM %s
GROUP BY mount, snap, path
HAVING count() > 1`, entries)
	case CheckParent:
		return fmt.Sprintf(`SELECT DISTINCT mount, snap, path, 'its directory has no directory entry' AS detail
FROM %s
WHERE path != '%s' AND (mount, snap, dir) NOT IN (SELECT mount, snap, path FROM %s WHERE is_dir)`,
			entries, ladingschema.RootKey, entries)
	case CheckBlocks:
		return fmt.Sprintf(`SELECT e.mount AS mount, e.snap AS snap, e.path AS path,
  concat('the entry counts ', toString(e.blocks), ' blocks and ', toString(e.size), ' bytes; the rows are ',
         toString(b.n), ' and ', toString(b.bytes), if(b.contiguous OR b.n = 0, '', ', with ordinals missing or repeated')) AS detail
FROM (SELECT DISTINCT mount, snap, path, blocks, size FROM %s WHERE content = 'blocks') AS e
LEFT JOIN (
  SELECT mount, snap, path, count() AS n, sum(length(data)) AS bytes, uniqExact(seq) = n AND max(seq) + 1 = n AS contiguous
  FROM %s GROUP BY mount, snap, path
) AS b ON b.mount = e.mount AND b.snap = e.snap AND b.path = e.path
WHERE b.n != e.blocks OR b.bytes != e.size OR (b.n > 0 AND NOT b.contiguous)`, entries, blocks)
	case CheckOrphan:
		return fmt.Sprintf(`SELECT mount, snap, path, concat(toString(count()), ' block rows and no entry that stores content') AS detail
FROM %s
WHERE (mount, snap, path) NOT IN (SELECT mount, snap, path FROM %s WHERE content = 'blocks')
GROUP BY mount, snap, path`, blocks, entries)
	case CheckLines:
		// Only a file whose ordinals count up from 0 is judged: with a block
		// missing or doubled every later number is off, and the blocks check
		// has said why.
		return fmt.Sprintf(`SELECT mount, snap, path, concat('block ', toString(bad - 1), ' is not cut or numbered by its lines') AS detail
FROM (
  SELECT mount, snap, path,
    arraySort(groupArray((seq, line0, countSubstrings(data, '\n'), endsWith(data, '\n')))) AS b,
    arrayCumSum(x -> x.3, b) AS newlines,
    arrayFirstIndex((x, i) -> x.2 != 1 + if(i = 1, 0, newlines[i - 1]) OR (i < length(b) AND NOT x.4), b, arrayEnumerate(b)) AS bad
  FROM %s
  WHERE (mount, snap, path) IN (SELECT mount, snap, path FROM %s WHERE text)
  GROUP BY mount, snap, path
)
WHERE bad > 0 AND arrayAll((x, i) -> x.1 = i - 1, b, arrayEnumerate(b))`, blocks, entries)
	case CheckBlockDigest:
		return fmt.Sprintf(`SELECT mount, snap, path, concat('block ', toString(seq), ' is not the bytes its digest was taken of') AS detail
FROM %s
WHERE hash != '' AND BLAKE3(data) != hash`, blocks)
	case CheckFileDigest:
		return fmt.Sprintf(`SELECT e.mount AS mount, e.snap AS snap, e.path AS path, 'the blocks are not the bytes the file''s digest was taken of' AS detail
FROM (SELECT DISTINCT mount, snap, path, blocks, size, content_hash FROM %s WHERE content = 'blocks' AND blocks > 0) AS e
INNER JOIN (
  SELECT mount, snap, path, count() AS n, sum(length(data)) AS bytes, uniqExact(seq) = n AND max(seq) + 1 = n AS contiguous,
    BLAKE3(arrayStringConcat(arrayMap(x -> x.2, arraySort(x -> x.1, groupArray((seq, data)))))) AS digest
  FROM %s GROUP BY mount, snap, path
) AS b ON b.mount = e.mount AND b.snap = e.snap AND b.path = e.path
WHERE b.n = e.blocks AND b.bytes = e.size AND b.contiguous AND b.digest != e.content_hash`, entries, blocks)
	}
	return ""
}

// SQL is every check that can be said over the SQL surface's macros as one
// statement: a row per finding with the columns check, mount, snap, path and
// detail. mount and snap are the macros' arguments as SQL text, a literal or a
// bound `{name:Type}` slot. It is the statement the `lading` book's audit
// chapter carries; [Store] runs the checks one by one and adds [CheckIndex].
func SQL(mount string, snap string) string {
	parts := make([]string, 0, len(AllChecks))
	for _, c := range AllChecks {
		if c == CheckIndex {
			continue
		}
		parts = append(parts, fmt.Sprintf("SELECT '%s' AS check, * FROM (\n%s\n)", c.String(), checkSQL(c, mount, snap)))
	}
	return "SELECT check, mount, snap, path, detail FROM (\n" + strings.Join(parts, "\nUNION ALL\n") + "\n)"
}

// isCommit is the predicate of a row that commits a snapshot: the root row
// with the commit record on it.
func isCommit() string {
	return ladingschema.ColNaturalKey + " = " + ladingschema.QuoteLiteral(ladingschema.RootKey) +
		" AND (" + ladingmeta.MetaComponentSQL.Kinds["LadingSnapshot"].Presence + ")"
}

// mountsIn is the scope's predicate on the tables themselves, the cutoff every
// read of the store carries included.
func mountsIn(scope ladingsql.Scope) string {
	if scope.AllMounts {
		return ladingschema.NotExpired
	}
	return fmt.Sprintf("%s = %d AND %s", ladingschema.ColID, scope.Mount.Value(), ladingschema.NotExpired)
}

// indexSQL is [CheckIndex]. The index is a materialised view's copy of the
// root rows, so the two sets of (mount, snapshot) are one set; a root row that
// arrived while the view was missing is in the first alone, and nothing ever
// puts it in the second.
func indexSQL(layout ladingschema.Layout, scope ladingsql.Scope) string {
	one := func(from string, fromPred string, in string, inPred string, detail string) string {
		return fmt.Sprintf(`SELECT DISTINCT %s AS mount, %s AS snap, '%s' AS path, '%s' AS detail
FROM %s
WHERE %s AND %s AND (%s, %s) NOT IN (SELECT %s, %s FROM %s WHERE %s AND %s)`,
			ladingschema.ColID, ladingschema.ColTs, ladingschema.RootKey, detail,
			from, mountsIn(scope), fromPred, ladingschema.ColID, ladingschema.ColTs,
			ladingschema.ColID, ladingschema.ColTs, in, mountsIn(scope), inPred)
	}
	return "SELECT mount, snap, path, detail FROM (\n" +
		one(layout.MetaTable(), isCommit(), layout.SnapTable(), "1",
			"committed, and not in the snapshot index: no query offers it") +
		"\nUNION ALL\n" +
		one(layout.SnapTable(), "1", layout.MetaTable(), isCommit(),
			"in the snapshot index, and its root row is gone") +
		"\n)"
}

// unfinishedSQL lists the instants that have rows and no root row, over both
// tables: a walk ships its blocks before its entries.
func unfinishedSQL(layout ladingschema.Layout, scope ladingsql.Scope) string {
	return fmt.Sprintf(`SELECT mount, snap, sum(n) AS rows FROM (
SELECT %[1]s AS mount, %[2]s AS snap, count() AS n, countIf(%[3]s) AS commits FROM %[4]s WHERE %[6]s GROUP BY mount, snap
UNION ALL
SELECT %[1]s AS mount, %[2]s AS snap, count() AS n, 0 AS commits FROM %[5]s WHERE %[6]s GROUP BY mount, snap
) GROUP BY mount, snap HAVING sum(commits) = 0 ORDER BY mount, snap`,
		ladingschema.ColID, ladingschema.ColTs, isCommit(), layout.MetaTable(), layout.DataTable(), mountsIn(scope))
}

// extentSQL counts what is in scope.
func extentSQL(scope ladingsql.Scope) string {
	mount, snap := scope.Args()
	args := mount + ", " + snap
	return fmt.Sprintf(`SELECT s.n AS snapshots, e.n AS entries, b.n AS blocks, b.bytes AS stored_bytes, e.unreadable AS unreadable, e.referenced AS referenced
FROM (SELECT uniqExact(mount, snap) AS n FROM fssnap(%[1]s)) AS s
CROSS JOIN (SELECT count() AS n, countIf(err != '') AS unreadable, countIf(content = 'ref') AS referenced FROM fs(%[1]s)) AS e
CROSS JOIN (SELECT count() AS n, sum(length(data)) AS bytes FROM fsdata(%[1]s)) AS b`, args)
}
