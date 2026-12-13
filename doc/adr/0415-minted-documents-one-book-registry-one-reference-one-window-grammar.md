---
type: adr
status: proposed
date: 2026-12-04
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0415: Minted documents — one book registry, one document reference and one window grammar for the families that mint a launcher entry from a document

## Context

Five families turn a committed markdown document into a launcher entry: the
SQL applet ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md)), the chatlet
([ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)),
the workstatelet
([ADR-0369](./0369-workstatelets-a-desktops-windows-and-layout-as-a-markdown-document.md)),
the dashboardlet
([ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md),
whose minter is an adopter's) and the notebooklet
([ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md)
§SD6). Each is the same idea — a base tool narrowed to one reviewed
document — and each was built by copying the one before it. A person who
has learned one family cannot predict the next, and a package that wants to
ship a document has to learn each family's wiring. What differs
(2026-12-04, by reading the five):

- **Registering a book** is a function of the family's own package, four
  times over, and a fifth time in the adopter. A package that ships a
  notebook therefore imports the notebook app and everything it links. The
  adopter's dashboard family keeps its book package free of the runtime for
  exactly this reason, at the price of a registry of its own.
- **Minting** is four calls in the carousel's `Run`, one in the tab host
  and one in the adopter's `main`. `--list` answers before `Run`, so it
  shows the adopter's family and none of boxer's.
- **The slug** is one pattern defined three times and a looser rule in the
  fourth family; one family takes the path in the book, the others the file
  name.
- **Finding a document by slug** parses every book of the family on each
  call, in two families.
- **Where a document came from** is a book id with two reserved values in
  one family, an origin enum in a catalog in another, and a label string in
  a third. One family's window shows it.
- **The way back to the base tool** carries the text and nothing else. For
  an applet the text is the whole artefact. For a notebook it is not: the
  stored results are files beside the text, and the hand-over drops them.
- **The definition** is a drawer in one family, a view in another and
  absent in a third.
- **A store** exists twice with one rule set
  ([ADR-0132](./0132-sqlapplet-sql-defined-applets.md) Update "O4" and
  ADR-0369 §SD8), the second a copy of the first.
- **The corpus gate** is callable by an adopter in two families and built
  on unexported functions in the other two.
- **The base tools' doors** differ: one opens a file, one a store and its
  samples, one nothing.

## Decision

We will put what the families share below them, in the runtime, and state
the window grammar once. A family keeps what makes it a family: its
document format, its manifest and its window.

### SD1 — Books are registered with the runtime, under a kind

Package `appbook` under `public/keelson/runtime` holds every book.
`appbook.RegisterBook(kind, id, fsys, topics)` is the one registration.
The family is named by the manifest kind it mints (`app.KindE`), not
imported, so a package that ships documents imports the registry and no
app, and a misspelt family does not compile. The four `RegisterBook`
functions of the families are removed.

A book is refused at registration for the kind of a plain app, an empty
id, a nil file system, no topics, an unregistered topic, or an id its
family already holds. A book whose family no linked package provides is reported when
books are minted, not at registration: package initialisation order does
not promise the family is there first.

### SD2 — A family is a minter

A family registers `appbook.Family`: its kind and a `MinterI`. One family
mints one kind. The minter reads one `Document` and answers a manifest and a
constructor, or `ErrNotADocument` for a file of the book that is not one of
its documents (a prose page, a markdown file with no record).

Everything else is the registry's and so the same everywhere:

- which files are documents: every `.md` of the book, in path order;
- the slug: the file name without its suffix, under one rule,
  `appbook.SlugPattern`, the pattern three families already share;
- the companions: `Document.Files` is the document's directory in the book;
  `Document.Root` is the book's root for a family that addresses from it;
- the book's topics, for a document that names none;
- validation of the manifest before it reaches the app registry, so one
  document cannot stop a host from starting
  ([ADR-0396](./0396-the-app-contract-a-host-promises.md));
- the refusal of a slug a family already minted, naming both books;
- best-effort minting: a document that fails mints nothing and its siblings
  still mint. The corpus test is the gate, and `Check` is the same reading
  with nothing registered, which is what the corpus helper
  (`appbooktest.Corpus`) runs.

A minter that keeps something per book — the chatlet's prompt book — is
told of each book once, before its documents are minted
(`BookObserverI`).

A family may refuse more than the registry does — documents below the
book's root, frontmatter it does not know — and says so in its error.

`app.KindE` stays a closed enum. ADR-0378 deferred a registry of kinds
until a second adopter asks, and this decision does not need one.

### SD3 — One mint, before anything reads the app registry

`appbook.MintDefault(logger)` mints every book of every family into
`app.DefaultRegistry`, families by kind and books by id, and does so once
per process: a second call answers what the first did. Every shell calls
it before it resolves an alias or lists the registry, `--list` included.
The four `MintManifests` functions are removed. An adopter's family is
minted by the same call once it registers with `appbook`.

### SD4 — A catalog of what was minted

The registry records each minted document: its app id, kind, origin
(`book` or `stored`), book, path and slug. A store records its documents
there too. The catalog answers `Lookup(appId)` and `Find(kind, slug)`
without parsing a book, and it is what a table over all families reads.

`Locate(kind, slug)` answers a committed document by its file name, with
no parse and whether or not the books were minted. The per-family `Find`
functions are built on it, so a host that embeds a document in a pane of
its own does not depend on the mint.

### SD5 — A document reference

`appbook.Ref` names a committed document: kind, book and path.
`appbook.Resolve(ref)` answers its text and its companions. A launch
config that hands a document from a minted window to its base tool carries
the reference beside the text. A base tool given a reference reads the
document from the registry, companions included, so the hand-over of a
notebook keeps its stored results. A base tool can do this because the
registry is below it; it could not import the package that mints from it.

The reference is needed where a document has companions, which is the
notebook. An applet's document is its text, so its hand-over to the
playground stays the text. A reference that no longer resolves falls back
to the text beside it and says so as a problem; with no text, nothing
opens.

### SD6 — The window of a minted document

Every family whose document has a window follows one grammar, drawn by one
widget, `widgets/docheader`:

| Element | Rule |
| --- | --- |
| Definition | One toggle, first. It shows the document read-only: where it came from, its body, then its frontmatter. |
| Open in *base tool* | One command, second. It hands over the reference (§SD5), or the text where the text is the whole document. It reads *Opening…* while its request is out. Absent where the base tool keeps no documents, and where the host gives the window no way to open another. |
| Provenance | The book and the path, or `stored`, as a small label after the two, and again at the head of the definition. |
| Problems | The window's board as the chip ([ADR-0413](./0413-app-problems-a-window-publishes-its-current-problems-as-records-the-runtime-lists-and-one-widget-draws.md)), where the window's status is. |
| Not there | Open, save, and any operation that changes the text. |

The header is drawn into a row the window already has, so a family's own
controls stand before it: an applet's Run, then the header. What a family
adds stays its own: an applet's Run and Live, a notebook's Run live and
Show stored, a dashboard's time range and variables.

Where the definition is shown follows the window. A window with a dock
shows it as a view of the dock, opened from its View menu; a window without
one shows it in a drawer on the right. The content is the same in both.

Two families are cases of the grammar rather than exceptions to it. A
workstatelet has no window, so it has no header. The chat keeps
conversations, not documents, so a chatlet has no way back; its first row
is the conversation's, so the provenance stands at the head of its
Definition view and not in the row.

### SD7 — The doors of a base tool

A base tool that reads documents offers the same sources, in the same
words, drawn by one widget (`widgets/docdoors`): *Committed*, the
documents the build ships; *Stored*, the ones its store keeps; and a file,
a grant from the file broker. Each list names a document by its title with
where it comes from. The tool keeps work the same two ways: to its store,
or to a file.

Where the tool has a menu bar ([ADR-0416](./0416-a-windows-menu-bar-is-the-hosts-the-apps-menus-join-it-and-capture-and-pause-are-items-of-window.md)),
the doors are items of its document menu (`docdoors.RenderMenu`): **Open
file…** asks the broker at once, **Open committed** is a submenu of the
committed documents, and **Open from the store…** shows the store's list
in the window, which is read off the frame and can be long. The items are
the same in every state, and one that does not apply is greyed with the
reason in its hover. The notebook window draws them so (2026-12-13). Its
first form was the panel: there the file dialog was a third click away,
behind a list that most builds leave empty. A tool without a menu bar
draws the **Open…** panel, whose head switches between the two lists and
holds **File…**; play does.

| Base tool | Committed | Stored | A file | Kept by |
| --- | --- | --- | --- | --- |
| notebook | the notebooks of the registered books | the lading store's markdown files | a lading dump, or a text alone | **Collect…** to the store, **Export…** to a file; **Export as HTML…** ([ADR-0417](./0417-a-notebook-exported-as-one-html-file-prose-as-html-each-cell-as-the-svg-its-renderer-draws.md), proposed) writes a page to read, which is not opened again |
| play | the catalog's applets, each opened as its buffer | the applet store's | a `.sql` file, or a notebook as the buffer of its records | **Save as applet…** to the store |

Play imports no applet. The catalog names the entries, and a family that
wraps a text its base tool works on says what that text is
(`appbook.BaseTextI`); a store registers its read side with the catalog
(`appbook.Registry.RegisterStored`), so a stored entry is read back the
same way as a committed one (`Registry.BaseText`).

The file door of the notebook is one file, not a text with a folder
beside it: a lading dump ([ADR-0198](./0198-fs-snapshot-store.md), update
of 2026-12-04) read through `ladingdump.Open`, and written by **Export…**
through `ladingdump.WriteTree` from the open notebook and every file it
names. ADR-0371 refused a folder grant on 2026-11-14 because the broker
has none; one file needs none. Reading and writing a dump need no other
program (ADR-0198, updates of 2026-12-11). A text alone is still opened,
without its stored results.

A chat window is not a base tool in this sense: a chatlet is the chat
with a preset, and there is no document the chat window edits. A
workstatelet has no window of its own to open one in. Neither has doors.

### SD8 — One store service for the families that persist documents

The gate of a store — slug rule, collision rule, persistence, index, load
at boot, replace on a second save — is one package, `docstore`, generic
over a family's parsed document. A family fills its slot
(`docstore.FamilyI`: parse, mint, replace) and names what differs between
two stores: its persist keys and the identity it persists under. The
applet store is the gate behind its save subject; the workstatelet store
is the gate behind the Window menu's save. Their persisted keys and
identities are unchanged, so what is stored stays readable.

A store records what it mints in the catalog (`appbook.Registry.Record`),
so a stored document's window says *stored* where a committed one names
its book and path.

Notebooks stay in the lading store: their documents have companions, and
a persisted value has none.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `appbook` (exported API) | added | — |
| `sqlapplet`, `chatlet`, `notebooklet`, `workstatelet`: `RegisterBook`, `MintManifests` | removed | every book registration in the tree; the carousel and the tab host |
| `chatlet.Find`, `notebooklet.Find` | reimplemented on `appbook.Locate` | — |
| `notebooklet.ParseDocSource`, `notebooklet.ErrNotANotebook` | replaced by `ParseDoc(appbook.Document)` and `appbook.ErrNotADocument` | — |
| notebooklet slug rule | narrowed to `appbook.SlugPattern` | a notebook whose file name has an upper-case letter or `_` |
| `widgets/docheader` (exported API) | added | the applet's top bar in play, the notebooklet window, the chat's Definition view |
| `play.PlayApp.SetDefinitionProvenance`, `chat.Preset.Provenance` | added | `sqlapplet`, `chatlet` |
| Launch config of the notebook window | a book field added beside its path (§SD5) | the notebooklet's hand-over; the membership vocabulary's golden |
| `docstore` (exported API) | added (§SD8) | the applet store and the workstatelet store |
| `appletstore.MinterI` | `Parse` answers the app id and `appbook.ErrNotADocument` in place of a flag | `sqlapplet.StoreMinter` |
| `appletstore.Start`, `workstatelet.StartStore`, `workstatelet.NewStore` | take the catalog to record in; `NewStore` answers an error | the carousel, `hostboot` |
| `workstatelet.MemoryStorage` | moved to `docstore` | `hostboot` |
| `workstatelet.OriginE` | removed; the type is `appbook.OriginE` | — |
| `widgets/docdoors` (exported API) | added (§SD7) | the notebook window, play |
| `appbook.BaseTextI`, `appbook.StoredI`, `Registry.RegisterStored`, `EntryDocument`, `BaseText` | added (§SD7) | `sqlapplet`'s family, the carousel |
| `ladingdump.WriteTree`, `ladingpublish.MintMount` | added (§SD7) | the notebook window's **Export…** |
| `mdnotebook.Notebook.HoldsRecord` | added | `notebook`, `notebooklet` |
| notebook window: operations `list_committed`, `open_committed`; capabilities for the file dialogs | added | its help page |
| play: **Load .sql…** | renamed **Open…**, with the file dialog under its **File…** | its help page |

## Alternatives

- **A generic helper each family instantiates, registration left in the
  family.** It removes the copies and keeps the import: a package that
  ships a notebook would still link the notebook app, and a base tool
  still could not see its own family's books.
- **One package that knows all five families.** The runtime would import
  the apps. A family an adopter owns could not join.
- **Mint from `RegisterBook`, at initialisation.** Rejected by the adopter
  for its own family, for a reason that holds here: the registering
  package would have to reach the minter, and an init-time failure has no
  caller.
- **Keep the families apart and document the differences.** The
  differences are accidents of copying, not decisions; a how-to that lists
  them would be a list of things to fix.
- **A reference only, no text, in a hand-over.** A stored document and one
  an agent wrote have no reference; the text stays, and the reference is
  the addition.
- **A folder grant for the notebook's file door.** It reopens a refusal for
  a capability no other caller needs, when one file does the work.

## Consequences

### Positive

- A package ships a book of any family by importing the registry.
- A shell mints with one call, and `--list` shows every family.
- A base tool lists and opens its family's committed and stored
  documents, and the two base tools in the tree do it in the same words.
- A notebook travels as one file with the results it stores.
- A new family that persists documents fills three methods, not a store.
- One corpus helper gates a book of any family, an adopter's included.
- A person reads the same header on every minted window.

### Negative

- Removing eight exported functions breaks an adopter that calls them. In
  the tree, and in the one adopter known, only book registrations do.
- A book registered under a kind no linked package mints is found when
  books are minted and not by the compiler: the registering package does
  not import the minter. The mint reports it once per kind.
- A notebook file named with `_` or an upper-case letter no longer mints.
- Play's **Load .sql…** is one click further away, under **Open…**.
- The notebook's file door holds an opened dump in memory whole.

### Neutral

- `promptbook` registration of a chatlet book moves from registration to
  the mint, the first moment the chatlet family is known to be linked.
- The workstatelet catalog keeps the parsed documents the window host
  opens; the registry's catalog records where each came from.

## Migration — Tier 1

- **Breaks.** `sqlapplet.RegisterBook`, `chatlet.RegisterBook`,
  `notebooklet.RegisterBook`, `workstatelet.RegisterBook` and the four
  `MintManifests`; the signatures of `appletstore.Start`,
  `appletstore.MinterI.Parse`, `workstatelet.StartStore` and
  `workstatelet.NewStore`; `workstatelet.MemoryStorage` and
  `workstatelet.OriginE`.
- **Path.** A registration becomes `appbook.RegisterBook(app.Kind…, …)`
  with the same remaining arguments. A shell replaces its mint calls with
  `appbook.MintDefault`. An adopter's family registers an
  `appbook.Family` and drops its own registry and mint call. A caller of
  a store's start passes `appbook.Default`, or nil to record nowhere; an
  applet minter's `Parse` answers the app id it mints under and wraps
  `appbook.ErrNotADocument` for a document with no sql fence.
- **Stored data.** None moves: both stores keep their persist keys and
  identities.
- **Regeneration.** The package-props table and `doc/SURFACE.md`.
- **Old shape.** Removed outright, in the commit that adds the new one.

## Verification plan — Tier 1

- **Lane.** Default `go test`.
- **What would fail.** The registry's tests, for the rules of §SD1–§SD4.
  Each family's corpus test, now through `appbooktest.Corpus`, for a
  committed document that does not mint. A test in the carousel that
  `--list` holds a minted document of each linked family. The scene of
  each family's window, for the header. The store gate's own tests, for
  the rules of §SD8, and both stores' tests over it. For §SD7: the door
  widget's tests; the notebook window's, which export a notebook to a
  file and open it in a second window with its results; play's, which
  open a committed and a stored applet as the buffer; and the scene of
  the notebook's doors.
- **Skipped where.** The dump tests that involve a store skip on a
  machine without the `clickhouse` binary, among them the one that holds
  the Go reader of a dump to what a store reads from the same file.
  Exporting a notebook and opening the file are tested without it.
- **Gap.** That every shell calls `MintDefault` is checked only for the
  shells in the tree.

## Milestones

- **M1 — The registry.** ✓ `appbook`: books, families, the mint, the
  catalog; the four families on it; the shells; the corpus helper
  (§SD1–§SD4).
- **M2 — The reference.** ✓ The lossless hand-over of a notebook (§SD5).
- **M3 — The header.** ✓ The header widget on every minted window (§SD6).
- **M4 — The doors.** ✓ The sources a document is opened from in the
  notebook window and in play, and the notebook's file door and export
  (§SD7).
- **M5 — The store.** ✓ One gate behind both stores (§SD8).

## Status

Proposed — awaiting review by the code owner.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0132](./0132-sqlapplet-sql-defined-applets.md) — SQL applets, and the
  store its Update "O4" adds.
- [ADR-0135](./0135-app-launch-requests.md) — launch requests, which a
  hand-over is.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md),
  [ADR-0369](./0369-workstatelets-a-desktops-windows-and-layout-as-a-markdown-document.md),
  [ADR-0378](./0378-dashboardlets-a-kind-for-a-dashboard-minted-from-a-committed-document.md),
  [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md)
  — the other four families.
- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
  — sealed notebooks, and the folder grant it refused.
