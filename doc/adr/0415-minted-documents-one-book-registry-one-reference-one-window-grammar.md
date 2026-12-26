---
type: adr
status: accepted
date: 2026-12-04
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0415: Minted documents — one book registry, one document reference and one window grammar for the families that mint a launcher entry from a document

## Context

Five families turn a committed markdown document into a launcher entry:

- the SQL applet ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md)),
- the chatlet ([ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)),
- the workstatelet ([ADR-0369](./0369-workstatelets-a-desktops-windows-and-layout-as-a-markdown-document.md)),
- the dashboardlet ([ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md), whose minter lives in an adopter), and
- the notebooklet ([ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md) §SD6).

Each family narrows a base tool to one reviewed document, and each was built by
copying the previous one. Learning one family did not predict the next, and
shipping a document required learning each family's wiring. A reading of all
five families on 2026-12-04 found ten divergences:

- **Registering a book** lived in each family's own package, four times in
  boxer and a fifth time in the adopter. Shipping a notebook forced a package
  to import the notebook app and its dependencies. The adopter's dashboard
  family kept a separate registry to avoid linking the runtime.
- **Minting** took four calls in the carousel's `Run`, one in the tab host, and
  one in the adopter's `main`. Because `--list` ran before `Run`, it showed the
  adopter's family and none of boxer's.
- **Slug rules** repeated one regex three times and used a looser rule in the
  fourth family; one family derived slugs from the path in the book, while the
  others used the file name.
- **Lookup by slug** reparsed every book of the family on each call in two
  families.
- **Provenance** was a book id with two reserved values in one family, an
  origin enum in another, and a label string in a third. Only one family showed
  it in its window.
- **Hand-over to the base tool** passed only the markdown text. That worked for
  an applet, but a notebook has companion result files beside its text, and the
  hand-over dropped them.
- **Showing the definition** used a drawer in one family, a dock view in
  another, and was absent in a third.
- **Document stores** existed twice with identical rules
  ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md) Update "O4" and
  ADR-0369 §SD8), the second copied from the first.
- **Corpus gates** were exported for adopters in two families and built on
  unexported helpers in the other two.
- **Base-tool open/save doors** differed: one opened a file, one opened a store
  and samples, and one offered nothing.

## Decision

Shared book registration, minting, catalog lookup, document references, stores,
and window chrome live in the runtime and shared widgets. Each family keeps
what makes it distinct: its document format, manifest, and window behaviour.

### SD1 — Books are registered with the runtime, under a kind ✓

Package [`public/keelson/runtime/appbook`](../../public/keelson/runtime/appbook)
holds every book. `appbook.RegisterBook(kind, id, fsys, topics)` is the single
registration entry point. A book names its family by manifest kind
(`app.KindE`) so document packages import only `appbook` with no app
dependency, and unknown kinds fail to compile. The four per-family
`RegisterBook` functions are removed.

Registration rejects a plain-app kind, an empty id, a nil file system, empty
topics, an unregistered topic, or an id already held by that family. Missing
families are reported at mint time because Go package initialisation order does
not guarantee the family registers before its books.

### SD2 — A family is a minter ✓

Each family registers an `appbook.Family` pairing its kind with a `MinterI`.
One family mints one kind. The minter reads one `Document` and returns a
manifest and constructor, or `ErrNotADocument` for a book file that is not one
of its documents (such as a prose page or a markdown file with no record).

The registry standardises everything else across all families:

- document discovery: every `.md` file in the book, in path order;
- slugs: the file name without suffix, checked against one shared rule,
  `appbook.SlugPattern`;
- companion files: `Document.Files` points to the document's directory in the
  book, and `Document.Root` points to the book root;
- default topics: the book's topics apply when a document names none;
- manifest validation before registration, so one broken document cannot block
  host startup ([ADR-0396](./0396-the-app-contract-a-host-promises.md));
- duplicate slug rejection within a family, naming both books;
- best-effort minting: a failing document mints nothing while its siblings
  still mint. `Check` runs the same validation without registering, backing the
  shared corpus gate (`appbooktest.Corpus`).

