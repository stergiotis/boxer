---
type: how-to
audience: developer or agent writing a report that holds its own data
status: draft
# reviewed-by: "@<handle>"   # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD  # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# How to write, collect and read a sealed notebook

The task-oriented walk: write a report as one markdown file, compute its
data once, and hand on a file and a folder that read the same wherever they
are opened. Why it is shaped this way is
[ADR-0371](../adr/0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md).

One fact carries the page. **A record computes on the server and is stored;
a cell only picks columns of what is stored and names them.** Everything a
reader sees is drawn from the stored results, with no server, so a filter,
an order or an aggregate belongs in a record.

## Start from a sample

[`mdnotebook/samples`](../../public/semistructured/markdown/mdnotebook/samples)
holds notebooks with their blobs: `minimal.md`, of two records; `report.md`, a
report that leads with its figures and ends with how they were computed;
`renderers.md`, one cell per renderer over the smallest record that satisfies
it; `decisions.md`, over a table of facts; and `wind.md`, over a 48-hour NOAA
GFS 10 m wind forecast. The records of the first three make their own rows, so
a copy collects against any ClickHouse. The widget gallery's **notebook
samples** demo draws them.

## 1. Write the text

A notebook is markdown. Three spellings are its own, each starting in
column 0; everything else is prose and is drawn as markdown draws it.

````markdown
# Ingest lag, week 45

The 99th percentile was [?](val:stats.p99_ms "gloss/duration;unit=ms").

```sql
SELECT quantile(0.99)(lag_ms) AS p99_ms FROM ingest_lag
```

^stats

```sql
SELECT toStartOfHour(ts) AS t, region, quantile(0.99)(lag_ms) AS p99
FROM ingest_lag GROUP BY t, region ORDER BY t
```

^p99-by-hour

```sql table
SELECT t AS hour, region, p99 AS "p99@gloss/duration;unit=ms" FROM p99_by_hour
```

```sql chart
SELECT t AS x, region AS series, p99 FROM p99_by_hour
```
````

- **A record** is a `sql` fence followed by a block id on a line of its own.
  It may be any single `SELECT`. Later cells read it under its id, with `-`
  written `_`; a later record may read it too.
- **A presentation cell** is a `sql` fence with a renderer as its second
  word. Its list holds `*` and bare columns, a column optionally under an
  alias, from one record, with an optional `LIMIT`.
- **A figure** is a link whose target is `val:<record>.<column>`, in a
  record of one row. The link's title names the gloss the value is shown
  through. Write any label; collection replaces it.

A recording is the image form alone on a line, naming a `.wav` beside the
notebook; the notebook window plays it. An image is ordinary markdown, read from its file beside the
notebook. A picture or a recording whose file is named by its content hash,
as a record's blob is, is checked against that name; one that cannot be read
is listed as a problem, and the notebook is not sealed.

## 2. Choose a renderer

`table` is always there. Every other name is a result panel of play, under
its panel id — `chart`, `series`, `dist`, `graphview`, `sankey`, `treemap`
and the rest. A panel reads columns by name, which is what the alias is for:
the chart above reads `x`, `series` and every number left. What each one
reads is listed in play's help,
[Notebook renderers](../../apps/play/help/reference-notebook-renderers.md),
and a panel that does not read a result says why in the cell.

A panel that reads more than one relation takes the others from the cell's
`WITH` list, each member named for the channel it fills. A member with no
`FROM` is a row of settings:

```sql
WITH edges      AS (SELECT source, target FROM calls),
     graph_opts AS (SELECT 'hierarchical' AS layout)
SELECT * FROM edges
```

## 3. Try the records in play

```sh
./boxer.sh markdown notebook buffer report.md
```

prints the records as one statement, each a `WITH` query in document order.
Paste it into a play window to work on the statements against live data, or
pick the notebook with **File…** under play's **Query ▸ Open…**, which reads it the same way;
an agent hands play the text with the operation `set_notebook`.

The way back is play's **Query ▸ Copy as notebook** (the operation `get_notebook`
for an agent): each `WITH` query of the buffer as a record cell, its own
`SELECT` as the record `main`, and one table cell over it. Paste the cells
over the notebook's records, or into a new file to start a notebook from a
buffer. A buffer with parameters or a `WITH` expression is refused: a
notebook holds neither.

A record is sent as a play window sends it: play's macros are expanded and
its short column names resolved against the server's tables, at collection
and in a live run alike. A statement that uses one is not ClickHouse SQL
on its own;

