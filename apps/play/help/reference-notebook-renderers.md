---
type: reference
audience: end-user
status: draft
title: Notebook renderers
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Notebook renderers

A sealed notebook (ADR-0371) is a markdown report that holds its own data. A
presentation cell in it is a `sql` fence with a renderer as its second word;
every renderer except `table` and `kv` (built into the cell stack) and `marks`
and `points` (from `notebookcells`) is one of play's result panes under its
pane id. This page lists them with what each reads. How a pane behaves beyond
its contract is in its section of the **Features** page.

A cell only picks columns of a stored record and names them, so the names
are how a record is fitted to a renderer:

```sql chart
SELECT t AS x, region AS series, p99 FROM readings
```

A column that carries a format in its name is picked by the part before
the `@`: `revenue` for `revenue@gloss/money;unit=USD`. It keeps its
format, under an alias too: `revenue AS y` is `y@gloss/money;unit=USD`.

## What each renderer reads

"Member" is a query in the cell's own `WITH` list. Play finds such a relation
as a CTE of the buffer; a notebook cell names it itself, because a cell reads
records and nothing else.

| Renderer | Reads | Also reads |
| --- | --- | --- |
| `table` | any columns, as the cell names them | a gloss in an alias, `p99 AS "p99@gloss/duration;unit=ms"`; member `cell_opts` with `heat`, `heat_min`, `heat_max`, `height`, `caption` |
| `kv` | any columns, one labelled block per row (up to 24 rows) | a gloss in an alias, including `gloss/url` links |
| `chart` | `x`, and every number left as a lane; or `x`, `y` and `z` as a heatmap | `series` to split the rows into groups; `label` to name each point; `tip` to add text to each point's hover; `lo` and `hi` together for each point's range; member `chart_opts` with `mark`, `orientation`, `log`, `step`, `colors`, `x_title` and `y_title` |
| `series` | the first time column as the axis and every numeric column as a lane, whatever they are called | members `scores` and `spans` |
| `timeline` | `_tl_time` | `_tl_time_end`, `_tl_lane`, `_tl_label`; member `bands` |
| `marks` | `_tl_time` on one time axis, with numbered flags and a legend (up to 64 rows) | `_tl_time_end` for intervals, `_tl_label` to group rows by number and hue |
| `dist` | `series`, `n`, `ps` and `qs`, one row per distribution | |
| `graphview` | member `edges` with `source` and `target` | members `vertices` and `graph_opts`; `lat` and `lon` in `vertices` put the graph on a map |
| `network` | member `edges` with `source` and `target` | member `vertices` |
| `sankey` | member `flows` with `source`, `target` and `value` | member `nodes` |
| `files` | `path` | `size`, `mtime`, `is_dir`; every other column is a column of the listing |
| `icicle` | a `stack` array and a `value`; or `id`, `parent` and `value`, one row per node | |
| `treemap` | as `icicle` | `color`, a number or a category |
| `world` | a text column of ISO country codes or country names | a numeric column to fill by |
| `points` | `lat` and `lon` in decimal degrees, on a map (up to 512 points) | `label` to name each place |
| `kanban` | `lane` and `title` | `subtitle`, `dot_<label>` tallies; member `lanes` |
| `bowtie` | `top_event`, `side` and `path`, one row per barrier of a path | `step`, `barrier`, `status`, `evidence` |
| `riskmatrix` | `id`, `p_lo`, `p_hi`, `impact_lo` and `impact_hi` | `name`, the four `inherent_*` columns |
| `tolerance` | `service`, `tolerance_hours`, `scenario` and `recovery_hours` | `tolerance` and `recovery` under a `gloss/duration` in place of the `_hours` pair |

A renderer whose required input is missing or of another shape draws nothing
and says what it wanted, in the cell. An optional member that does not fit
is left out, with a line above the picture saying so.

A member with no `FROM` is a row of settings:

```sql graphview
WITH edges AS (SELECT source, target FROM calls),
     graph_opts AS (SELECT 'hierarchical' AS layout)
SELECT * FROM edges
```

