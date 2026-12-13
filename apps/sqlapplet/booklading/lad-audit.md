---
type: reference
audience: end-user
status: draft
title: Snapshot audit
summary: "Hold a snapshot's rows against what its walk recorded"
icon: "🔏"
endpoint: default
tabs: [table]
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Snapshot audit

The newest snapshot's rows, held against what the walk that wrote them
recorded: the commit record's entry count and byte total, each file's block
count, size and digest, the order of its blocks, the line each text block
starts at, and the digest of each block where the profile keeps one. A row
here means rows that were lost, doubled or altered after they were written,
which should not happen; an empty result is the good one. `check` names the
rule and `detail` says what did not agree.

This reads every block of the mount several times, so it costs what the mount
weighs; narrow `m` to one mount before running it over a large store. The
result lists the first findings; the `findings` total is on every row.

The statement is generated from the checks `boxer fs verify` runs. That
command also looks for snapshots the index does not list, which needs the
tables themselves and is not expressible here.

```sql
SET param_m = '*';
SELECT check, mount AS "mount@gloss/taggedid", snap, path, detail, count() OVER () AS findings
FROM (
SELECT check, mount, snap, path, detail FROM (
SELECT 'totals' AS check, * FROM (
SELECT s.mount AS mount, s.snap AS snap, '.' AS path,
  concat('the commit record counts ', toString(s.snap_entries), ' entries and ', toString(s.snap_bytes),
         ' bytes; the rows are ', toString(r.entries), ' and ', toString(r.bytes)) AS detail
FROM (SELECT DISTINCT mount, snap, snap_entries, snap_bytes FROM fssnap({m:String}, 'latest')) AS s
LEFT JOIN (
  SELECT mount, snap, count() AS entries, sumIf(size, path != '.') AS bytes
  FROM fs({m:String}, 'latest') GROUP BY mount, snap
) AS r ON r.mount = s.mount AND r.snap = s.snap
WHERE r.entries != s.snap_entries OR r.bytes != s.snap_bytes
)
UNION ALL
SELECT 'duplicate' AS check, * FROM (
SELECT mount, snap, path, concat(toString(count()), ' entry rows') AS detail
FROM fs({m:String}, 'latest')
GROUP BY mount, snap, path
HAVING count() > 1
)
UNION ALL
SELECT 'parent' AS check, * FROM (
SELECT DISTINCT mount, snap, path, 'its directory has no directory entry' AS detail
FROM fs({m:String}, 'latest')
WHERE path != '.' AND (mount, snap, dir) NOT IN (SELECT mount, snap, path FROM fs({m:String}, 'latest') WHERE is_dir)
)
UNION ALL
SELECT 'blocks' AS check, * FROM (
SELECT e.mount AS mount, e.snap AS snap, e.path AS path,
  concat('the entry counts ', toString(e.blocks), ' blocks and ', toString(e.size), ' bytes; the rows are ',
         toString(b.n), ' and ', toString(b.bytes), if(b.contiguous OR b.n = 0, '', ', with ordinals missing or repeated')) AS detail
FROM (SELECT DISTINCT mount, snap, path, blocks, size FROM fs({m:String}, 'latest') WHERE content = 'blocks') AS e
LEFT JOIN (
  SELECT mount, snap, path, count() AS n, sum(length(data)) AS bytes, uniqExact(seq) = n AND max(seq) + 1 = n AS contiguous
  FROM fsdata({m:String}, 'latest') GROUP BY mount, snap, path
) AS b ON b.mount = e.mount AND b.snap = e.snap AND b.path = e.path
WHERE b.n != e.blocks OR b.bytes != e.size OR (b.n > 0 AND NOT b.contiguous)
)
UNION ALL
SELECT 'orphan' AS check, * FROM (
SELECT mount, snap, path, concat(toString(count()), ' block rows and no entry that stores content') AS detail
FROM fsdata({m:String}, 'latest')
WHERE (mount, snap, path) NOT IN (SELECT mount, snap, path FROM fs({m:String}, 'latest') WHERE content = 'blocks')
GROUP BY mount, snap, path
)
UNION ALL
SELECT 'lines' AS check, * FROM (
SELECT mount, snap, path, concat('block ', toString(bad - 1), ' is not cut or numbered by its lines') AS detail
FROM (
  SELECT mount, snap, path,
    arraySort(groupArray((seq, line0, countSubstrings(data, '\n'), endsWith(data, '\n')))) AS b,
    arrayCumSum(x -> x.3, b) AS newlines,
    arrayFirstIndex((x, i) -> x.2 != 1 + if(i = 1, 0, newlines[i - 1]) OR (i < length(b) AND NOT x.4), b, arrayEnumerate(b)) AS bad
  FROM fsdata({m:String}, 'latest')
  WHERE (mount, snap, path) IN (SELECT mount, snap, path FROM fs({m:String}, 'latest') WHERE text)
  GROUP BY mount, snap, path
)
WHERE bad > 0 AND arrayAll((x, i) -> x.1 = i - 1, b, arrayEnumerate(b))
)
UNION ALL
SELECT 'block-digest' AS check, * FROM (
SELECT mount, snap, path, concat('block ', toString(seq), ' is not the bytes its digest was taken of') AS detail
FROM fsdata({m:String}, 'latest')
WHERE hash != '' AND BLAKE3(data) != hash
)
UNION ALL
SELECT 'file-digest' AS check, * FROM (
SELECT e.mount AS mount, e.snap AS snap, e.path AS path, 'the blocks are not the bytes the file''s digest was taken of' AS detail
FROM (SELECT DISTINCT mount, snap, path, blocks, size, content_hash FROM fs({m:String}, 'latest') WHERE content = 'blocks' AND blocks > 0) AS e
INNER JOIN (
  SELECT mount, snap, path, count() AS n, sum(length(data)) AS bytes, uniqExact(seq) = n AND max(seq) + 1 = n AS contiguous,
    BLAKE3(arrayStringConcat(arrayMap(x -> x.2, arraySort(x -> x.1, groupArray((seq, data)))))) AS digest
  FROM fsdata({m:String}, 'latest') GROUP BY mount, snap, path
) AS b ON b.mount = e.mount AND b.snap = e.snap AND b.path = e.path
WHERE b.n = e.blocks AND b.bytes = e.size AND b.contiguous AND b.digest != e.content_hash
)
)
)
ORDER BY check, mount, snap, path
LIMIT 100
SETTINGS join_use_nulls = 0
```
