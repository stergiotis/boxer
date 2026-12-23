---
type: adr
status: proposed
date: 2026-12-22
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0436: play's panes declare the format they draw, and every surface teaches from it

## Context

A play pane that draws a result asks something of its shape: a `lane` and a
`title` column, any one number, a CTE named `flows`. Each pane knows what it
asks, and says it in a sentence of its own, written into the code that refuses
the result. That sentence is the only form the knowledge has:

- **On the dock strip** a pane that cannot draw the result carries a trailing
  ` -` ([ADR-0097](./0097-play-reactive-query-graph.md), update of 2026-07-27).
  The mark says that something is missing and not what.
- **In the pane** the sentence is drawn small and grey at the top of an
  otherwise empty body.
- **In the *Panes* menu** every sentence is listed at once. On a result with a
  text and a count column, the menu ran past the bottom of a 1200-point screen
  (observed 2026-12-22).
- **For an agent** `list_panes` returns the sentence as a reason once a result
  has been refused. The help book lists each pane's operations and not the
  columns the pane reads, so an agent learns a format by failing at it or by
  finding the right snippet.

The tabs that do not apply are useful all the same. They are where a person
finds out what else a query could show, provided the tab says how the query
has to look. The dock strip also no longer fits: with about twenty result panes
its end lies outside the window at widths below about 1600 points.

## Decision

Each pane declares the format it draws as data. The pane's own check, the guide
it shows when it cannot draw, the agent's catalog and the help book read that
one declaration. Panes that do not apply stay visible, and teach.

### SD1 — A format is a declaration

A pane's format lists its inputs. An input is the result the pane is fed, or a
CTE it reads by name, and is required or optional. An input has one or more
*forms*, for a pane that reads a result in more than one way: the Chart draws
series, or with a `z` column a heatmap. A form says what one row is, lists its
columns and carries one example.

A column has a name, a kind (number, text, time, a list of numbers and so on),
whether it is required, and one line on what it does. A pane that reads a column
under two names declares both. Two columns are not a fixed name and are declared
as what they are: a *prefix* (`dot_<label>`), and an
*open* column, which any column of the kind fills whatever its name (a Chart's
values).

The declaration covers names and kinds. Rules about the values, such as one row
per heatmap cell, stay in the pane.

### SD2 — The check reads the declaration

Which required columns are missing is computed from the declaration, and the
one-line reason is written from it. A pane keeps its own code for what the
declaration does not express, and that code runs only after the declared
columns are there. The dock mark and `list_panes` keep reading the pane's
verdict, so no surface can disagree with the pane.

### SD3 — A pane that cannot draw shows its guide

The guide replaces the sentence. It says what the pane draws and what one row
is; lists the columns, each found, missing, or present with the wrong kind; and
offers two ways on:

- **Adapt my query.** For each missing column the person picks one of the
  result's own columns, in the row that names it. The guide shows the resulting statement, the person's
  query wrapped and its columns renamed, before anything changes. Accepting it
  replaces the statement in the editor; it does not run by itself. The guide
  does not pick a column where more than one could serve, because which column
  is the lane is a fact about the data. A column of the wrong type is offered
  where a cast mends it: a plain `DateTime`, which reaches a pane as a whole
  number, in `toDateTime64`, and a path held as text in `splitByChar`. The guide
  shows the cast in the statement.
- **Show an example.** The form's example, a statement that brings its own rows
  and runs on any server, shown in the guide and put in the editor on request.

CTEs the pane reads besides, such as the Graph's `vertices`, are listed folded
at the end. They decorate a picture that has to draw first.

A play without its editor, as an applet embeds it, shows the columns and
offers neither: the query is the publisher's.

Adapting is offered only while the editor still holds the statement whose
result is on screen; otherwise the columns listed are not those of the query
that would be wrapped.

### SD4 — An agent reads the format before writing the query

`describe_pane` returns a pane's format, and, against the result the pane is
fed, the same column states the guide shows. It answers without a run, so an
agent can choose a pane and write its query at the first attempt. It is a query
in the catalog of [ADR-0270](./0270-play-operations-catalog-and-agent-limits.md).
The adapted statement is not returned: an agent writes its own with `set_sql`.

### SD5 — The help page is held to the declarations

The help book gets a reference page of the formats. A test compares it with
the declarations, so that a column added to a pane and not to the page fails.
The page is written by that test, not by hand.

### SD6 — A list of the views stands beside the result

