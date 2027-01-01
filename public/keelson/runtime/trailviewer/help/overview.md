---
type: explanation
audience: operator
status: draft
title: Reading the trail viewer
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Reading the trail viewer

The viewer reads the audit trail on `boxer.facts` through the trail
marts (`dm_trail_timeline` and the per-kind views beside it). It needs
ClickHouse: on a host whose trail is not persisted the window shows one
line saying so, and why, and nothing else. The views must be installed on
the server — the host's SQL surface install does that; a server without
them answers each read with an error under the controls.

The window re-reads in the background every `BOXER_TRAILVIEWER_REFRESH`,
when you press **Refresh**, and shortly after you change the case, the
range or the filter. Drawing the window never queries ClickHouse. Its own
reads are stamped with the viewer's identity, so they appear in the trail
as query runs too.

The window has four parts. The case, the range and the time controls stand
at the top. Under them, from left to right, are the lists (**Facets**,
**Exceptions**, **Rules**, **Views**), the views of the rows (**Table**,
**Tree** and the analytic views), and **Selected row**, which opens when you
select a row and closes with its tab's close button. The foot says where the
read stands and what the evidence shows. The borders between the parts can
be dragged. The menus **Time**, **Rows** and **View** hold every command of
the window; one that does nothing now is greyed and says why when you hover
it.

The chip in the foot says where the read stands — *idle*, *reading*,
*rows*, *empty*, *failed*, *refreshing* or *stopped* — with how many rows
are held and when they were read; while a read runs, a progress bar at the
end of the foot advances one step per statement, with the step's name and the time
left, and its **Cancel** button cancels the read and holds the window: no
refill, no interval refresh and no read at the table's end until you press
**Refresh** or change the case, range or filter. A stop is not a failure;
the rows held stay. A click on the chip opens the read's state graph and
its history.

## A case

A case is one key and one value, read over one time window. The kinds:

- **run** — every row one writer run wrote (the window opens on this
  process's run).
- **window** — `run:instance`, every row of one window.
- **app** — every row one app wrote, across runs.
- **conversation** — the agentic rows of one conversation, and the audit
  events that reference it.
- **task** — the rows of one agent task.
- **subject**, **principal**, **entity** — audit events about one data
  subject, caused by one principal, or about one entity (`type:value`, the
  event's first reference).
- **destination** — egress fetches to one host.
- **all** — every row in the window, for accounting.

Pick the kind, type the value and press **Apply**. A read is always bounded
by the time window. Ranges of the form "last N units" move with the clock
on every refresh; a range such as "Yesterday" is evaluated once into fixed
times. Times are shown in the picker's zone.

## Time navigation

The window is one value with several faces, and every face changes it the
same way: the picker, the band, the detail strip and the buttons all set
the range, so **Back** can return to the one before. Nothing reads while
you are moving; a read follows once the window has settled.

The **band** under the case shows five times the window: one bar per
bucket, counting the case's rows, with the window as the shaded range on
its top edge. Drag on the top edge for a new window, drag an edge or the
body to resize or pan it, double-click the edge to zoom out to the whole
band, press Escape during a drag to put the range back. Buckets drawn
hollow are being read. The playhead is the selected row, and there is none
while no row is selected: click or drag on the band to select the newest row
of a bucket. Where the table holds no row the selection stays, and the label
under the band says *none held at* that time for a moment.

**Prev row**, **Play** and **Next row** under the band step the selection
through the rows the table holds, oldest to newest. Play shows each row
for a moment and moves on, stopping at the newest; pressed at the newest,
or with nothing selected, it starts from the oldest. Left, Right and Space
do the same while the row has focus, which Play gives it. The label beside
them is the selected row's place among the held rows, counted from the
oldest. The field at the end of the row takes a time to go to.

The **detail strip** below it is the window exactly: one lane per kind (or
status, with **View > Colour by status**), the five busiest and *other*,
each cell deeper with more rows, the hours outside Mon–Fri 08:00–18:00 shaded. Drag on the
thin strip under its axis to narrow the window to the brushed span; click
a cell to select the newest row in it.

The same row moves the window: **Earlier** and **Later** shift it by half
its span, never past now; **Zoom out** doubles it about the selected row, or
the centre; **Live** turns a fixed window into a span ending now, rounded to
a common one; **Back** returns to the previous window. The **Time** menu has
two more: **Zoom in** halves the window and **Fit** trims it to the first and
last non-empty bucket of the band. The word beside the picker says which
kind the window is: *live* moves with the clock on every refresh, *fixed*
stays. Every gesture but Live gives a fixed window. The line in the foot says
how many rows, how many buckets of what size, and which bucket was busiest.

## Table and facets

The table holds the newest rows of the case — at most
`BOXER_TRAILVIEWER_ROWS` at a time; scrolling to the end reads the next as
many. A row's time is without its date while all rows held are of one day;
hover it for the date. **Group by parent** folds rows under the model call that asked for
them. The **Facets** list shows, for kind, status, app, domain.action and
principal, the values in the case and window with their counts. A click
keeps only rows with the value, a right-click or a click with Ctrl, Cmd or
Alt removes them, and a click on a value already in the filter takes it
out. A value whose rows are kept is highlighted, and one whose rows are
removed says *left out*. The filter is always written at the top of the pane.

## The evidence line

In the foot, a badge per writer run among the rows says what the run's
sealed record shows. With more than three runs, the three shown start with
those that have a defect, and the line counts the others by state. Runs are
read eight at a time, so a wide window fills in over a few reads; a run
still waiting reads *not read yet*. The states:

- **holds** — the seals chain and name every row.
- **broken at seal N: reason** — the seal stream breaks at seal row id N.
- **gap: K rows no seal names** — rows are on the store that no seal
  covers.
- **fork: two seals follow one** — the stream forks.
- **unanchored since ordinal N** — the anchored heads break from seal N on.
- **unverified** — nothing could check the run: the trail is not durable,
  or the check failed; the reason follows.

This process's run is read from `keelson('evidence_checks')`, other runs
from the recorder's seal verification. While the rows are of more than one
run, the table's first column carries each row's mark; a run that does not
hold marks its rows and never hides them.

## The selected row

Click a row to open it at the right. The line under its headline is the
identity chain:
person › window › task › model call › tool call, with the links the row
does not carry left out. Under it, the row's exceptions, its mark and the
mark buttons (below). The tabs:

- **Fields** — every column of the row; for an audit event its outcome,
  principal, entity, the `from` claim, its attributes and references. A
  model message without text says why (below).
- **Previous** — for an audit event naming an entity, the previous event of
  the same domain and entity within `BOXER_TRAILVIEWER_LOOKBACK` (30 days by
  default), as a table of field, before, after and the change; for an agent
  grant, the previous grant of the same task.
- **Context** — the rows just before and after this one in the same writer
  run, whatever the filter hides. A click selects one.
- **Compare** — this row against a second one (below).

The trail records one time per row, when the event happened.

A model message without text reads *text not kept* in its headline whatever
the cause. The **Fields** tab tells the causes apart: the message had no
text; its call did not ask for it to be kept, or the host did not keep it;
it was kept and a **ditch** removed it, with the ditch's time and event; or
it was kept and is gone with no ditch recorded within
`BOXER_TRAILVIEWER_LOOKBACK` after it.

The **Previous** tab's verdict is on the row's own `from` claim:

- **matches the previous event** — the claim is the value the previous
  event held for a field this event changed.
- **differs from the previous event** — it is not; the previous values are
  named.
- **no previous event within the look-back** — nothing to compare against;
  where the row says its state before came from a default, that is shown.
- **a gap row lies between** — the recorder dropped rows of this run in
  between, so the previous event may be among them.

A row with a previous event and no `from` attribute makes no claim, and the
table is shown without a verdict.

**Compare with…**, in the **Compare** tab and the **Rows** menu, picks a
second row: press it and click a row, or Ctrl- or Cmd-click a row in the
table. The tab then diffs the two over the timeline's columns and, when both
are audit events, their own columns and attributes. The line above the
fields says which row is which; the older row is always on the left.

For an **entity** case, the top of the **Fields** tab
gives the entity's state as of the window's end: in each
domain the entity has events in, the last event of the entity at or before
that instant, within the look-back, and when it was.

## Exceptions and rules

**Exceptions** and **Rules** are two of the lists at the left. The rules are the viewer's, shipped as data; each raises rows
worth a look, with a one-line reason:

- **outcome** — a denied, failed, timeout or error outcome.
- **model-refused** — a model call the provider refused.
- **grant-widened** — a task's grant widened.
- **trail-row** — the trail's own rows: a gap, an invalid row, the
  recorder's configuration, a ditch, a span held for a
  store that had not opened.
- **unsealed** — a row of a writer run whose evidence line reads broken,
  fork or gap. The line names no rows, so every row of the run is listed.
  A run not read yet raises nothing until it is.
- **novel-action** — a domain.action the trail did not record in the
  look-back before the window.
- **claim-differs** — a `from` claim the previous-state read finds
  differs. The read runs for at most sixteen new rows per refill.

The rules run over the rows the window holds: its case, range and filter,
up to `BOXER_TRAILVIEWER_ROWS`. **Rules** shows each rule's predicate,
written over the marts' column names, and how many open exceptions it
raised. **Exceptions** lists them newest first; a click on a header
sorts them by it. Click one to select its row. The table's **exceptions** column shows a row's rules, or its mark once it
has one. The rules make a reading list. They decide nothing and do
nothing.

## Review marks

The selected row's **Reviewed**, **Flagged** and **Dismissed** buttons mark
the selected row, with the reason typed beside them. A dismissal needs a
reason. The mark is written to the trail itself as an audit event in the
`review` domain: one reference `trail-row:<id>`, the reason, and the
rules it clears. Its principal is a pseudonymous reference derived from
the OS user and the host, not a name. A marked row's exceptions leave the
list, and the mark shows in the table and beside the selected row.
`dm_trail_reviews` lists every mark for SQL. Each window shows a row's
latest mark.

## The analytic views

The analytic views are tabs beside **Table**; the selected row stays open
beside each of them. Each view
reads the case, the range and the filter the table last read, again on
every refresh, and states in one line what it shows and whether anything
was cut.

- **Tree** — for a **task** or **conversation** case only; for another case
  the tab says so: the rows as an
  outline, each hanging off the row its `parent-ref` names (a model call
  under the action that asked for it, an action under its model call),
  oldest first, with elapsed-ms, status and kind beside the headline. A row
  whose parent is not among the rows held is a root, and the line says how
  many. A tree of up to 200 nodes opens fully expanded. A click on a node
  selects its row, and selecting a row elsewhere selects its node.
- **Actor × object** — pick the actor (principal, app or window) and the
  object (subject, entity or operation); the grid has one row per actor,
  one column per object, and the number of rows of each pair in the cell,
  with the pair's last outcome on hover. A principal, a data subject and an
  entity are an audit event's own columns, so a matrix over one of them
  counts the case's audit events only, and says so. The grid shows the
  fifty busiest actors and objects; the line says when there were more.
- **Dotted chart** — one row per run, window, conversation or entity, time
  across, one mark per bucket of the strip's size, larger for more rows (in
  four sizes, the legend gives each size's counts). The forty busiest rows
  are drawn, the busiest on top.
- **Day × hour** — rows per weekday and hour of the day, in the picker's
  zone, as a grid of seven rows and twenty-four columns with the count in
  each cell and a tint behind it that deepens with the count. The line
  gives the rows, the busiest cell, the share of rows outside Monday to
  Friday 08:00–18:00, and the zone; when the picker's zone has no IANA
  name the hours are UTC and the line says so.
- **Series** — pick a measure (rows, tokens-in, tokens-out, elapsed-ms)
  and, for the three that are a number on a row, a statistic (sum, p50,
  p95, max); the line chart has one point per bucket of the strip's size,
  the statistic over the rows of the bucket that carry the measure. The
  line gives the buckets, the rows, the peak bucket and, for a sum, the
  total. The buckets come from the strip's width, so the chart is never
  thinned.

## Saved views

The **Views** list keeps the case, the range (as the picker shows it), the
filter, the view and the selected row's tab under a name: type it and press
**Save**; saving under a name already there replaces it. **Open** brings a
view back and **Delete** removes it. The list lives in the host's persist
store under the viewer's app id, shared by every viewer window; it is read
when the window opens.

## Send to play

**Send to play** publishes the table as it stands — the rows held, in the
columns shown — as an ad-hoc dataset named `trail_rows`, and opens a play
window reading it, where it can be sorted, searched and queried. That window
also reaches the server the marts are on: a statement naming
`keelson('trail_rows')` runs on the host and one naming `boxer.dm_trail_*` on the
server, though no one statement can name both. There is no file export. The
publish is itself recorded on the trail.

## Opening the viewer on a case

Another app can open the viewer on a case through a launch config: the
case and its value, optionally a range, a tab and a saved view's name.
Chat's Analytics tab has **Open in trail viewer**, which opens it on the
window's conversation over the last week. A config the viewer cannot read
is ignored: the window opens on its defaults and says why under the
controls.

## For an agent

The viewer declares an operations catalog (ADR-0345): everything shown
here is a query, every control a command. `list_rows` lists a case's rows
over a range and filter given as its own arguments, from the rows the
window holds, and says when its arguments reach outside what the window
read; `get_row` reads one row, `get_previous` and `get_context` the
selected row's previous state and the rows around it, `get_compare` two
held rows field by field, `get_facets` and `get_strip` the facets pane
and the strip, `get_verdict` the evidence lines, `get_exceptions` the
open exceptions of a case over a range with every rule's predicate,
`get_tree`, `get_matrix`, `get_dotted`, `get_dayhour` and `get_series`
the analytic views as the window last read them, for the case, range and
filter it read, and `get_view` every control's value and the saved views'
names. Every control has a command that sets it and never toggles:
`set_case`, `set_range`, `set_filter`, `select_row`, `set_tab`,
`set_strip`, `set_grouping`, `set_compare`, `set_matrix`, `set_dotted`,
`set_series`, `set_side`, `set_tree`, `refresh`, `stop_read` and
`open_view` change what the window shows and nothing else; `read_state`
and `read_machine` read the read's lifecycle — its current state, the
transitions allowed from it and the latest ones, and the whole graph; `save_view` and `delete_view`
write the saved views to the persist store; `send_to_play` publishes
outside the window, so the person confirms each call an agent makes.
`mark_row` writes to the trail and is not offered to agents: review is the
person's act. Row text reaches a model marked untrusted.

`set_tab` takes a view (`table`, `tree`, `matrix`, `dotted`, `dayhour`,
`series`) or a tab of the selected row (`fields`, `previous`, `context`,
`compare`), and leaves the other of the two as it is; `get_view` reports both. `tree` is refused for a case
that has none.
