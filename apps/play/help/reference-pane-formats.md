---
type: reference
audience: end-user
status: draft
title: What each pane draws
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# What each pane draws

A result pane draws results of one shape. This page lists, per pane, what one
row stands for and which columns it reads. A pane that cannot draw the result
in front of you shows the same list in its tab, with what is missing, and
offers to adapt your query or to show an example. An agent reads it with
`describe_pane`.

A column is found by its name, so `AS` in the query is how a result is fitted
to a pane. Where the page says *any name*, a column is found by its type
instead. A plain `DateTime` reaches the panes as a whole number, so a time column
has to be a `DateTime64`: `toDateTime64(ts, 3)`.

The Table, Detail, Schema and Projection panes take any result and are not
listed. The page is written from the panes' own declarations, and a test keeps
the two equal.

## Kanban

A board: cards sorted into lanes. Pane id: `kanban`.

One row is one card.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `lane` | any | yes | the card's lane; lanes keep the order of the rows |
| `title` | any | yes | the card's title |
| `subtitle` | any |  | a second line on the card |
| `dot_<label>` | whole number |  | a count drawn as dots; up to three such columns |

```sql
SELECT status AS lane, name AS title FROM t
```

From a CTE named `lanes`, which may be left out. One row is one lane, in the order the board shows them, empty ones included.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `lane` | any | yes | the lane's name, as the cards spell it |

```text
lanes AS (SELECT arrayJoin(['To do', 'Doing', 'Done']) AS lane)
```

## Chart

Bars, lines or points, or a heatmap. Pane id: `chart`.

Read as **series**. One row is one position along the axis. Every column with a number becomes a series.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| *any name* | number | yes | one series per such column |
| `x` | any |  | the position; without it the rows are numbered |
| `series` | any |  | splits the values into one series per distinct entry |
| `lo` | number |  | the low end of a value's range; needs hi |
| `hi` | number |  | the high end of a value's range; needs lo |
| `label` | any |  | a name drawn beside the point |
| `tip` | any |  | a text shown when the pointer is on the point |

```sql
SELECT kind AS x, count() AS n FROM t GROUP BY x ORDER BY n DESC
```

Read as **heatmap** when the result has `z`. One row is one cell; no two rows share a cell.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `x` | any | yes | the cell's column |
| `y` | any | yes | the cell's row |
| `z` | number | yes | the value the cell is coloured by |

```sql
SELECT toHour(ts) AS x, toDayOfWeek(ts) AS y, count() AS z FROM t GROUP BY x, y
```

## Sankey

Flows between nodes, as bands as wide as their value. Pane id: `sankey`.

From a CTE named `flows`. One row is one flow. Rows with the same source and target are added up.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `source` | any | yes | the node the flow leaves |
| `target` | any | yes | the node it reaches |
| `value` | any | yes | how much flows, a number above zero |
| `label` | any |  | a text shown for the flow |
| `tone` | any |  | a design-system tone for its colour |

```sql
WITH flows AS (SELECT a AS source, b AS target, sum(v) AS value FROM t GROUP BY 1, 2) SELECT * FROM flows
```

From a CTE named `nodes`, which may be left out. One row decorates one node.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | the node, as the flows name it |
| `label` | any |  | the name drawn instead of the id |
| `stage` | any |  | the column the node stands in; given for every node, the columns are fixed |
| `order` | any |  | its place within the column |
| `group` | any |  | nodes of one group share a colour |
| `tone` | any |  | a design-system tone for its colour |

```text
nodes AS (SELECT id, name AS label FROM t)
```

## Series

Numbers against time, one line each. Pane id: `series`.

One row is one moment.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| *any name* | time | yes | the axis: the first DateTime64 or Date; a plain DateTime needs the cast |
| *any name* | number | yes | one line per such column |

```sql
SELECT toDateTime64(ts, 3) AS time, value FROM t ORDER BY time
```

From a CTE named `scores`, which may be left out. One row is one moment's anomaly score, drawn on a plot of its own.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| *any name* | time | yes | the moment, on the series' axis |
| `score` | number | yes | the score |

```text
scores AS (SELECT tsAnomalyScores(t, v, 60) FROM base)
```