```sh
./boxer.sh markdown notebook buffer --sent report.md
```

prints the records as collection sends them, for a reader who runs one
without the tool. What play adds around a statement stays play's: a record
has no parameters and reads no `keelson('…')` or `session('…')` table.

## 4. Collect

```sh
./boxer.sh markdown notebook collect report.md
```

runs each record once on the server the `CLICKHOUSE_*` variables name,
writes each result into `report.blobs/` under the hash of its bytes, lists
the blobs in the notebook's frontmatter and rewrites every figure's label to
its stored value. Beside a record's blob the frontmatter keeps `of`, the
hash of the statement as written, which is what makes a record stale when
its text changes, `at`, the time its result was computed, and `sent`, the hash of the statement as it was sent,
where the two differ. It also writes `notebook: 1` at the top of the
frontmatter: the format the text is in. A notebook without the key reads as
format 1, and a build refuses a notebook in a format newer than it reads
rather than misreading it. The notebook is then **sealed**: the file and the folder
are the whole report. A notebook in the lading store is collected in the
notebook window instead, which publishes a new snapshot; its help says
how. Collecting again after an edit replaces what changed, and once the
notebook is written removes every blob in `report.blobs/` that the
frontmatter no longer lists; other files there, such as recordings, are
left. The entry of a record taken out of the text goes too, and its blob
with it. An entry without `of`, a relation stored by other means, stays.

## 5. Check

```sh
./boxer.sh markdown notebook check report.md
```

connects to nothing. It reads the blobs, the recordings and the images, compares each blob with
its name, each figure with its value and each record's statement with the
one its blob was computed from, and answers every presentation cell. It exits non-zero when
the notebook is not sealed or a cell has no answer, which makes it the test
an agent runs on a notebook it wrote.

A record edited since collection is **stale**, and so is every record that
reads it: what is stored is still shown, and marked. Editing prose or a
presentation cell makes nothing stale.

## 6. Read

mdedit draws a notebook in its **Read** mode when the document was loaded
from a snapshot, the place its blobs are found beside it
([lading snapshot store](./lading-snapshot-store.md)); the other modes show
the text. The widget gallery's notebook demo draws a fixture, and
`widgets/notebookview` is the widget for any other host.

## 7. Read it live

A notebook can also be read over the data as it stands, without storing
anything ([ADR-0380](../adr/0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md)). **Run** above the notebook computes its records on the server the
`CLICKHOUSE_*` variables name — the statements collection sends, read-only —
and shows the notebook over the results. **Run this** beside a query computes
that query with what it reads and what reads it, and leaves the other results
with their times ([ADR-0433](../adr/0433-one-notebook-window.md) §SD5). Each
query says how many rows it has and when they were computed; a result whose
query has changed since is dimmed.

- A record runs when it only reads. One that reaches outside the server,
  changes it or does not parse is not sent, and says so; what reads it is
  not computed, and the others run.
- A record's result is bounded (`notebook.LiveMaxRows`, `LiveMaxBytes`).
  A record over the bound fails; it is not cut short.
- A record that fails keeps the result that was on screen and says why; the
  others show their new results.
- The records are separate requests, so two cells over a table that is
  being written to can disagree.

The same reading is available outside the notebook window:

- **A notebooklet.** A notebook in a book registered with
  `appbook.RegisterBook(app.KindNotebooklet, …)` is listed in the launcher and runs live when
  it opens. A test requires every notebook of a registered book to
  classify read.
- **An embedded pane.** A host draws one in its own frame with
  `notebook.NewEmbedded(text, cfg)`, or `notebooklet.Embed(slug, cfg)` for
  a registered notebook, calls the pane's `Mount`, `Frame` and `Unmount`
  from its own, and declares `notebook.EmbedCaps()`. Its runs are
  attributed to `<host>#<key>`. The embedded notebook demo
  (`apps/notebookdemo`) is this, end to end.

A host that already holds the relations needs neither: it binds them, as
the next section shows.

## 8. Hand it to a reader without the tool

The notebook window's **Export as HTML…** writes the stored reading as one
HTML file ([ADR-0417](../adr/0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md)): prose, each drawn cell as a picture, tables as tables, with the
images, recordings and fonts inside. Each query stands folded where the
notebook has it, with its row count and the time it was computed, and every
figure, picture and table links to its own. To give a page to someone who
should not see what tables there are, switch off **With the queries** in the
Page view, or pass `--noQueries`. The same page is written with nobody
watching by the host binary, which draws on the GPU-less client
(`rust/imzero2/build_rust_headless_mesh.sh`):

