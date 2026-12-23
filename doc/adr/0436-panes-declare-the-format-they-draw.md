---
type: adr
status: accepted
date: 2026-12-22
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-23
---

# ADR-0436: play's panes declare the format they draw, and every surface teaches from it

## Context

A play pane needs its result in a certain format: a `lane` and a `title`
column, any one number, a CTE named `flows`. Before this decision the only
record of that format was a sentence in the code that refuses a result.

- **On the dock strip**, a trailing ` -` marked a pane that could not draw the
  result ([ADR-0097](./0097-play-reactive-query-graph.md), update of
  2026-07-27). It did not say what was missing.
- **In the pane**, the sentence stood small and grey above an empty body.
- **In the *Panes* menu**, all the sentences were listed at once, and the menu
  could run past the bottom of the screen.
- **For an agent**, `list_panes` gave the sentence only after a result had been
  refused, so an agent learned a format by failing at it.

About twenty result panes also no longer fit on one strip. Hiding those that do
not apply would shorten it, but they are where a person finds out what else a
query could show, provided the pane says how the query has to look.

## Decision

Each pane declares its format as data. The pane's own check, the guide it shows
when it cannot draw, the agent's catalog and the help book all read that
declaration. Panes that do not apply stay in sight and teach their format.

### SD1 — A format is a declaration

- **Inputs.** A pane reads the result it is fed, and possibly CTEs by name.
  Each input is required or optional.
- **Forms.** An input has one or more forms, for a pane that reads a result in
  more than one way: the Chart draws series or, given a `z` column, a heatmap.
  A form says what one row is, lists its columns and carries an example.
- **Columns.** A column has a name, a kind (number, text, time, list of numbers
  and so on), whether it is required, and a line on what it does. It may have a
  second accepted name.
- **Columns without a fixed name.** A *prefix* column is a family such as
  `dot_<label>`. An *open* column is filled by any column of its kind, such as a
  Chart's values.

The declaration covers names and kinds. Rules about values, such as one row per
heatmap cell, stay in the pane's code.

### SD2 — The check reads the declaration

Missing required columns, and the one-line reason naming them, are computed
from the declaration. A pane's own checks run after that, once the declared
columns are there. Every surface shows the pane's verdict, so none can disagree
with it.

### SD3 — A pane that cannot draw shows its guide

The guide says what the pane draws and what one row is. It lists the columns as
found, missing or of the wrong kind, and offers two ways on:

- **Adapt my query.** For each missing column the person picks one of the
  result's columns. The guide shows the resulting statement, which wraps the
  person's query and renames its columns. Accepting puts it in the editor; it
  does not run by itself.
- **Show an example.** A statement that brings its own rows and runs on any
  server, shown in the guide and put in the editor on request.

The guide never picks a column itself, because which column is the lane is a
fact about the data. Where a cast would give a column the right kind, the guide
offers it with the cast: `toDateTime64` for a plain `DateTime`, `splitByChar`
for a path held as text.

Adapting is offered only while the editor holds the statement whose result is
on screen. In an applet, which has no editor, the guide shows only the columns:
the query is the publisher's. Optional CTEs are listed folded at the end.

### SD4 — An agent reads the format before writing the query

The query `describe_pane` joins the catalog of
[ADR-0270](./0270-play-operations-catalog-and-agent-limits.md). It returns a
pane's format and how the current result stands against it, and it answers
before any run. It does not return an adapted statement: an agent writes its
own and sets it with `set_sql`.

### SD5 — The help page is held to the declarations

The help book has a reference page of the formats, generated from the
declarations. A test fails when the two differ.

### SD6 — A list of the views stands beside the result

The list groups the result panes by the question they answer, such as rows,
places or risk. Each entry says *fits* or names what the pane needs. Its order
is fixed, so an entry keeps its place whatever the result.

Choosing an entry opens the pane as a dock tab. A pane that does not fit opens
on its guide. The dock holds only the open panes, which can be closed from
their tabs and arranged side by side. A window opens with the *Table* pane
alone, and which panes were open is not saved.

Some panes can judge only from the values: the World map takes any text column
and may find no country in it. The list shows the verdict of such a pane's last
draw.

The list replaces the *Panes* menu, the ` -` mark and the signal marks of
ADR-0097. An applet or a notebook that embeds play without the list keeps every
pane on the strip, with the marks.

### SD7 — The first screen

The first row holds *Run*, *Live*, the endpoint and what the query still needs.
Everything else moves to two menus in the window's menu bar (ADR-0416,
proposed): *Query* for what is done with the statement and its result, *View*
for what the window shows, the tool panes beside the editor included. Three of
those tool panes are open at first.

The window is laid out for a width of 1000 points and up. At that width only a
long state in the view list is cut, and its hover gives it in full.

## Alternatives

- **Hide the panes that do not apply.** The strip gets short, and the person
  never meets the formats they have not used.
- **Move them to a menu with their reasons**, as the *Panes* menu did. A menu
  has no room for a column list, an example or a next step.
- **Keep the strip and improve only the guides.** The strip still overflows and
  does not show which tab is worth opening.
- **Write better sentences.** An agent cannot reliably read column names out of
  prose, and no test can hold prose to the check.
- **Derive the format from the check.** The checks are ordinary code, and less
  can be read out of them than the declaration says.
- **Pick the likeliest column when adapting.** It saves clicks, and a board
  sorted into lanes by the wrong column looks like an answer.

## Consequences

### Positive

- A new pane states its format once and gets its guide, its agent description
  and its refusal text from it.
- A test catches an example that no longer parses.

### Negative

- The declaration stands apart from the code that reads the columns. A test
  holds the two together for required columns; an optional column that the pane
  reads and the declaration omits goes unnoticed.
- Adapting takes a click per column, even where a guess would have been right.
- Opening a pane from the list takes one more click than a tab on a strip that
  fits.

### Neutral

- No accepted format changes.
- Panes that take any result, such as the Table, declare no format.

## Verification plan

- **Lane.** Default `go test` in `apps/play`, and scenes for the guides, the
  view list and the menus.
- **What would fail.** An example that does not parse; a required column whose
  absence the pane accepts, or the reverse; an adapted statement that differs
  from the expected one; a help page that differs from the declarations.
- **Gaps.** No test runs every example against its own pane; the guide scenes
  cover some. Whether the guide teaches is a question about people: the code
  owner has tried it (2026-12-23), and nobody new to play has.

## Status

Accepted 2026-12-23.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0097](./0097-play-reactive-query-graph.md): panes, channels and the
  marks on the dock strip.
- [ADR-0122](./0122-play-kanban-panel.md),
  [ADR-0159](./0159-imzero2-sankey-flow-widget.md),
  [ADR-0172](./0172-play-chart-panel.md): the first three formats declared.
- [ADR-0163](./0163-play-timeseries-workbench.md) §SD2: the scaffolds the
  Series pane offers, which the guide follows.
- [ADR-0270](./0270-play-operations-catalog-and-agent-limits.md): the catalog
  `describe_pane` joins.