From a CTE named `spans`, which may be left out. One row is one stretch of time, shaded behind both plots.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `_tl_band_from` | date and time | yes | where it begins |
| `_tl_band_to` | date and time | yes | where it ends |
| `_tl_band_color` | text | yes | a design-system colour, such as accent.default |
| `_tl_band_label` | text |  | its name |

```text
spans AS (SELECT tsAnomalySpans(t, v, 60, 3) FROM base)
```

## Timeline

Events on a calendar axis, as spans, named moments or bare points. Pane id: `timeline`.

Read as **spans** when the result has `_tl_time_end`. One row is one stretch of time.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `_tl_time` | date and time | yes | where it begins |
| `_tl_time_end` | date and time | yes | where it ends |
| `_tl_lane` | text |  | the lane it is drawn in |
| `_tl_intensity` | number |  | how strongly it is coloured |

```sql
SELECT toDateTime64(began, 3) AS _tl_time, toDateTime64(ended, 3) AS _tl_time_end, kind AS _tl_lane FROM t
```

Read as **named moments** when the result has `_tl_label`. One row is one moment with a name.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `_tl_time` | date and time | yes | the moment |
| `_tl_label` | text | yes | its name |

```sql
SELECT toDateTime64(ts, 3) AS _tl_time, title AS _tl_label FROM t
```

Read as **points**. One row is one moment.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `_tl_time` | date and time | yes | the moment |

```sql
SELECT toDateTime64(ts, 3) AS _tl_time FROM t
```

## Distribution

How the values of a column are spread, one curve per series. Pane id: `dist`.

One row is one series, summed up as its quantiles.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `series` | any | yes | the series' name |
| `n` | whole number | yes | how many values it has |
| `ps` | list of numbers | yes | the probabilities, rising, between 0 and 1 |
| `qs` | list of numbers | yes | the quantile at each of them |
| `n_null` | whole number |  | how many values were NULL |
| `x_min` | number |  | the smallest value |
| `x_max` | number |  | the largest value |
| `mean` | number |  | the mean |
| `sd` | number |  | the standard deviation |
| `skew` | number |  | the skewness |
| `kurt` | number |  | the kurtosis |
| `hist_lo` | list of numbers |  | each histogram bin's low end; needs hist_hi and hist_w |
| `hist_hi` | list of numbers |  | each bin's high end |
| `hist_w` | list of numbers |  | each bin's weight |
| `estimator` | any |  | what computed the quantiles |

```sql
SELECT descriptiveStatistics(x) FROM t
```

## Treemap

A hierarchy as nested rectangles, each as large as its value. Pane id: `treemap`.

Read as **nodes** when the result has `parent`. One row is one node.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | the node |
| `parent` | any | yes | the id of the node above; empty for a root |
| `value` | any | yes | its own quantity, without what lies below it |
| `label` | any |  | the name drawn instead of the id |
| `unit` | any |  | the unit the values are shown with |
| `color` | any |  | a number or a name each cell is coloured by |
| `color_min` | any |  | the low end of a numeric colour scale |
| `color_max` | any |  | the high end of it |
| `color_unit` | any |  | the colour's unit |

```sql
SELECT id, parent_id AS parent, size AS value FROM t
```

Read as **paths**. One row is one path from the root to a leaf. What lies between is added up.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `stack` | list | yes | the path, outermost first; split a text at its separator |
| `value` | any | yes | its own quantity, without what lies below it |
| `unit` | any |  | the unit the values are shown with |
| `color` | any |  | a number or a name each cell is coloured by |
| `color_min` | any |  | the low end of a numeric colour scale |
| `color_max` | any |  | the high end of it |
| `color_unit` | any |  | the colour's unit |

```sql
SELECT splitByChar('/', path) AS stack, sum(bytes) AS value FROM t GROUP BY stack
```

## Icicle

A hierarchy as stacked bars, each as wide as its value. Pane id: `icicle`.

Read as **nodes** when the result has `parent`. One row is one node.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | the node |
| `parent` | any | yes | the id of the node above; empty for a root |
| `value` | any | yes | its own quantity, without what lies below it |
| `label` | any |  | the name drawn instead of the id |
| `unit` | any |  | the unit the values are shown with |

```sql
SELECT id, parent_id AS parent, size AS value FROM t
```