## What differs from the pane in play

- **Nothing is selected.** A click that would write a signal in play writes
  nothing, and a pane that reads a signal reads none.
- **A page shows the picture alone.** The row of controls above a pane, and
  the line that counts what it drew, are there while the cell is open for
  change and gone when it is read. What a picture leaves out, rows past a
  cap or a label without room, is still said above it. What is
  picked for a chart there, its mark, its direction or a log scale, is written
  into its `chart_opts`; what is picked for another pane lasts until the
  notebook is closed. `chart_opts` is one row, whose `mark` is `bar`, `stacked`, `line`, `scatter` or
  `range`, and `orientation` `horizontal` lays a bar, stacked or range
  chart on its side, `log` `true` starts the value axis on a log scale,
  and `step` names the series a line or scatter draws as step lines. A mark the result does not offer,
  such as `stacked` over one series, leaves the default and the status line
  says so:

  ```sql chart
  WITH chart_opts AS (SELECT 'stacked' AS mark, 'horizontal' AS orientation)
  SELECT x, routed, attention, other FROM params
  ```
- **A `label` column names the points.** Under Line, Scatter and Range each
  point's label is drawn beside it, or, where the points crowd, in free
  space near it with a line back to its point. Labels stay off the points
  and off each other, and off a drawn line where a place in reach allows;
  one that has to sit on the line dims it under its text. They are placed
  in the result's row order, so its `ORDER BY` decides which gets the place
  two would want, unless the other would then have none. A label with no
  room near its point is left out, and the line above the chart says how
  many. Every labelled point names itself and reads its values on hover,
  and a series hidden from the legend draws neither. Past 2,000 labelled
  points none is drawn.
- **A `tip` column adds to the hover.** Under Line, Scatter and Range a
  point's hover is titled by its label and reads, one fact a line, its
  `x` and its value, and then its `tip` text, which may run over several lines. A point with
  a tip and no label still has a hover. Build the text in a record, as a
  cell selects and never computes:

  ```sql chart
  WITH chart_opts AS (SELECT 'scatter' AS mark)
  SELECT size AS x, score, model AS label, tip FROM sized
  ```
- **`x_title` and `y_title` name the axes.** Without them the x axis has
  no title, and the value axis is titled by its lane when there is one lane,
  else not at all. The titles name the data's axes, so a
  horizontal chart draws `x_title` down the left, and the hover names the
  values by them:

  ```sql chart
  WITH chart_opts AS (SELECT 'scatter' AS mark, 'total parameters, B' AS x_title, 'score, 0 to 100' AS y_title)
  SELECT size AS x, score, model AS label FROM sized
  ```
