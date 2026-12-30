---
type: adr
status: accepted
date: 2026-12-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0432: SQL completion opens at the caret, matches loosely and ranks

## Context

[ADR-0190](./0190-sqleditor-exact-completion-context.md) built completion in
the SQL editor as a docked table beside the editor. That pane shows the domain
at the caret and computes a case-sensitive match state (*none*, *prefix*, or
*exact*). A click inserts the remaining suffix of a candidate, and Tab is the
only captured key, inserting shell-style up to the longest common prefix.

The engine behind it is exact about *what* may stand at a position. What a
person encounters while typing is less direct:

- The answer appears in another part of the window. Reading it requires looking
  away from the caret, and choosing from it requires the pointer.
- The typed text must be a case-exact prefix. `todatetime` matches nothing,
  and neither does `tdt`.
- Tab stops at the common prefix of several candidates, so it rarely finishes
  a name.
- Keywords are not offered (ADR-0190 leaves them out of scope as A12). Inside a
  call whose signature the vocabulary does not declare (most of an endpoint's
  functions), the engine stays silent.

Familiar code editors follow a different workflow. A list opens at the caret
while typing, moves with the arrow keys, accepts with Enter or Tab, and closes
with Escape. Matching tolerates case differences and skipped letters while
highlighting matched letters. Accepting writes the whole name, and a single
line names the parameters of the enclosing call.

The toolkit already provides what this list needs. The editor's text field
reports where the caret is drawn (ADR-0130) and captures named keys while it
has focus (ADR-0147 §SD10). mdedit anchors popups at the caret the same way
(ADR-0334 §SD4).

## Decision

Completion gains a popup list at the caret, a signature hint, loose matching
with tiered ranking, full-token replacement on accept, and clause-aware
keywords. ADR-0190's engine, sources of truth, silent reasons, editor tint,
and docked pane remain. This amends ADR-0190 §SD8 (the match state), replaces
§SD10 (suffix insert and shell-style Tab), discharges A12 (keywords per
clause), and changes how calls without declared signatures behave.

### SD1 — A list at the caret; the pane stays as the reference ✓

`sqleditor.Completion` is a semi-retained widget (ADR-0267) beside the editor.
It draws two titleless windows positioned from the caret's reported geometry:
the list below the caret row (left-aligned with the token start) and the
signature hint above the row. Neither takes keyboard focus. The editor's text
field captures navigation and accept keys only on frames when the list needs
them, leaving arrows, Enter, and Tab with normal editing behaviour the rest of
the time.

The docked pane keeps its ADR-0190 §SD8 role as a full reference showing
provenance and documentation for every domain member, while no longer acting as
the primary completion control. Clicking a matching row in the pane applies the
same edit as the popup list.

No IDL or host change is required. The windows, key capture, and caret geometry
use existing bindings, and Go performs the buffer edit.

### SD2 — Matching is loose; ranking is by match quality, then nearness ✓

ADR-0190 §SD1 stands: every candidate comes from a source of truth. Loose
matching filters and ranks those candidates without adding new ones.

`sqlcomplete.MatchText` places a candidate in the first tier that holds:

1. The typed text equals the name.
2. It equals the name ignoring ASCII case.
3. It is a prefix of the name.
4. It is a prefix ignoring ASCII case.
5. Each typed letter starts a word in the name or continues directly from the
   previous matched letter, in order (for example, `tdt` and `datetime` for
   `toDateTime`, or `lwc` for `LW_COMPONENT`). Word boundaries occur after a
   separator, at a capital after a lowercase letter or digit, at a capital
   opening a lowercase run inside capitals, and at a digit after a letter.
6. Its letters occur in the name in order, with the first letter at a word
   start.

Only ASCII case is folded. Non-ASCII names still match rune by rune so the
highlighted portions always cover whole letters.

Within a tier, nearer candidates rank first (`Item.Near`): statement-local
names (columns, aliases, and sources) come before the build's vocabulary, which
comes before general endpoint symbols. In the two loose tiers, shorter names
rank ahead of longer ones. Provider order breaks remaining ties and governs the
order after nearness when nothing is typed.

Tiers were chosen over a numeric score because each tier can be stated in one
sentence and pinned in
[`public/db/clickhouse/dsl/sqlcomplete/match_test.go`](../../public/db/clickhouse/dsl/sqlcomplete/match_test.go).
A numeric score requires weights that would need tuning against usage data no
one has recorded.