Read as **paths**. One row is one path from the root to a leaf. What lies between is added up.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `stack` | list | yes | the path, outermost first; split a text at its separator |
| `value` | any | yes | its own quantity, without what lies below it |
| `unit` | any |  | the unit the values are shown with |

```sql
SELECT splitByChar('/', path) AS stack, sum(bytes) AS value FROM t GROUP BY stack
```

## World

Countries, coloured by a value. Pane id: `world`.

One row is one country.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| *any name* | text | yes | ISO 3166 codes of two or three letters, or country names, in half of its values or more |
| *any name* | number |  | the value a country is coloured by; the pane chooses among several |

```sql
SELECT country, count() AS n FROM t GROUP BY country
```

## Vector field

A field of directions, as particles drifting on a map. Pane id: `vectorfield`.

From a CTE named `vector_field`. One row is one point of a regular grid, at one time.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `lat` | number or decimal | yes | degrees north |
| `lon` | number or decimal | yes | degrees east |
| `u` | number or decimal | yes | the speed towards the east |
| `v` | number or decimal | yes | the speed towards the north |
| `t` | any |  | the time, for a field that changes |

```sql
WITH vector_field AS (SELECT lat, lon, wind_east AS u, wind_north AS v FROM t) SELECT count() FROM vector_field
```

From a CTE named `vector_field_opts`, which may be left out. Its one row describes the field.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `name` | any |  | the field's name |
| `unit` | any |  | the unit of the speed |
| `speed_max` | any |  | the speed at the top of the colour scale |
| `family` | any |  | a field family of stored tables, read in place of the query |

```text
vector_field_opts AS (SELECT 'wind' AS name, 'm/s' AS unit)
```

From a CTE named `vector_field_sites`, which may be left out. One row is one place the field was measured at.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `lat` | number | yes | degrees north |
| `lon` | number | yes | degrees east |
| `label` | any |  | its name |
| `radius_km` | number |  | the radius it stands for, in kilometres |

```text
vector_field_sites AS (SELECT lat, lon, station AS label FROM s)
```

## Network

Nodes and the edges between them, laid out in layers. Pane id: `network`.

From a CTE named `edges`. One row is one edge.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `source` | any | yes | the node the edge leaves |
| `target` | any | yes | the node it reaches |
| `label` | any |  | a text on the edge |
| `tone` | any |  | a design-system tone for its colour |
| `weight` | number |  | how thick it is drawn |

```sql
WITH edges AS (SELECT a AS source, b AS target FROM t) SELECT * FROM edges
```

From a CTE named `vertices`, which may be left out. One row decorates one node.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | the node, as the edges name it |
| `label` | any |  | the name drawn instead of the id |
| `group` | any |  | nodes of one group share a colour |
| `shape` | any |  | the node's outline |
| `tone` | any |  | a design-system tone for its colour |
| `weight` | number |  | how large it is drawn |
| `opacity` | number |  | from 0, not drawn, to 1 |
| `selected` | flag |  | marks it |

```text
vertices AS (SELECT id, name AS label, team AS `group` FROM t)
```

## Graphview

Nodes and the edges between them, laid out by a simulation you can drag. Pane id: `graphview`.

From a CTE named `edges`. One row is one edge.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `source` | any | yes | the node the edge leaves |
| `target` | any | yes | the node it reaches |
| `id` | any |  | tells edges between the same two nodes apart |
| `label` | any |  | a text on the edge |
| `tone` | any |  | a design-system tone for its colour |
| `weight` | number |  | how thick it is drawn |
| `opacity` | number |  | from 0, not drawn, to 1 |
| `length` | number |  | the length it tends to |
| `strength` | number |  | how hard it pulls; 0 draws it and does not pull |
| `pick` | flag |  | whether the pointer finds it |
| `selected` | flag |  | marks it |

```sql
WITH edges AS (SELECT a AS source, b AS target FROM t) SELECT * FROM edges
```