```sh
imzero2 notebookhtml --out report.html report.md
```

The command reads the results beside the text, so it takes a notebook in
its directory, not a snapshot. The page is in the theme of the process
that wrote it, and it is not a notebook: keep the text and its blobs.

## A notebook a programme writes over what it holds

A host that already holds the relations a report shows — the row a person
selected, and what hangs off it — need not store them to read them back.
It writes the text for the thing at hand, with a section for each relation
there is, and hands the relations over by name. The notebook is then
*bound*: not sealed, with no pin, and nothing on disk.

```go
var w mdnotebook.Writer
w.Markdown("# " + mdnotebook.Figure("thing", "name", ""))
w.Cell(notebookview.RendererKV, "SELECT kind, lag AS "+
    mdnotebook.Alias("lag", "gloss/duration;unit=ms")+" FROM thing")
if places != nil {
    w.Heading(2, "Where")
    w.Cell(notebookcells.RendererPoints, "SELECT latitude AS lat, longitude AS lon, name AS label FROM places")
}
nb, err := mdnotebook.Read(w.Bytes())
inst.view.Set(notebookview.PrepareFrom(nb, notebookview.Source{Records: records, Glosses: catalog}))
```

- **Data goes in the relations, not in the text.** `Writer.Paragraph` and
  `Escape` draw a value as written, and a figure (`Figure`) reads it from
  its record, so the text depends on which sections there are and the view
  keeps the cells that did not change from one thing to the next.
- **A record is whatever the host hands over under its name**: a slice of a
  result is enough, and the view holds its own reference.
- **`notebookview.Options.Plain`** draws the content alone, for a notebook
  that is part of another surface.
- **A cell's height** is its own when its statement says so:
  `WITH cell_opts AS (SELECT 160 AS height) SELECT …`. A `table` cell's
  `cell_opts` may also name columns to tint by value: `'wind,blind' AS heat`,
  with `heat_min` and `heat_max` to fix the scale. `caption` is a line under
  the result, of any cell.
- **A renderer's controls** are left out unless `Options.Controls` asks for
  them for that cell, which a host does while a person is changing it.
- **Three renderers are made for this**: `kv`, the view's own, draws a row
  as labelled values and a `gloss/url` column as a link the host may claim;
  `marks` and `points` are package `widgets/notebookcells`, which the host
  links with a blank import.
- **To keep one**, `mdnotebook.Seal` stores what was bound: it returns the
  text with its frontmatter and the blobs to write beside it.

The gallery's "notebook written by a programme" demo is this, end to end.

## A notebook written in the window

The notebook window writes as well as reads
([ADR-0433](../adr/0433-one-notebook-window.md)). The window calls a record a
query, and collection storing the results. A person edits a cell where it
stands. An agent in the chat changes cells through the window's operations,
and each of its changes is marked on the cell until the person keeps or reverts
it. Its help has a page for each: the overview, and *Writing a notebook*, the
same rules as steps 1 and 2 above, which is what an agent is taught.

- **Nothing is stored by a run.** **Store results…** in the **Notebook** menu
  publishes the results on screen as a new snapshot, without running anything
  again. It waits while a query has no current result. The frontmatter then
  keeps, beside each blob, `at`: the time that result was computed.
- **The menu also exports** the notebook with its results, as one file that
  any notebook window opens or as one HTML page.
- **What a closed window keeps** is the text and changes of every edited
  notebook it had, not the results. **Open edited** in the next window lists
  them.
- **A value the queries share** is set in one place: a query of constants, such
  as `SELECT 'emea' AS region`, is shown as a field, and the others read it with
  `(SELECT region FROM settings)`.

## What a cell refuses, and where it belongs

| In a presentation cell | Instead |
| --- | --- |
| `WHERE`, `ORDER BY`, `GROUP BY`, `JOIN` | a record of its own |
| an expression or a cast, `p99 * 2`, `toString(p99)` | compute it in the record |
| a column another item's alias names, `SELECT a AS b, b` | name each column once: ClickHouse reads `b` as the alias |
| a server table, `system.tables` | a record that reads it |

## Things to know

- A time column must be a `DateTime64` in the record. ClickHouse writes a
  plain `DateTime` to Arrow as an unsigned integer, and a panel then sees a
  number.
- What a reader sets on a panel's own controls — a chart switched to bars —
  lasts as long as the view. It is not written into the notebook.
- A record is recomputed from its statement and the records before it, so a
  record read by three later ones is computed four times at collection.
