---
type: explanation
audience: end-user
status: draft
title: The Advanced mode
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The Advanced mode

## What each function returns

**ClickHouse functions** has a row for each regular expression function with the
value ClickHouse returned. Click a row to see the whole expression and the whole
value, and what is easily missed about that function. **Copy SQL** copies the
expression; its text column is named `haystack`.

**Prediction** says whether this window's own model of ClickHouse, which marks
the matches, came to the same value. ClickHouse's value is the one to trust.

Three things often surprise:

- With a capture group in the pattern, `extract` and `extractAll` return the
  first group and not the whole match. `regexpExtract` with index 0 returns the
  whole match, `extractAllGroups` every group.
- `extractAll` stops at the first place where the pattern matches the empty
  string. `countMatches` does not.
- `extractAllGroups` needs a pattern with a group and is listed only then.

## Trying a replacement

The **Replacement** field is used by `replaceRegexpOne` and `replaceRegexpAll`.
`\1` to `\9` insert a group, `\0` the whole match, and an empty field removes
the match. A replacement that ClickHouse refuses says why beside the field.

## Searching several patterns at once

**Several patterns** takes one pattern per line and searches them together with
`multiMatchAllIndices`. That function runs on another engine, VectorScan, which
accepts less than the other functions do. Each line says whether it matches, is
refused by VectorScan, or is not valid. The line numbers are those of the field,
blank lines counted.

## Comparing in the playground

**Open in play** publishes the matches of this window and what ClickHouse's
`extractAll` and `extractAllGroups` return as two tables, and opens a playground
that joins them. It needs some text to compare on.