The editor's validation tint keeps its exactness semantics: `Result.Exact`
still requires a case-exact full-token match, and validation of literals away
from the caret is unchanged. `MatchPrefix` is renamed to `MatchPartial` because
matches are no longer limited to prefixes.

### SD3 — Accepting replaces the whole token ✓

`Result.Accept` returns a full replacement edit (byte range, replacement text,
and post-edit caret offset), replacing ADR-0190 §SD10's suffix insert. Because
the range covers the whole token under the caret, accepting writes the
candidate's canonical spelling regardless of typed case or skipped letters, and
a mid-token caret completes the token cleanly without splitting it.

Position-specific formatting rules live in
[`public/db/clickhouse/dsl/sqlcomplete/accept.go`](../../public/db/clickhouse/dsl/sqlcomplete/accept.go)
and are pinned by
[`public/db/clickhouse/dsl/sqlcomplete/engine_test.go`](../../public/db/clickhouse/dsl/sqlcomplete/engine_test.go):

- **String literals:** inside an unterminated string, accepting closes the
  quote and consumes the rest of the token; when a closing quote already
  follows, the caret steps past it.
- **Functions:** accepting appends `(` unless one already follows, stepping
  into an existing `(` directly.
- **Keywords:** accepting appends a trailing space unless punctuation or a line
  break follows, and skips later words of a multi-word keyword when they
  already appear ahead (such as `ord` before `BY`). Casing matches the
  statement's clause keywords (ignoring keyword-named identifiers like `date`
  or `if`), unless the person typed an uppercase letter.
- **Literal vocabularies and bare insertions:** arguments expecting a literal
  are quoted when no quote is open and replace an existing literal in place,
  while `FORMAT` and `SETTINGS` members stay bare words. When inserting without
  replacing text directly after a token (such as `a IS`), a leading space
  separates the candidate.

The edit uses the coordinates of the buffer passed to the engine.
`Editor.Replace` applies it to the bound view and restores caret and focus,
after which the embedder rebinds the editor so the rest of the frame sees one
consistent buffer and caret.

### SD4 — When the list opens, and which keys it takes ✓

The popup state machine lives in
[`public/thestack/imzero2/egui2/widgets/sqleditor/completion.go`](../../public/thestack/imzero2/egui2/widgets/sqleditor/completion.go)
and is tested against scripted keys in
[`completion_test.go`](../../public/thestack/imzero2/egui2/widgets/sqleditor/completion_test.go).

- **Opening:** The list opens automatically when typing inserts text at the
  caret (or right after an accept) and candidates exist. It opens when the
  token is non-empty, or at a closed-domain position (literal argument
  vocabulary, member after `.`, or mandatory keyword partner such as `GROUP`
  then `BY`). Caret movement, deletions, remote buffer edits, empty expression
  positions, and scrolled-off carets keep the list closed. Ctrl+Space opens it
  anywhere and keeps an empty list visible to display the engine's silent
  reason.
- **Closing:** Escape dismisses the list for the current token until it is
  erased; once closed, Escape reverts to the editor's normal unfocus
  behaviour. The signature hint displays only while the editor holds focus.
- **Selection and Tab:** Arrows and page keys move the selection, which resets
  to the top match whenever the typed text changes. Tab accepts whenever the
  list is open.
- **Enter:** Enter accepts when the person requested the list, moved within it,
  or typed a partial candidate that cannot be their own name. Enter remains a
  line break when nothing is typed or when the token already equals the
  candidate (such as `FROM` in either case). Enter also stays a line break when
  `Result.OwnName` signals the person may be introducing an alias or an unknown
  column (`FROM orders o` keeps `o` intact as an alias; Tab remains available
  there).
- **Chords and frame timing:** Captured Enter chords (such as play's Ctrl+Enter
  for Run) pass back to the embedder. Because captured keys arrive one frame
  after the press, they evaluate against the arriving frame's buffer. Enter is
  re-checked on arrival and returned as a line break if the preceding keystroke
  completed the token or closed the list; a stale Tab is dropped. Pointer
  clicks in the popup or docked pane apply only while the buffer still matches
  the frame that drew the row.

### SD5 — Keywords per clause, pinned by the grammar ✓