From a CTE named `vertices`, which may be left out. One row decorates one node.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | the node, as the edges name it |
| `label` | any |  | the name drawn instead of the id |
| `group` | any |  | nodes of one group share a colour |
| `groups` | list of texts |  | the groups it lies in, drawn as areas |
| `shape` | any |  | the node's outline |
| `tone` | any |  | a design-system tone for its colour |
| `weight` | number |  | how large it is drawn |
| `radius` | number |  | its radius, in place of the weight |
| `opacity` | number |  | from 0, not drawn, to 1 |
| `donut` | list of numbers |  | a ring of slices around it |
| `donut_total` | number |  | what the whole ring stands for |
| `donut_tones` | list of texts |  | a tone per slice |
| `pick` | flag |  | whether the pointer finds it |
| `selected` | flag |  | marks it |
| `fit` | flag |  | the view is fitted to such nodes |
| `label_always` | flag |  | keeps its label at every zoom |
| `center` | flag |  | the centre of a radial layout |
| `pin_x` | number |  | holds it at this place across |
| `pin_y` | number |  | holds it at this place down |
| `lat` | number |  | degrees north, for a graph on a map |
| `lon` | number |  | degrees east, for a graph on a map |
| `start_x` | number |  | where the simulation starts it, across |
| `start_y` | number |  | where the simulation starts it, down |
| `pull_x` | number |  | the place it is drawn towards, across |
| `pull_y` | number |  | the place it is drawn towards, down |
| `pull_strength` | number |  | how hard, both ways |
| `pull_strength_x` | number |  | how hard, across |
| `pull_strength_y` | number |  | how hard, down |

```text
vertices AS (SELECT id, name AS label, team AS `group` FROM t)
```

From a CTE named `graph_opts`, which may be left out. Its one row holds the settings of the drawing.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `layout` | any |  | force, force_gravity, hierarchical, radial or random |
| `orientation` | any |  | top_down or left_right, for the hierarchical layout |
| `row_dist` | number |  | the distance between its layers |
| `col_dist` | number |  | the distance within a layer |
| `ring_dist` | number |  | the distance between the rings of the radial layout |
| `force_model` | any |  | fr or neighbour_embedding |
| `k_scale` | number |  | how far apart the forces keep the nodes |
| `gravity` | number |  | the pull towards the middle |
| `exaggeration` | number |  | how tightly neighbour_embedding gathers clusters |
| `hide_edges` | flag |  | draws the nodes alone |
| `undirected` | flag |  | draws the edges without arrows |
| `pin_on_drag` | flag |  | keeps a node where it was dropped |
| `size_by` | any |  | the column or metric the nodes are sized by |
| `tone_by` | any |  | the one they are coloured by |
| `opacity_by` | any |  | the one they are faded by |
| `aura_by` | any |  | the one the areas are drawn from |
| `distance_from` | any |  | selection or hover: where distances are measured from |

```text
graph_opts AS (SELECT 'hierarchical' AS layout, 'pagerank' AS size_by)
```

## Files

Paths, as a tree of directories to browse. Pane id: `files`.

One row is one file or directory. Every other column is shown beside it.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `path` | any | yes | the path, with / between its parts |
| `is_dir` | any |  | true for a directory; one with entries below it is known without |
| `size` | any |  | its size in bytes |
| `mtime` | any |  | when it was last changed |
| `is_symlink` | any |  | true for a symbolic link |
| `link_target` | any |  | what the link points to |

```sql
SELECT file AS path, bytes AS size FROM t
```

## Cards

Cards in a grid, each with a title, a picture or text, and its facts. Pane id: `cards`.

Read as **picture or text** when the result has `card_hero`. One row is one card. A column that is no slot becomes a fact on it.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `card_hero` | any | yes | the card's large content: an image, a recording, Markdown or text |
| `card_hero_gloss` | any |  | its media type, row by row, such as image/png; the text slots take one too |
| `card_title` | any |  | the card's title |
| `card_overline` | any |  | a small line above the title |
| `card_subtitle` | any |  | a second line under it |
| `card_body` | any |  | a paragraph |
| `card_tags` | any |  | a list of tags |
| `card_tone` | any |  | a design-system tone for its edge |
| `card_footer` | any |  | a small line at the bottom |

```sql
SELECT content AS card_hero, mime AS card_hero_gloss, name AS card_title FROM t
```