A list of all result panes stands beside the result, grouped by the question
they answer: rows, trends, places, structure, flows, items, risk. Each entry
shows its state in words: *fits*, or what it needs. Choosing an entry opens the
pane as a dock tab, whether or not it fits; a pane that does not fit opens on
its guide. The dock holds the panes that are open, and those can still be
arranged side by side.

Some panes can only tell from the values: the World map takes any text column
and finds no country in it. Such a pane draws its guide with that reason, and
the list reads the verdict of the last draw, where the ` -` mark reads the
schema's.

The list replaces the *Panes* menu and the ` -` mark. The signal marks of
ADR-0097's update, for a pane that drives the query, move to the list with it.
This uses what the dock gained since that update: a closed tab returns to its
declared place, which was the reason hiding tabs was descoped then.

A window opens with the *Table* pane alone, and a pane can be closed from its
tab. The order of the list is fixed and does not follow the result, so that an
entry keeps its place. Which panes were open is not saved with the window, only
the one last raised, as before.

The list is a tab of its own registration. An applet or a notebook that embeds
play without it keeps what it had: every registered pane on the strip, with the
marks.

### SD7 — The first screen

*Run*, *Live* and the endpoint stay in the first row, with what the query
still needs. Opening, saving, copying, publishing and the settings of the
editor move to two menus, *Query* and *View*, in the window's menu bar
([ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md),
proposed). The tool panes beside the editor open and close as the views do;
*View* lists them, and three are open at first. The publish form opens under
the first row, as the *Open…* panel does, since a form in a menu closes with
it. The window is laid out for 1000 points of width and up, and nothing is cut
off at that width but a long state in the view list, which its hover gives in
full.

### Milestones

- **M1 — The declaration, the guide and `describe_pane`** for Kanban (named
  columns), Chart (an open column, two forms) and Sankey (a named CTE). A
  person tries these before the rest follow.
- **M2 — The other panes**, and the help page of SD5.
- **M3 — The view list** of SD6.
- **M4 — The first screen** of SD7.

## Alternatives

- **Hide the panes that do not apply.** The strip becomes short. It also hides
  every format the person has not met yet, and with it the hint that another
  query would draw something else.
- **Move them to a menu with their reasons**, which is the general advice of the
  `keelson-ux` skill (J4) and what the *Panes* menu does. A menu is read once
  and closed; it has no room for a column list, an example or a next step.
- **Keep the strip and improve only the guides.** The smallest change. The strip
  still overflows, and which of twenty tabs is worth opening is still not
  visible.
- **Better sentences.** They stay prose: an agent cannot take the column names
  from them reliably, and no test can hold them to the check.
- **Generate the format from the check.** The checks are ordinary code with
  conditions between columns; what could be read out of them is less than the
  declaration says.
- **Pick the likeliest column when adapting.** Fewer clicks, and a board sorted
  into lanes by the wrong column looks like an answer.

## Consequences

### Positive

- A new pane states its format once and gets its guide, its agent description
  and its reason from that.
- An example that stops working fails a test, not a reader.

### Negative

- A pane's format is written down apart from the code that reads the columns.
  A test holds the two together for the required columns; an optional column
  the pane reads and the declaration forgets is not caught.
- The guide takes a click per column where a guess would sometimes be right.
- With SD6, a pane is one click further away than a tab on a strip that fits.

### Neutral

- The declarations describe what the panes accept. No accepted format changes.
- Panes that take any result, such as the Table, declare no format.

## Verification plan

- **Lane.** Default `go test` in `apps/play`, and scenes for the three guides.
- **What would fail.** An example its own pane refuses; a declared required
  column whose absence the pane accepts, or the reverse; an adapted statement
  that does not parse; `describe_pane` missing from the operations page.
- **Gap.** Whether the guide teaches is a question about people. It has been
  tried with nobody yet.

## Status

Proposed 2026-12-22 — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0097](./0097-play-reactive-query-graph.md) — panes, channels and the
  marks on the dock strip.
- [ADR-0122](./0122-play-kanban-panel.md), [ADR-0159](./0159-imzero2-sankey-flow-widget.md),
  [ADR-0172](./0172-play-chart-panel.md) — the three formats of M1.
- [ADR-0270](./0270-play-operations-catalog-and-agent-limits.md) — the catalog
  `describe_pane` joins.
- [ADR-0163](./0163-play-timeseries-workbench.md) §SD2 — the scaffolds the
  Series pane offers, which the guide follows.
