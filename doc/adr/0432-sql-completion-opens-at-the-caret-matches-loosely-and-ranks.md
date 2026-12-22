---
type: adr
status: proposed
date: 2026-12-21
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0432: SQL completion opens at the caret, matches loosely and ranks

## Context

[ADR-0190](./0190-sqleditor-exact-completion-context.md) built completion in
the SQL editor as a pane: a table docked beside the editor that shows the
domain at the caret, a match state computed case-sensitively as *none*,
*prefix* or *exact*, a click that inserts the rest of a candidate, and one
captured key — Tab, shell-style, up to the longest common prefix.

The engine behind it is exact about *what* may stand at a position. What a
person meets while typing is less direct:

- The answer is in another part of the window. Reading it means looking away
  from the caret, and choosing from it means the pointer.
- The typed text has to be a case-exact prefix. `todatetime` matches nothing,
  and neither does `tdt`.
- Tab stops at the common prefix of several candidates, so it rarely finishes
  a name.
- Keywords are not offered (ADR-0190 leaves them out of scope as A12), and
  inside a call the vocabulary does not declare — most of an endpoint's
  functions — the engine is silent.

Editors a person brings habits from agree on a different shape: a list at the
caret that opens while typing, moved with the arrow keys, accepted with Enter
or Tab and closed with Escape; matching that tolerates case and skipped
letters, with the matched letters shown; an accept that writes the whole name;
a line that names the parameters of the call the caret is in.

The toolkit already carries what such a list needs. The editor's text field
reports where the caret is drawn (ADR-0130), captures named keys while it has
the focus (ADR-0147 §SD10), and mdedit anchors popups at the caret the same
way (ADR-0334 §SD4).

## Decision

Completion gets a list at the caret and a signature hint, loose matching with
a ranking, an accept that replaces the token, and keywords. ADR-0190's engine,
its sources of truth, its silent reasons, its editor tint and its pane stand.
This amends ADR-0190 §SD8 (the match state), replaces its §SD10 (the suffix
insert and the shell-style Tab), discharges its A12 (keywords per clause) and
changes what it says about a call with no declared signature.

### SD1 — A list at the caret; the pane stays as the reference

`sqleditor.Completion` is a semi-retained widget (ADR-0267) beside the editor.
It draws two windows without a title bar, placed by the caret's reported
geometry: the list under the caret's row, its left edge at the start of the
token, and the hint above the row. Neither takes the keyboard focus. The
keys that drive the list are captured by the editor's text field, and only on
frames where the list has a use for them, so the arrows move the caret, Enter
breaks the line and Tab inserts a tab the rest of the time.

The pane keeps the job ADR-0190 §SD8 gives it — to say what the argument *is*,
with provenance and a line of documentation for every member — and stops being
the way to complete. A click on one of its matching rows applies the same edit
the list would.

No IDL or host change is made: the windows, the key capture and the caret
geometry are existing bindings, and the buffer edit is done on the Go side of
the binding.

### SD2 — Matching is loose; ranking is by match quality, then nearness

ADR-0190 §SD1 stands: a candidate comes only from a source of truth. Loose
matching selects among those candidates and adds none.

`sqlcomplete.MatchText` places a candidate in the first tier that holds:

1. the typed text equals the name;
2. it equals the name ignoring case;
3. it is a prefix of the name;
4. it is a prefix ignoring case;
5. each of its letters is the start of one of the name's words or runs on from
   the letter matched before it, in order — `tdt` and `datetime` for
   `toDateTime`, `lwc` for `LW_COMPONENT`; a word starts after a separator, at
   a capital after a lower-case letter or a digit, at a capital that opens a
   lower-case run inside capitals, and at a digit after a letter;
6. its letters occur in the name in order, the first of them at the start of a
   word.

Only ASCII case is ignored. A name with letters beyond ASCII is matched a
letter at a time all the same, so the emphasised part of a name is always
whole letters.

Within a tier the nearer candidate comes first (`Item.Near`): a name of the
statement — its columns, aliases and sources — before the build's vocabulary,
before what the endpoint has at large. In the two loose tiers a shorter name
then comes before a longer one. The provider's own order settles what is left,
and is the whole order when nothing is typed, after nearness.

Tiers were chosen over a numeric score because each can be stated in a
sentence and pinned by a test; a score needs weights, and the weights need
tuning against use nobody has recorded.