- **`lo` and `hi` draw a range.** With both columns the chart offers the
  Range mark, and starts with it: each point is a dot on a whisker from
  its `lo` to its `hi`, in its series' color; `'horizontal' AS
  orientation` runs a ranking down the left. A row without both bounds
  keeps its dot and draws no whisker. Hovering reads a point's bounds, up
  to 2,000 points, and two series with a value at the same `x` draw over
  each other, so give each row its value in one series:

  ```sql chart
  WITH chart_opts AS (SELECT 'range' AS mark, 'horizontal' AS orientation)
  SELECT model AS x, mean_score AS score, min_score AS lo, max_score AS hi FROM runs
  ```
- **`step` draws step lines.** `chart_opts.step` names, separated by
  commas, the series a line or scatter draws as step lines: each value
  held until the next, a `NULL` holding the one before it, and the last
  carried on to the chart's last `x`. A running best beside the points it
  is the best of draws so; its points take no label or hover:

  ```sql chart
  WITH chart_opts AS (SELECT 'scatter' AS mark, 'best so far' AS step)
  SELECT released AS x, score, "best so far", model AS label FROM releases
  ```
- **`colors` fixes a series' color.** Series take the palette's seven
  colors in the order they come, so one that means the same in two charts
  can differ in color between them. `chart_opts.colors` names series and the
  color each takes, counted from 1, separated by commas; two series may
  share one, as a running best and the points on it do. The others take the
  colors left:

  ```sql chart
  WITH chart_opts AS (SELECT 'scatter' AS mark, 'best so far' AS step, 'frontier=3, best so far=3, other=2' AS colors)
  SELECT cost AS x, frontier, other, "best so far", model AS label FROM by_cost
  ```
- **A table's text wraps.** A text value is broken into lines at its
  column's width, its own line breaks kept, and its row grows to show it,
  up to twelve lines; a longer one shows whole on hover. Numbers stay on
  one line. Play's result grid keeps one line per row.
- **A table can tint its cells by value.** `cell_opts.heat` names the
  columns, by their names after any `AS` or by the header a gloss gives
  them, separated by commas (so a column to tint has a name without a
  comma); they share one scale from their lowest value to their highest,
  or between `heat_min` and `heat_max` where the cell gives them. A name no
  column carries, or a setting that is not a string or a number, is listed
  among the notebook's problems:

  ```sql table
  WITH cell_opts AS (SELECT 'wind,blind' AS heat, 0 AS heat_min, 100 AS heat_max)
  SELECT model, wind, blind FROM by_model
  ```
- **A cell can set its height.** Any presentation cell may add a
  `cell_opts` member with a positive `height` in pixels to raise or lower
  its box ceiling from the default:

  ```sql chart
  WITH cell_opts AS (SELECT 240 AS height)
  SELECT t AS x, region AS series, p99 FROM readings
  ```
- **A cell can have a caption.** `cell_opts.caption` is a line of text under
  the result. In the exported page it is also what a screen reader says of
  the picture:

  ```sql chart
  WITH cell_opts AS (SELECT 'Lag at the 99th percentile, by region.' AS caption)
  SELECT t AS x, region AS series, p99 FROM readings
  ```
- **A table writes a UTC time as briefly as it can.** A column of whole
  hours reads `2026-11-02 14:00`, one of whole days `2026-11-02`, with `UTC`
  under the header where there is a time of day. A time in another zone
  keeps its offset.
- **The wheel scrolls the page.** Over a `chart`, `series`, `dist` or
  `graphview` plot, and over a map, the mouse wheel scrolls the notebook;
  Ctrl+wheel or a pinch zooms the plot, and a drag still pans it.
- **A map has a basemap where the window fetches one.** `points`, and a
  `graphview` whose vertices have `lat` and `lon`, lie over the tiles of the
  server `BOXER_MAP_TILE_URL` names, in the notebook window and in mdedit.
  Opening the notebook then asks that server for the places shown. With no
  server named, in a notebook embedded in another app or a notebooklet, in
  the exported page, and where the server does not answer, coarse country
  outlines stand in. Under what an agent wrote, opened or ran, tiles come
  only where its task's grant lists the basemap, until the person runs the
  notebook.
- **The time column must be a `DateTime64` or a `Date` in the record.**
  ClickHouse writes a plain `DateTime` to Arrow as an unsigned integer, and a
  pane then sees a number.
- **The caps are the pane's.** A pane that reads 100,000 rows in play reads as
  many of a record.

## Panes that are not renderers

Table, Detail, Schema, Cards and Chat draw from their play window, and Map,
Vector field and Projection need a source a stored record is not. `table` is
the notebook's own table, not play's Table pane.

## A cell for each

The sample notebook `renderers.md` in
`public/semistructured/markdown/mdnotebook/samples` has one cell per renderer
over the smallest record that satisfies it, and every record there makes its
own rows. The widget gallery's **notebook samples** demo draws it. Two more
of its cells, as they stand in the sample:

```sql timeline
SELECT begins AS _tl_time, ends AS _tl_time_end, region AS _tl_lane FROM slow_hours
```

```sql riskmatrix
SELECT id, name, p_lo, p_hi,
       impact_lo AS "impact_lo@gloss/money;unit=EUR",
       impact_hi AS "impact_hi@gloss/money;unit=EUR"
FROM risks
```
