---
notebook: 1
title: What boxer decided, and when
records:
  documents: {blob: decisions.blobs/7594a71d74aa7e6ebb411cd0c792499a.arrow, of: 476db07aaec31381f989e3b1d5058684, sent: 6259ce3d48c820bfad29a3639e5855c7, at: "2026-12-26T23:55:21Z"}
  headers: {blob: decisions.blobs/9d5d3015f0a49745064fa998c443c455.arrow, of: ffa484a3d7bc22c2a3a1ff6b9959cc7d, sent: 0ff8b48a9e6c72fccdb094a8400cc736, at: "2026-12-26T23:55:21Z"}
  decisions: {blob: decisions.blobs/9e8699bdbc97e9fb4ef0286a189439dc.arrow, of: 25957925fee1324f725b69f21e72bce7, sent: 472c27352a0debb7127015e873cf2f3d, at: "2026-12-26T23:55:21Z"}
  totals: {blob: decisions.blobs/e06990185460ff8ede279e5eb40b702f.arrow, of: 1ac98ca19ac96620770b71e5fa4697fa, sent: 87cbf0704ffd7a9c539182c11d936e07, at: "2026-12-26T23:55:21Z"}
  by_month: {blob: decisions.blobs/d94b4fe9593be31e5a0df90aa836ef15.arrow, of: 5ed07e3df582e36e3a08f7fa02fbd6b7, sent: 8c65b1a4b9495241966047e006b75414, at: "2026-12-26T23:55:21Z"}
  citations: {blob: decisions.blobs/2542cc9f9e39d83e7ec4628cb604cae9.arrow, of: 23f72d87e3e896f5b1bed81d2a99c56f, sent: ebf27d167ca633e4f0fc2ce707da947f, at: "2026-12-26T23:55:21Z"}
  most_cited: {blob: decisions.blobs/33e22a7c39eb1a20f31db231c39371b7.arrow, of: 4c8504ee7bcb289a31a013799bb9c2a4, sent: daf0bab1f44fdba33080b732f3841b07, at: "2026-12-26T23:55:21Z"}
  leader: {blob: decisions.blobs/7f408287987feaf56c2659b7e1d9fc97.arrow, of: 7737571e4e249200e885f45a2221830c, sent: 24a5636b7d8465db55710d9cf70ee895, at: "2026-12-26T23:55:21Z"}
  core_links: {blob: decisions.blobs/e0d9f1b67739036790a4f29a5a70e88d.arrow, of: 9ed33dc94bc99fb6e44626c28f637b9f, sent: 6f72692005f6a786b45adfde52cd2ec3, at: "2026-12-26T23:55:22Z"}
  lengths: {blob: decisions.blobs/e623d2d1d22a18ca7b7a76aa14781025.arrow, of: d327ccf7ff2bde50f6b9d535335d49cf, sent: 03834d5ae76498365ee1a0b94d9d2b70, at: "2026-12-26T23:55:22Z"}
---

# What boxer decided, and when

A design decision in boxer is written down as an architecture decision record
(ADR), a markdown file under `doc/adr`. This page reads those files as data.
There are [430](val:totals.records) of them, dated from
[16 April 2026](val:totals.first) to [24 December 2026](val:totals.last), and
[365](val:totals.accepted) are in force. [29](val:totals.dropped) were replaced,
withdrawn or put off, and are kept: a reader who meets the old idea finds why
it was left.

## By month

The date is the one in a record's header, about when it was written. The
state is the one it had when the files were read, so a record of June that
was replaced in October is among June's replaced ones. The last month is not
over.

```sql chart
WITH chart_opts AS (SELECT 'stacked' AS mark, 'records' AS y_title),
     cell_opts AS (SELECT 'Decision records by the month they were written, and their state now.' AS caption)
SELECT month AS x, state AS series, records FROM by_month
```

## What the others rest on

A record links to the others it speaks of. The one most of them speak of is
"[App runtime and capability subjects](val:leader.title)", which [72](val:leader.cited_by) others name.

```sql table
SELECT number AS "ADR", title AS "decision", cited_by AS "cited by", status, date FROM most_cited LIMIT 12
```

How the twelve cite each other:

```sql graphview
WITH edges AS (SELECT source, target FROM core_links),
     cell_opts AS (SELECT 'An arrow leads from a record to one it cites.' AS caption)
SELECT * FROM edges
```

## How long they are

Half of the records have fewer than [2883](val:totals.median_words) words.