A minter that tracks per-book state (such as the chatlet's prompt book)
implements `BookObserverI` and receives each book once before its documents
mint. A family can add stricter checks (such as rejecting nested subdirectories
or unknown frontmatter) by returning an error.

`app.KindE` remains a closed enum. ADR-0378 deferred an open registry of kinds
until a second adopter needs one, and this design needs no open registry.

### SD3 — One mint, before anything reads the app registry ✓

`appbook.MintDefault(logger)` mints every book of every registered family into
`app.DefaultRegistry` (ordered by kind and book id) once per process. A second
call returns the first result. Every shell invokes it before resolving aliases
or listing the registry, including `--list`. The four per-family
`MintManifests` functions are removed. An adopter's family joins the same mint
call once it registers with `appbook`.

### SD4 — A catalog of what was minted ✓

The registry records every minted document: app id, kind, origin (`book` or
`stored`), book id, path, and slug. Document stores record their entries there
too. The catalog answers `Lookup(appId)` and `Find(kind, slug)` without
reparsing books and feeds any table over all families.

`Locate(kind, slug)` resolves a committed document by file name without parsing
or requiring a prior mint. Per-family `Find` helpers wrap `Locate`, so a host
embedding a document inside its own pane does not depend on minting.

### SD5 — A document reference ✓

`appbook.Ref` identifies a committed document by kind, book, and path.
`appbook.Resolve(ref)` returns its text and companion files. A launch config
handing a document from a minted window to its base tool includes `Ref` beside
the text. The base tool reads the document and its companions from `appbook`,
preserving stored results during a notebook hand-over. This avoids import
cycles because `appbook` lives in the runtime below the base tools.

References matter when a document has companion files (notebooks). An applet
consists solely of its text, so its hand-over to `play` stays text-based. If a
reference no longer resolves, the base tool falls back to the accompanying text
and posts a problem; if no text is present, nothing opens.

### SD6 — The window of a minted document ✓

Every family whose document opens a window follows one header grammar drawn by
[`public/thestack/imzero2/egui2/widgets/docheader`](../../public/thestack/imzero2/egui2/widgets/docheader):

| Element | Rule |
| --- | --- |
| Definition | One toggle, placed first. Displays the document read-only: provenance, body, and frontmatter. |
| Open in *base tool* | One command, placed second. Passes the reference (§SD5), or the text when text is the whole document. Displays *Opening…* while in flight. Omitted when the base tool holds no documents or the host provides no way to open another window. |
| Provenance | The book and path, or `stored`, shown as a small label after the two controls and repeated at the head of the Definition view. |
| Problems | The window's problem board chip ([ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md)) in the window's status row. |
| Omitted | Open, save, and any command that mutates the document text. |

The header draws into an existing row so family-specific controls precede it
(for example, an applet's Run and Live, a notebook's Run live and Show stored,
or a dashboard's time range and variables).

Where the definition appears depends on the window layout. A window with a dock
opens it as a dock view from its View menu; a window without a dock opens it in
a right-hand drawer. Both show the same content.

Two families follow the same grammar with reduced controls. A workstatelet has
no window and therefore no header. The chat window holds conversations instead
of documents, so a chatlet omits the *Open in base tool* command; because the
conversation owns its first row, provenance appears at the head of the
Definition view.

### SD7 — The doors of a base tool ✓

A base tool that reads documents offers the same three sources in the same
terminology through
[`public/thestack/imzero2/egui2/widgets/docdoors`](../../public/thestack/imzero2/egui2/widgets/docdoors):

- *Committed*: documents shipped in the build;
- *Stored*: documents held in the family's store;
- *File*: a file granted through the file broker.

Each list shows titles alongside provenance. Saving offers the matching two
destinations: the store or a file.

Tools can present these sources in two layouts using `docdoors`:

- **Menu items (`docdoors.RenderMenu`)** inside a window menu bar
  ([ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)): **Open file…** opens the broker dialog immediately, and **Open
  committed** expands a submenu of committed documents. **Open from the
  store…** opens the store list in the window because it is fetched off-frame
  and can be long. Items stay in place in every state; unavailable items are
  disabled with an explanatory tooltip. The notebook window uses
  `docdoors.RenderMenu` (as of 2026-12-13); its earlier panel hid the file
  dialog three clicks deep behind a store list that most builds leave empty.
- **Tabbed panel (`docdoors.Render`)**: a panel switching between Committed and
  Stored lists with a **File…** button. `play` uses this panel: after adopting
  a menu bar with `Query` and `View` menus
  ([ADR-0436](./0436-panes-declare-the-format-they-draw.md)), its **Open…**
  item lives under `Query > Open…` and opens the `docdoors.Render` panel.

| Base tool | Committed | Stored | File | Save / export |
| --- | --- | --- | --- | --- |
| notebook | notebooks from registered books | lading store markdown files | a lading dump, or standalone markdown text | **Store results…** ([ADR-0433](./0433-one-notebook-window.md)) to the store, **Export…** to a file; **Export as HTML…** ([ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md)) writes a standalone reading page |
| play | catalog applets, opened as the SQL buffer | applet store entries | a `.sql` file, or a notebook as the buffer of its records | **Save as applet…** to the store |

`play` imports no applet package. Instead, families that wrap editable text
implement `appbook.BaseTextI`, and stores register their read side via
`appbook.Registry.RegisterStored`. `Registry.BaseText` then reads both
committed and stored entries uniformly.

The notebook file door reads and writes a single file: a lading dump
([ADR-0198](./0198-fs-snapshot-store.md), update of 2026-12-04). Opening uses
`ladingdump.Open`, and **Export…** writes the open notebook plus all referenced
files via `ladingdump.WriteTree`. ADR-0371 refused folder grants on 2026-11-14
because the broker has none; a single dump file needs no folder grant. Reading
and writing a dump requires no external binary (ADR-0198, updates of
2026-12-11). Standalone markdown files also open, without stored results.

Neither the chat window nor workstatelets have base-tool doors: a chatlet is a
preset over a conversation with no editable document, and a workstatelet has no
base window.

### SD8 — One store service for the families that persist documents ✓

Shared store rules (slug validation, collision handling, persistence, indexing,
boot loading, and replacement on re-save) live in
[`public/keelson/runtime/docstore`](../../public/keelson/runtime/docstore),
generic over a family's parsed document type. Each family implements
`docstore.FamilyI` (parse, mint, replace) and supplies its persist keys and
storage identity.

The applet store backs the save subject, and the workstatelet store backs the
Window menu's save action. Both keep their existing persist keys and
identities, so stored documents stay readable across upgrades. Stores record
minted entries in `appbook.Registry.Record`, so stored windows display *stored*
as their provenance.

Notebooks remain in the lading store because they include companion files,
which plain persisted values do not hold.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| [`public/keelson/runtime/appbook`](../../public/keelson/runtime/appbook) (exported API) | added | none |
| `sqlapplet`, `chatlet`, `notebooklet`, `workstatelet`: `RegisterBook`, `MintManifests` | removed | every book registration in the tree; the carousel and the tab host |
| `chatlet.Find`, `notebooklet.Find` | reimplemented on `appbook.Locate` | none |
| `notebooklet.ParseDocSource`, `notebooklet.ErrNotANotebook` | replaced by `ParseDoc(appbook.Document)` and `appbook.ErrNotADocument` | none |
| notebooklet slug rule | narrowed to `appbook.SlugPattern` | any notebook file name containing uppercase letters or `_` |
| [`public/thestack/imzero2/egui2/widgets/docheader`](../../public/thestack/imzero2/egui2/widgets/docheader) (exported API) | added | the applet's top bar in `play`, the notebooklet window, the chat Definition view |
| `play.PlayApp.SetDefinitionProvenance`, `chat.Preset.Provenance` | added | `sqlapplet`, `chatlet` |
| Notebook window launch config | book field added beside path (§SD5) | notebooklet hand-over; membership vocabulary golden |
| [`public/keelson/runtime/docstore`](../../public/keelson/runtime/docstore) (exported API) | added (§SD8) | the applet store and workstatelet store |
| `appletstore.MinterI` | `Parse` returns the app id and `appbook.ErrNotADocument` instead of a bool flag | `sqlapplet.StoreMinter` |
| `appletstore.Start`, `workstatelet.StartStore`, `workstatelet.NewStore` | accept the catalog to record in; `NewStore` returns an error | the carousel, `hostboot` |
| `workstatelet.MemoryStorage` | moved to `docstore` | `hostboot` |
| `workstatelet.OriginE` | removed; replaced by `appbook.OriginE` | none |
| [`public/thestack/imzero2/egui2/widgets/docdoors`](../../public/thestack/imzero2/egui2/widgets/docdoors) (exported API) | added (§SD7) | the notebook window, `play` |
| `appbook.BaseTextI`, `appbook.StoredI`, `Registry.RegisterStored`, `EntryDocument`, `BaseText` | added (§SD7) | `sqlapplet` family, the carousel |
| `ladingdump.WriteTree`, `ladingpublish.MintMount` | added (§SD7) | the notebook window's **Export…** |
| `mdnotebook.Notebook.HoldsRecord` | added | `notebook`, `notebooklet` |
| Notebook window: operations `list_committed`, `open_committed`; file dialog capabilities | added | notebook help page |
| `play`: **Load .sql…** | renamed **Open…**, with file dialog under **File…** | `play` help page |

## Alternatives

- **A generic helper instantiated per family, keeping registration in each
  family.** Deduplicates code, but shipping a notebook would still link the
  notebook app and base tools still could not inspect their family's books.
  Rejected.
- **One runtime package knowing all five families.** Forces the runtime to
  import apps and blocks adopter-defined families from joining. Rejected.
- **Mint inside `RegisterBook` during `init`.** Rejected by the adopter for its
  own family for reasons that hold here: the registering package would need to
  import the minter, and init-time errors have no caller.
- **Keep families separate and document the differences.** The differences came
  from copy-paste drift; documenting them would only catalogue inconsistencies.
  Rejected.
- **Pass only a reference (no text) on hand-over.** Stored documents and
  agent-written documents have no committed reference. Keeping the text and
  adding `Ref` beside it covers both cases. Rejected.
- **Add a folder grant for the notebook file door.** Reopens an earlier refusal
  for a capability no other caller requires when a single lading dump file
  suffices. Rejected.

## Consequences

### Positive

- Any package ships a book of any family by importing only `appbook`.
- Every shell mints all families with one call, and `--list` shows every family.
- Base tools list and open committed and stored documents with consistent labels
  and widgets.
- Notebooks export and open as a single file preserving stored results.
- A new persistent family implements three methods on `docstore.FamilyI` to
  reuse the shared store.
- One corpus helper (`appbooktest.Corpus`) gates books of any family, including
  adopters.
- Every minted window displays the same header grammar.

### Negative

- Removing eight exported functions breaks adopters calling them directly. In
  this tree and the known adopter, only book registrations were affected.
- Registering a book under a kind with no linked minter is caught at mint time
  instead of compile time because document packages do not import minters. The
  mint reports each missing kind once.
- Notebook files containing `_` or uppercase letters in their file name no
  longer mint.
- `play`'s file open dialog is one click deeper under `Query > Open…` and
  **File…**.
- The notebook file door holds an opened dump in memory whole.

### Neutral

- Registering a chatlet book with `promptbook` moves from `RegisterBook` to
  mint time, when the chatlet family is known to be linked.
- The workstatelet catalog retains parsed documents for the window host; the
  `appbook` catalog records provenance.

## Migration — Tier 1

- **Breaks.** `sqlapplet.RegisterBook`, `chatlet.RegisterBook`,
  `notebooklet.RegisterBook`, `workstatelet.RegisterBook`, and the four
  `MintManifests` functions; signatures of `appletstore.Start`,
  `appletstore.MinterI.Parse`, `workstatelet.StartStore`, and
  `workstatelet.NewStore`; `workstatelet.MemoryStorage` and
  `workstatelet.OriginE`.
- **Path.** Replace registrations with `appbook.RegisterBook(app.Kind…, …)`
  using the remaining arguments. Replace shell mint calls with
  `appbook.MintDefault`. Adopter families register an `appbook.Family` and drop
  their private registry and mint call. Store startup callers pass
  `appbook.Default` (or nil to skip recording). Applet minters return the
  minted app id from `Parse` and wrap `appbook.ErrNotADocument` when no SQL
  fence is present.
- **Stored data.** Unchanged; both stores retain their persist keys and
  identities.
- **Regeneration.** Package-props table and `doc/SURFACE.md`.
- **Old API.** Removed in the same commit that introduces the replacement.

## Verification plan — Tier 1

- **Lane.** Default `go test`.
- **Registry and corpus.** Unit tests in `appbook` cover §SD1–§SD4. Each
  family's corpus test runs through `appbooktest.Corpus`. A carousel test
  verifies `--list` contains a minted entry for each linked family.
- **Windows and doors.** Each family's window scene verifies the `docheader`
  layout. Tests for `docdoors`, `notebook` (exporting a dump and reopening it
  with results in a second window), `play` (opening committed and stored
  applets into the buffer), and the notebook doors scene cover §SD7.
- **Stores.** `docstore` unit tests plus both store test suites verify §SD8.
- **Skipped where.** Dump tests that compare the Go reader against a live
  lading store skip when `clickhouse` is absent. Exporting a notebook and
  reopening the dump run without it.
- **Gap.** Calling `MintDefault` is verified only for shells inside this
  repository.

## Milestones

- **M1 — The registry.** ✓ `appbook`: books, families, minting, catalog, the
  four families migrated, shells updated, and the corpus helper (§SD1–§SD4).
- **M2 — The reference.** ✓ Lossless hand-over of a notebook with companions
  (§SD5).
- **M3 — The header.** ✓ Shared `docheader` widget on every minted window
  (§SD6).
- **M4 — The doors.** ✓ Shared `docdoors` sources in `notebook` and `play`,
  plus the notebook file door and export (§SD7).
- **M5 — The store.** ✓ Shared `docstore` behind both document stores (§SD8).

## Status

Accepted 2026-12-26. Sub-decisions `SD1`–`SD8` and
milestones `M1`–`M5` are implemented across
[`public/keelson/runtime/appbook`](../../public/keelson/runtime/appbook),
[`public/keelson/runtime/docstore`](../../public/keelson/runtime/docstore),
[`public/thestack/imzero2/egui2/widgets/docheader`](../../public/thestack/imzero2/egui2/widgets/docheader),
[`public/thestack/imzero2/egui2/widgets/docdoors`](../../public/thestack/imzero2/egui2/widgets/docdoors),
and all four built-in document families.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0132](./0132-sqlapplet-sql-defined-applets.md): SQL applets and the store added in Update "O4".
- [ADR-0135](./0135-app-launch-requests.md): launch requests used for document hand-over.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md), [ADR-0369](./0369-workstatelets-a-desktops-windows-and-layout-as-a-markdown-document.md), [ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md), [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md): the other four document families.
- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md): sealed notebooks and the folder grant refusal.
- [ADR-0396](./0396-the-app-contract-a-host-promises.md): host manifest validation contract.
- [ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md): window problem board chip.
- [ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md): host window menu bar.
- [ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md): HTML notebook export.
- [ADR-0433](./0433-one-notebook-window.md): unified notebook window (**Store results…**).
- [ADR-0436](./0436-panes-declare-the-format-they-draw.md): `play` menu bar (`Query > Open…`).