The match state the editor tints with is unchanged in what it claims:
`Result.Exact` is still the candidate equal to the whole token, case included,
and validation of literals away from the caret is untouched. `MatchPrefix`
becomes `MatchPartial`, since a match is no longer always a prefix.

### SD3 — Accepting replaces the whole token

`Result.Accept` returns an edit — a range of the statement, the text to put
there and the caret after it — where ADR-0190 §SD10 returned a suffix to
insert at the caret. The range is the token under the caret, so the text
written is the candidate's spelling whatever case or letters were typed, and a
caret in the middle of a token completes it rather than splitting it.

What is written around the name follows from the position:

- inside an unterminated string literal the closing quote is added, and the
  rest of a word the caret stands in goes with the token; where a quote
  already follows, the caret steps over it;
- a function name gets its opening parenthesis unless one follows, and the
  caret steps into one that follows directly;
- a keyword gets the space that separates it from what comes next, unless a
  line break, a closing parenthesis, a comma or a semicolon follows. A keyword
  of several words whose later words are already there — `ord` in front of
  `BY` — gets only the missing ones;
- a keyword is written in upper case when the person typed a capital,
  otherwise in the case of the statement's keywords, and where the statement
  has none yet in the case of the letters typed. The statement's case is read
  from clause words and operators only: the lexer also calls a column named
  `date` and a function named `if` keywords, and those say nothing about it;
- where nothing is replaced and something stands directly before the caret —
  the `IS` of `a IS` — a space sets the candidate apart from it;
- a member of a literal vocabulary is quoted only where a call's argument
  takes a literal and none is open, and written in front of a literal that is
  already there it replaces that literal; after `FORMAT` or in `SETTINGS` it
  is a bare word.

The edit is in the coordinates of the buffer the engine was asked about.
`Editor.Replace` applies it to the bound view and asks the text field for the
caret and the focus, after which the embedder binds the editor again so that
the rest of the frame reads one buffer and one caret.

### SD4 — When the list opens, and which keys it takes

The list opens when the person typed while the editor held the focus — text
was put into the buffer that ends at the caret, or a candidate was accepted —
and the engine offers something, and either something is typed or the position
is one where the choice is closed: a literal argument's vocabulary, a member
after a dot, the word that must follow another (`GROUP` then `BY`). It does
not open on caret movement, on a deletion, on a buffer changed from somewhere
other than the caret, or at an empty expression position, where it would list
everything on every space. A list whose caret is scrolled out of the editor's
view is not drawn and takes no keys.

Ctrl+Space opens it anywhere, and is the one case where it stays open with
nothing in it, to show the engine's reason for offering nothing.

Escape closes it for the token it was opened on; typing more of the same token
does not bring it back, and erasing the token ends the dismissal. A token just
accepted is not offered again. With the list closed Escape is the editor's own
key again and leaves the field, as it did before; the hint is shown only while
the editor has the focus.

The arrow and page keys move the selection, which starts at the best match and
returns there when the typed text changes. Tab accepts whenever the list is
open. Enter accepts when the person asked for the list, moved in it, or has
typed something that can only be a reach for a candidate. It stays a line
break:

- where nothing is typed, so an eagerly opened list never swallows one;
- where the token already is the candidate — a keyword in either case — so
  `FROM` followed by Enter is a new line;
- where the typed word may be a name of the person's own, which the engine
  cannot know (`Result.OwnName`): an alias behind a table or a selected
  expression, and any word at an expression position while no table's columns
  are among the candidates. `FROM orders o` followed by Enter keeps the alias
  and does not become `ORDER BY`. The price is that `FROM t wh` followed by
  Enter is a line break as well; Tab accepts there, and behind an alias Enter
  does.

Capturing Enter takes the embedder's Enter chords with it; the list hands them
back, and play routes Ctrl+Enter to Run as before.

Keys arrive a frame after the press and act on the answer for the buffer of
the frame they arrive in. A letter and the Tab behind it can arrive together,
and the Tab then accepts the best match of what the letter made. Enter is
judged again on arrival: where it no longer accepts — the letter before it
completed the token, or closed the list — the list hands it back as the line
break it was, for the embedder to apply. A Tab with nothing left to accept is
dropped. A click names a row that was drawn, so it counts only while the
buffer is the one the row was drawn for; the same holds for a click in the
pane.

### SD5 — Keywords per clause, pinned by the grammar