A token-level walk in
[`public/db/clickhouse/dsl/sqlcomplete/keywords.go`](../../public/db/clickhouse/dsl/sqlcomplete/keywords.go)
tracks the active SQL clause per parenthesis level so completion works on
incomplete, unparseable buffers. It classifies each caret position
(statement/subquery start, operand expected, post-operand, mandatory keyword
partner, or user-chosen name) and offers valid operators, clause continuations,
subsequent clauses in order, and operand openers.

Three guardrails keep offers accurate:

- **Identifier disambiguation:** The ClickHouse lexer tags hundreds of common
  column names (`id`, `date`, `type`, `events`) as keywords. The walk treats a
  word as a keyword only when it has an explicit clause rule and does not
  follow a dot; all other words are treated as names.
- **Lookahead and silent contexts:** Clauses already present after the caret,
  adjacent duplicate words, and positions immediately before an operator are
  suppressed. Inside string literals, after member dots, inside `CAST(… AS`,
  and in literal-argument slots, no keywords are offered. After `AS`, `SAMPLE`,
  `OFFSET`, and `=` in `SETTINGS`, the engine reports a user-supplied name or
  value; closed vocabularies are offered once. Inside `OVER (…)`, only
  `PARTITION BY` and `ORDER BY` are offered. The walk also computes
  `Result.OwnName` for bare aliases so §SD4's Enter rule avoids clobbering
  them.
- **Grammar verification:** Its claim as an ADR-0190 §SD1 source of truth is
  enforced by
  [`public/db/clickhouse/dsl/sqlcomplete/keywords_test.go`](../../public/db/clickhouse/dsl/sqlcomplete/keywords_test.go).
  For every covered position, the test splices each offered keyword with a
  filler into the statement and requires `grammar1` to parse the result. Any
  invalid offer fails the test before reaching a user, within the coverage of
  the test positions.

### SD6 — A call the vocabulary does not declare takes expressions ✓

ADR-0190 offered nothing inside a call with no declared signature. Because any
function argument accepts at least an expression, the engine answers undeclared
call arguments like bare expression positions, while declared parameters still
narrow the answer to their domain.

play's expression provider no longer blocks the whole answer while a table's
column listing is still pending. Without the listing, functions and vocabulary
still appear, preventing a missing endpoint table from shutting completion off
for the rest of the statement. `complete_sql` still reports the missing listing
in `not_ready`.

When an in-flight catalogue listing arrives after the last keystroke, play
refreshes open catalogue queries on each frame and keeps drawing until pending
lookups complete so new columns appear without another keypress.

### SD7 — The statement's own names ✓

Where an expression is expected, the statement's aliases and source names are
candidates; where a table is expected, its common table expressions are. They
come from the scope tier's parse (ADR-0190 §SD3), use `"this statement"` as
provenance, and rank nearest.

### SD8 — A signature hint for declared calls ✓

Inside a call the vocabulary declares, a line above the caret row shows the
call signature with the active parameter highlighted and names that parameter's
domain. Parameters come from `sqlvocab.Function.Params`. Functions known only
from the endpoint's listing have no declared parameters and show no hint.

## Consequences

- `sqlcomplete.Result` drops `Prefix` and `TabCompletion` and adds `Typed`,
  `Matches`, `Keywords`, `Eager`, `OwnName`, `Signature`, `Accept`, and
  `Written`. `sqleditor.PaneResult` reports an edit where it previously
  reported a suffix. Embedders of the pane follow (in this repository, play and
  the widget demo).
- `complete_sql` advances to version 2: its candidates are ranked matches, its
  match state changes from `prefix` to `partial`, and it reports keywords.
- The engine lexes the statement once more per answer for the keyword walk and
  ranks every candidate in the domain against the typed text. play queries once
  per buffer or caret change, not per frame. No trial measures the latency.
- Escape reaches the list as a captured key while the editor retains keyboard
  focus: a text field capturing Escape claims it from host focus handling
  (ADR-0433 §SD2). Once the list closes and stops capturing Escape, Escape
  releases focus as before.
- Loose matching makes the pane's highlighted matching rows wider than the
  earlier prefix-only set.
- A case-exact prefix ranks above a case-insensitive prefix regardless of
  nearness: `tod` selects the endpoint's `today` ahead of a local column
  `toDate`. This follows §SD2's tier order literally and is kept.
- Enter is more conservative than in editors where Enter always accepts: after
  an unaliased table or selected expression, Tab accepts a typed keyword.

### Deferred

