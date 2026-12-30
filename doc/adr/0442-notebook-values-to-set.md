---
type: adr
status: proposed
date: 2026-12-27
---

> **Status: proposed — pre-human-review.** Not yet accepted; do not treat as a decision in force.

# ADR-0442: A notebook's parameters are a query of constants, drawn as fields

## Context

The same report is often wanted for another region, another first day or another
threshold. A notebook has no place for such a value:
[ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
Q3 and [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md)
Q2 leave the spelling open. A record refuses a `SET`, and a `{name:Type}` slot
has nowhere to take its value from. The value is therefore repeated in every
statement that uses it.

Two properties of the format limit what a parameter may be. A stored result is
judged by the hash of its statement, so a value kept elsewhere has to enter that
hash. And the text says everything the notebook shows, which is what lets an
agent, a diff and undo work on it.

A record can already read another one by name.

## Decision

### SD1 — One row of named constants is the notebook's parameters

```sql
SELECT 'emea' AS region, toDate('2026-11-01') AS since, 250 AS most
```

The other queries read it as they read any record, `WHERE region = (SELECT
region FROM settings)`. Nothing is added to the format: the value is part of a
statement, so a changed one makes the stored results of its readers outdated by
the rules there are, and the notebook still runs, seals and exports in a build
that knows nothing of this decision. A notebook may hold several such queries,
under any name.

### SD2 — Folded, such a query is a line of fields

`mdnotebook.ReadConstants` recognises the statement: every column is a text, a
number, `true` or `false`, or a `toDate` or `toDateTime` of a text, and has a
name; there is no source, condition or CTE. The notebook window draws a folded
one as a field for each column. Unfolded or open it is the statement, as any
query is.

A field that is left with another value writes it into the statement
(`Constants.With`, which leaves the rest as it was written) and runs the query
with the ones that read it. It is a person's change like any other: it can be
undone, is listed among the revisions, and does not reach a cell that is being
edited. A value that is not of its column's kind is refused and the field shows
the old one. What is typed is written as an escaped literal, never as SQL.

**Add a cell ▸ Values to set** puts one in to start from.

### SD3 — Deferred

- **Fields in the embedded pane and the notebooklets.** They show the statement
  as text and do not edit. A reader's value there would be an overlay on a
  committed text, which the pane has no notion of. Trigger: a notebooklet that
  is asked for one report per region.
- **A choice from a list.** A field does not know which regions exist. Trigger:
  a field that is regularly given a value no row has.

## Alternatives

- **`SET param_*` before a record.** play's spelling. A record would hold two
  statements, and the hash and the collected `WITH` list would both have to
  learn of the first.
- **Values in the frontmatter.** They would need a type system beside SQL's and
  a place in every hash.
- **A cell kind of its own.** It would say what a constant query says, in a form
  older builds draw as an unknown fence.

## Consequences

- A reader writes `(SELECT region FROM settings)` where a slot would be
  `{region:String}`. It is longer, and it is ordinary SQL that completion offers.
- The comparison still prunes the primary key. With 300,000 rows ordered by
  `(region, t)`, `region = (SELECT region FROM filter)` read the 99 of 293
  granules that the literal read, as `EXPLAIN indexes = 1` counts them. This was
  one table on one server version, not a study.
- A query that happens to be one row of constants is drawn as fields too. Its
  name unfolds it.

## Verification

`TestReadConstants` holds the kinds, the escaping and the refusals,
`TestAConstantIsSet` the change, the run and the undo. The scene
`12_values_to_set` sets a value with the keyboard on a real host and shows the
result of the query that reads it. It found that selecting the cell took the
keyboard from the field that had just been clicked.

## Status

Proposed 2026-12-27.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.

## References

- [ADR-0433](./0433-one-notebook-window.md): the window, its cells and a
  person's changes.