A lexical walk over the statement up to the caret tracks the clause it is in,
per parenthesis level, and classifies the position: the start of a statement
or subquery, where an operand is expected, after an operand, after a word that
needs a partner, or where a name of the person's own goes. From that it offers
the operators that may follow an operand, the rest of the current clause, the
clauses that may still come in their order, and the words that open an
operand.

The lexer calls several hundred words keywords, and a query uses most of them
as names: `id`, `date`, `type`, `events`. The walk takes a word for a keyword
only when it has a rule for that word and the word does not follow a dot;
every other word is a name.

What is written after the caret bounds the offer as well. A clause that
already follows is not offered, and neither is the word that stands right
after the caret. In the middle of an item — before an operator, a comma or
another operand — only what fits in front of that token is offered, which
before an operator is nothing.

The walk works on tokens, so it answers on a buffer that does not parse, which
is when completion is asked for. Its claim to being a source of truth in
ADR-0190 §SD1's sense is a test: for a list of positions, every keyword
offered is written into the statement with a filler behind it and the result
must parse with grammar1. A keyword the grammar would refuse there fails the
test rather than reaching a person. The claim reaches as far as the list does:
a construct the test does not place the caret in is one where a wrong offer
can still appear.

Where the walk cannot tell what follows it offers nothing: inside a string
literal, after a member dot, inside `CAST(… AS`, and where a declared argument
takes a literal. After `AS` the engine says that a name of the person's own
goes there, and after `SAMPLE`, `OFFSET` and a setting's `=` that a value of
their own does. A closed vocabulary is offered once: behind the format's name
or a setting's name the answer is a silence, not the list again. Inside
`OVER (…)` the offer is the window's own `PARTITION BY` and `ORDER BY`; frame
clauses, `WINDOW` and `QUALIFY` are not offered.

Beside the keywords, the walk reports where a bare name may follow an operand
— an alias written without `AS` — which is what §SD4's rule for Enter reads.

### SD6 — A call the vocabulary does not declare takes expressions

ADR-0190 offered nothing inside a call with no declared signature. Any
function's argument is at least an expression, so the engine now answers such
an argument as it does a bare expression position. A declared parameter still
narrows the answer to its domain.

play's expression provider no longer holds the whole answer back while the
listing of the statement's table has not landed. Without it the columns are
missing and the functions and vocabulary are offered; a table the endpoint
does not have would otherwise keep the list shut for the rest of the
statement. `complete_sql` names the missing listing in `not_ready` as before.

A listing that lands after the last keystroke reaches the list without another
key: play asks its open catalogue questions again on every frame, and draws
frames while one is in flight.

### SD7 — The statement's own names

Where an expression is expected, the statement's aliases and the names its
sources go by are candidates; where a table is, its common table expressions
are. They come from the scope tier's parse (ADR-0190 §SD3), carry "this
statement" as provenance and rank nearest.

### SD8 — A signature hint for declared calls

Inside a call the vocabulary declares, a line above the caret's row shows the
call with its parameters, the one the caret is in emphasised, and names that
parameter's domain. The parameters are the vocabulary's own
(`sqlvocab.Function.Params`). A function known only from the endpoint's
listing has no declared parameters and gets no hint.

## Consequences

- `sqlcomplete.Result` loses `Prefix` and `TabCompletion` and gains `Typed`,
  `Matches`, `Keywords`, `Eager`, `OwnName`, `Signature`, `Accept` and
  `Written`.
  `sqleditor.PaneResult` reports an edit where it reported a suffix.
  Embedders of the pane follow; in this repository that is play and the
  widget demo.
- `complete_sql` is at version 2: its candidates are the ranked matches, its
  match state says `partial` where it said `prefix`, and it reports keywords.
- The engine lexes the statement once more per answer, for the keyword walk,
  and ranks every candidate of the domain against the typed text. play asks
  once per change of buffer or caret, not per frame. No trial measures it.
- **Escape costs the editor its focus for a moment.** The host drops a text
  field's focus on Escape before the field's key capture runs, so the key
  never arrives. The list reads the loss — focus gone with no click outside
  the field, while the list is open — as the Escape, and asks the embedder to
  give the focus back. Tab cannot be the cause, since the list holds it while
  open. A shortcut that moves the focus elsewhere while the list is open looks
  the same; play declines to take the focus back while another window of the
  shell is the active one, which covers the case it can see.