```sql chart
WITH chart_opts AS (SELECT 'words' AS y_title, 0 AS y_min, 'none' AS legend),
     cell_opts AS (SELECT 'Words in a record, by month: the dot is the median, and half of the records lie on the bar.' AS caption, 260 AS height)
SELECT month AS x, words, lo, hi FROM lengths
```

## How this was made

`boxer markdown ingest doc/adr` reads the files into `boxer.facts`, one
ClickHouse table that holds every kind of fact boxer stores: here a row per
document, heading, link, code block and header. The queries below ran once on
that table. Their results are stored beside this text, so the page opens
without a server, and each figure above leads to the query it came from.

`LW_COMPONENT('MdDoc')` stands for the columns of one kind of row, as a named
tuple. It is expanded before the query is sent, which is why no column name
of the table appears here. A file that was read more than once has several
rows, and the newest is taken.

```sql
SELECT d.Id AS id, toUInt16(substring(d.FileName, 1, 4)) AS number,
       replaceAll(replaceRegexpOne(d.Title, '^ADR-[0-9]+: ', ''), '\\', '') AS title,
       d.Words AS words
FROM (SELECT LW_COMPONENT('MdDoc') AS d FROM boxer.facts)
WHERE match(d.FileName, '^[0-9]{4}-.*[.]md$')
ORDER BY number, d.Ts DESC LIMIT 1 BY number
```

^documents

The header of a file keeps its shape: every value is stored under its path,
and `LW_GET_LIST` reads one path.

```sql
SELECT LW_GET('foreignKey', 'mdFrontmatterDoc', 'chan:low-card-ref') AS id,
       LW_GET_LIST('stringArray', 'mdFrontmatterPath', 'chan:low-card-ref-high-card-params', 'param:/status')[1] AS status,
       toDate32(LW_GET_LIST('timeArray', 'mdFrontmatterPath', 'chan:low-card-ref-high-card-params', 'param:/date')[1]) AS date
FROM boxer.facts
WHERE LW_GET('symbol', 'mdFrontmatterKind', 'chan:low-card-ref') = 'mdFrontmatter'
ORDER BY id
```

^headers

From here on a query reads the ones before it by name.

```sql
SELECT number, title, words, status, date
FROM documents INNER JOIN headers ON headers.id = documents.id
ORDER BY number
```

^decisions

```sql
SELECT count() AS records, countIf(status = 'accepted') AS accepted,
       countIf(status IN ('superseded', 'withdrawn', 'deferred')) AS dropped,
       trimLeft(formatDateTime(min(date), '%e %M %Y')) AS first, trimLeft(formatDateTime(max(date), '%e %M %Y')) AS last,
       toUInt32(quantileExact(0.5)(words)) AS median_words
FROM decisions
```

^totals

```sql
SELECT toDateTime64(toStartOfMonth(date), 3, 'UTC') AS month,
       multiIf(status = 'accepted', 'in force', status = 'proposed', 'proposed', 'replaced or dropped') AS state,
       count() AS records
FROM decisions GROUP BY month, state ORDER BY month, state
```

^by-month

A link to another record is one whose target is a numbered file. A record
that names the same one five times cites it once.

```sql
SELECT DISTINCT documents.number AS source, toUInt16OrZero(extract(l.Target, '([0-9]{4})-[^/]*[.]md$')) AS target
FROM (SELECT LW_COMPONENT('MdLink') AS l FROM boxer.facts) AS links
INNER JOIN documents ON documents.id = l.Doc
WHERE NOT l.External AND target != 0 AND target != source
ORDER BY source, target
```

^citations

```sql
SELECT number, trimRight(splitByString(' — ', any(title))[1]) AS title, count() AS cited_by,
       any(status) AS status, trimLeft(formatDateTime(any(date), '%e %M %Y')) AS date
FROM citations INNER JOIN decisions ON decisions.number = citations.target
GROUP BY number ORDER BY cited_by DESC, number LIMIT 12
```

^most-cited

```sql
SELECT title, cited_by FROM most_cited ORDER BY cited_by DESC, number LIMIT 1
```

^leader

```sql
WITH named AS (SELECT number, concat(toString(number), ' ', title) AS name FROM most_cited)
SELECT s.name AS source, t.name AS target
FROM citations INNER JOIN named AS s ON s.number = citations.source INNER JOIN named AS t ON t.number = citations.target
ORDER BY source, target
```

^core-links

```sql
SELECT toDateTime64(toStartOfMonth(date), 3, 'UTC') AS month,
       quantileExact(0.5)(decisions.words) AS words,
       quantileExact(0.25)(decisions.words) AS lo, quantileExact(0.75)(decisions.words) AS hi
FROM decisions GROUP BY month ORDER BY month
```

^lengths