Read as **titles**. One row is one card. A column that is no slot becomes a fact on it.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `card_title` | any | yes | the card's title |
| `card_hero` | any |  | the card's large content: an image, a recording, Markdown or text |
| `card_overline` | any |  | a small line above the title |
| `card_subtitle` | any |  | a second line under it |
| `card_body` | any |  | a paragraph |
| `card_tags` | any |  | a list of tags |
| `card_tone` | any |  | a design-system tone for its edge |
| `card_footer` | any |  | a small line at the bottom |

```sql
SELECT name AS card_title, note AS card_body FROM t
```

## Chat

Messages between people, in the order they were sent. Pane id: `chat`.

One row is one message. A column with another name is shown inside it.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `ts` | date and time | yes | when it was sent |
| `sender` | any | yes | who sent it |
| `body` | any | yes | the text |
| `id` | any |  | the message, for replies and reactions to name |
| `reply_to` | any |  | the id of the message it answers |
| `system` | flag |  | true for a notice nobody sent |
| `deleted` | flag |  | true for a message taken back |
| `edited_at` | date and time |  | when it was changed |
| `status` | any |  | such as sent, delivered or read |
| `conversation` | any |  | the conversation it belongs to |

```sql
SELECT toDateTime64(sent_at, 3) AS ts, author AS sender, text AS body FROM t ORDER BY ts
```

From a CTE named `participants`, which may be left out. One row is one person.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `sender` | any | yes | the person, as the messages name them |
| `name` | any |  | the name shown |
| `color` | any |  | a design-system colour, such as accent.default |

```text
participants AS (SELECT login AS sender, full_name AS name FROM people)
```

From a CTE named `reactions`, which may be left out. One row is one reaction.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | the id of the message |
| `key` | any | yes | the reaction, such as an emoji |
| `sender` | any |  | who reacted |

```text
reactions AS (SELECT message_id AS id, emoji AS key FROM reactions_log)
```

## Bow-tie

One event, the threats that lead to it, its consequences, and the barriers between. Pane id: `bowtie`.

One row is one barrier on a path.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `top_event` | any | yes | the event in the middle, the same in every row |
| `side` | any | yes | prevention, before the event, or mitigation, after it |
| `path` | any | yes | the threat or the consequence |
| `barrier` | any |  | the barrier; needs step and status |
| `step` | whole number |  | its place on the path, 1 nearest the threat or the event |
| `status` | any |  | effective, degraded, failed or untested |
| `evidence` | any |  | what the status rests on, shown under the pointer |

```sql
SELECT 'Data breach' AS top_event, side, cause AS path, step, barrier, status FROM t
```

## Risk matrix

Risks by likelihood and impact, both as ranges. Pane id: `riskmatrix`.

One row is one risk.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `id` | any | yes | a short name, drawn in the matrix |
| `p_lo` | number or decimal | yes | the least likelihood in a year, above 0 |
| `p_hi` | number or decimal | yes | the greatest |
| `impact_lo` | number or decimal | yes | the least impact, above 0 |
| `impact_hi` | number or decimal | yes | the greatest |
| `name` | any |  | the risk in words |
| `inherent_p_lo` | number or decimal |  | the same before controls; all four or none |
| `inherent_p_hi` | number or decimal |  | the greatest likelihood before controls |
| `inherent_impact_lo` | number or decimal |  | the least impact before controls |
| `inherent_impact_hi` | number or decimal |  | the greatest impact before controls |
| `appetite` | number or decimal |  | the loss a year the risk may carry; one expected to lose more is marked |

```sql
SELECT ref AS id, title AS name, p_low AS p_lo, p_high AS p_hi, loss_low AS impact_lo, loss_high AS impact_hi FROM t
```

## Impact tolerance

How long each service would be down, against how long it may be. Pane id: `tolerance`.

One row is one service in one scenario.

| Column | Type | Needed | What it is |
| --- | --- | --- | --- |
| `service` | any | yes | the service |
| `tolerance_hours` or `tolerance` | number or decimal | yes | the longest it may be down, the same in all its rows; tolerance needs a unit, as tolerance@gloss/duration;unit=min |
| `scenario` | any | yes | what happened |
| `recovery_hours` or `recovery` | number or decimal | yes | how long it would be down; recovery needs a unit in the same way |

```sql
SELECT svc AS service, limit_h AS tolerance_hours, exercise AS scenario, down_h AS recovery_hours FROM t
```