- Loose matching makes the pane's "matching rows" a wider set than the prefix
  rows it marked before.
- A case-exact prefix ranks above a prefix in another case whatever their
  nearness: `tod` selects the endpoint's `today` before a column `toDate`
  would be. That is §SD2's order read literally, and it is kept.
- Enter does less than in editors where it always accepts: after a table or a
  selected expression that has no alias, a typed keyword is taken with Tab.

Deferred:

- the host keeping the focus while Escape is captured, declared through the
  text field's focus filter as a frame's capture already declares it; this
  removes the refocus above, would let Escape close the hint without leaving
  the editor, and needs a host change;
- scrolling the list with the wheel, and flipping it above the caret near the
  bottom of the window (the host keeps the window on screen, which can cover
  the caret's row);
- back-quoting an identifier that needs it;
- a signature hint for endpoint functions, from `system.functions`;
- a documentation panel beside the list — the pane carries that text;
- Ctrl+Space where the platform takes the chord;
- Shift+Enter while the list holds Enter, which is dropped;
- `WINDOW`, `QUALIFY` and window frames;
- whether the host keeps state for each place the list has been anchored at:
  a moved anchor is a new window to the host, as it is for the block editor's
  overlays, and nobody has measured what a long session leaves behind;
- a word-start match that backtracks: the walk is greedy, so a name whose
  early letters also match later ones can fall to the subsequence tier.

## Alternatives considered

- **Keeping the pane as the only surface and adding keys to it.** No new
  widget, and a driver can already assert its rows. The answer stays away
  from the caret, which is the complaint.
- **A popup built on the host side.** It could own the focus and the
  placement, and would not need the refocus after Escape. The candidates, the
  ranking and the accept live in Go either way, and it needs an IDL node and
  a host rebuild. The list here is drawn from existing bindings.
- **A numeric fuzzy score.** Finer ordering among loose matches, at the cost
  of weights nobody can state a reason for. Tiers can be revisited when use
  shows a wrong order.
- **Case-insensitive prefix only.** The smallest change that fixes
  `todatetime`, and the cheapest to explain. It leaves the endpoint's long
  camel-case names to be typed nearly whole.
- **Keywords from `system.completions`.** The endpoint lists its keywords but
  not where each may stand; ADR-0190's update of 2026-10-24 kept them out for
  that reason, and it still holds.
- **Keywords from the parser's expected-token set at the caret.** It is the
  grammar's own answer, but it needs a parse that reaches the caret on a
  buffer that usually does not parse there, and it costs the parser's warm-up
  per keystroke (ADR-0084). The walk is checked against the parser in a test
  instead.
- **Enter always accepts.** One rule fewer. A list that opened on its own
  would then eat line breaks, which is the behaviour that makes people turn
  completion off.
- **Enter accepts wherever something is typed.** This was the first rule
  built. A review found it replacing names the person meant to keep: the
  alias in `FROM parts p` became `PREWHERE`, and `SELECT id` became
  `identity(` before the table's columns were known.

## Status

Proposed 2026-12-21 and built the same day. A review of the build on
2026-12-22 found the keyword walk misreading keyword-named columns, offers the
grammar refuses in constructs the test did not cover, accepts that ran words
together, and Enter replacing aliases; the sections above describe the
behaviour after those were fixed. The engine's matching, accept and keyword
walk are covered by the tests of `sqlcomplete`, including the parse of every
offered keyword; the list's state machine by the tests of `sqleditor` against
scripted keys; play's wiring by its tests and by the scene
`apps/play/scenes/completion-pane/04_list.scene.md`, which types into the
headless host, accepts with Enter and Tab and checks the buffer. The list was
not used by a person at a desktop host, and its look was judged from the
scene's captures only.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0190](./0190-sqleditor-exact-completion-context.md) — the caret model,
  the argument domains, the sources of truth and the pane this builds on.
- [ADR-0147](./0147-sqleditor-widget-and-completion.md) — the
  editor widget and the key-capture mechanism.
- [ADR-0130](./0130-imzero2-textedit-highlight-seam.md) — the
  caret geometry the windows are placed by.
- [ADR-0334](./0334-mdedit-blocks-over-the-source.md) §SD4 —
  the popups at the caret in mdedit.
- [ADR-0267](./0267-imzero2-go-widget-api-contract-immediate-and-semi-retained.md)
  — the widget contract `Completion` follows.