- Mouse-wheel scrolling in the popup list, and flipping the list above the
  caret near the bottom of the window (the host clamps windows on screen, which
  can cover the caret row).
- Back-quoting identifiers that require quoting.
- Signature hints for endpoint functions sourced from `system.functions`.
- A documentation panel beside the popup list (the docked pane displays that
  text).
- Ctrl+Space on platforms where the OS intercepts the chord.
- Shift+Enter while the popup holds Enter (dropped).
- `WINDOW`, `QUALIFY`, and window frame clauses in the keyword walk.
- Measuring whether long sessions accumulate host window state as the popup
  anchor moves (each moved anchor creates a new host window, as with block
  editor overlays).
- Backtracking in word-start matching (the greedy walk can drop a name whose
  early letters also match later positions into the subsequence tier).

## Alternatives considered

- **Keeping the pane as the only UI and adding keys to it.** Requires no new
  widget and keeps existing driver assertions, but leaves suggestions away from
  the caret, which is the core complaint.
- **A popup built on the host side.** Could own focus and placement natively,
  but candidate generation, ranking, and edit computation live in Go either way
  and a host popup requires an IDL node and host rebuild.
- **A numeric fuzzy score.** Gives finer ordering among loose matches at the
  cost of opaque weights with no recorded dataset to tune them. Tiers can be
  revisited if real use exposes bad rankings.
- **Case-insensitive prefix only.** Fixes `todatetime` with minimal code, but
  forces users to type long camel-case ClickHouse names nearly in full.
- **Keywords from `system.completions`.** Lists endpoint keywords without
  clause positions; ADR-0190's update of 2026-10-24 excluded them for that
  reason, which still holds.
- **Keywords from the parser's expected-token set at the caret.** Uses the
  grammar directly, but requires parsing incomplete buffers to the caret and
  pays parser warm-up on every keystroke (ADR-0084). Checking the lexical walk
  against the parser in tests avoids runtime parser cost.
- **Enter always accepts.** Simpler rule, but an automatically opened list
  swallows intentional line breaks.
- **Enter accepts whenever anything is typed.** Built first, then rejected in
  review because it replaced names the person meant to keep (turning the alias
  in `FROM parts p` into `PREWHERE`, and `SELECT id` into `identity(` before
  table columns arrived).

## Status

Accepted 2026-12-26. Implemented on 2026-12-21 across
SD1–SD8, with fixes from a 2026-12-22 build review (keyword-named columns,
untested grammar positions, word spacing on accept, and Enter alias
protection) reflected in the sections above.

Tests in [`public/db/clickhouse/dsl/sqlcomplete`](../../public/db/clickhouse/dsl/sqlcomplete)
cover matching, accept edits, and grammar-validated keyword offers. Tests in
[`public/thestack/imzero2/egui2/widgets/sqleditor`](../../public/thestack/imzero2/egui2/widgets/sqleditor)
cover the popup state machine against scripted keys. Wiring in
[`apps/play`](../../apps/play) is covered by unit tests and the headless scene
[`apps/play/scenes/completion-pane/04_list.scene.md`](../../apps/play/scenes/completion-pane/04_list.scene.md),
which types into the headless host, accepts with Enter and Tab, and checks the
buffer. Visual inspection of the popup has been done from scene captures only,
without an interactive desktop session.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-12-27 — The parts are one, and a second window holds it

The engine, its probes of the server, the list and the findings are one part,
`play.SqlAssist`, which another window's editor can hold: it is given the tables
that window has beside the server's. The notebook's open query uses it
([ADR-0433](./0433-one-notebook-window.md)). It stays in play's package because
the vocabulary and the catalog it reads are there. What is offered, how it is
ranked and which keys the list takes are unchanged.

## References

- [ADR-0190](./0190-sqleditor-exact-completion-context.md): the caret model,
  argument domains, sources of truth, and docked pane this builds on.
- [ADR-0147](./0147-sqleditor-widget-and-completion.md): the editor widget and
  key-capture mechanism.
- [ADR-0130](./0130-imzero2-textedit-highlight-seam.md): the caret geometry used
  to position the popup windows.
- [ADR-0334](./0334-mdedit-blocks-over-the-source.md) §SD4: caret-anchored
  popups in mdedit.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md):
  the widget contract `Completion` follows.
- [ADR-0433](./0433-one-notebook-window.md) §SD2: text-field Escape capture.
