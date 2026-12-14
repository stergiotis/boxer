---
type: adr
status: proposed
date: 2026-12-14
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0425: A notebook record is sent as a play window sends it, and the frontmatter keeps the hash of what was sent

## Context

[ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
§SD10 decided that collection sends each record's statement as written:
"Play's run path bounds a result's rows and rewrites the statement, which
serve exploring and would store something other than what the statement
answers." Its consequences list the cost: a statement that relies on a
rewrite play applies on the client runs in play and not at collection.
[ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md)
took the same rule for the live reading.

What has been seen since:

- **One window, two answers.** The notebook window's Records face is a play
  instance, which rewrites; Run live and Collect in the same window did
  not. A record written with a column handle
  ([ADR-0116](./0116-play-leeway-column-handle-resolution.md)) or a macro
  answered on the Records face and was refused by the server on the other
  two.
- **The two readings of ADR-0371 §SD6 were not inverse for such a buffer.**
  A play buffer that uses a rewrite read into a notebook whose records
  could not be collected.
- **An agent writing a notebook** through the creator
  ([ADR-0424](./0424-notebook-creator-app.md)) explores in play, where the
  short spellings are what the help teaches, and then had to translate
  each statement by hand.

The reason §SD10 gave names two things. One is play's *run path*: statement
parameters, spliced expressions, selection conditions, session and
introspection tables, dispatch to more than one engine. The other is the
*pre-execute stage*
([ADR-0108](./0108-keelson-sql-pass-registry.md)), a list of
registered passes over the statement's text. This ADR is about the second
only.

The stage holds two kinds of pass:

- **Expansions** act on a spelling the server does not take: the identifier
  macros, the constructors, `gloss(…)`, `descriptiveStatistics(…)`, the
  column handles, and others. A statement that uses none of them passes
  through unchanged.
- **The canonicalising pass**, which play registers ahead of them, rewrites
  every statement into canonical form.

A hand check on 2026-12-14 against one ClickHouse 26.11 server compared the
described result of 57 statements before and after the canonicalising pass
alone. 54 kept their column names, types and rows. 3 changed the name of an
unaliased column: a ternary (`multiIf(…)` as written, `if(…)` canonical),
`IN` over a literal list (`(1, 2)` against `[1, 2]`) and a cast to a
parameterised type (the spacing of `Decimal(10, 2)`). No type and no row
changed. The corpus was written for the check and is not a trial: it shows
that the names can change, not how often.

The same day, with the expansions alone and with the canonicalising pass
ahead of them: `gloss(…)` and `descriptiveStatistics(…)` expanded either
way, and what they produced differed. After canonicalising, the alias
`gloss` minted for an expression and the `series` value
`descriptiveStatistics` returned carried the canonical quoting of their
argument (`"number"` for `number`). SD7 ends that.

## Design space (QOC)

**Question.** What does a notebook send to the server for a record?

**Options.**

- **O1 — The statement as written** (ADR-0371 §SD10 as it stood), with the
  help saying so up front.
- **O2 — What play sends:** the whole stage, canonicalising pass included.
- **O3 — The expansions only.** A statement no expansion changes is sent as
  written.
- **O4 — Expand when writing.** A command writes the expanded statement
  into the cell; collection stays as it was.

**Criteria.**

- **C1** — A plain statement stores what it answers, whatever build
  collects it.
- **C2** — One text gives one answer on every surface of the document, and
  in a play window.
- **C3** — A record may use the spellings play teaches.
- **C4** — A statement in the text can be read, and run, without boxer
  (ADR-0371 C1).
- **C5** — The window and the command line collect alike.

| | C1 | C2 | C3 | C4 | C5 |
| --- | --- | --- | --- | --- | --- |
| O1 as written | yes | no: the Records face differs | no | yes | yes |
| O2 play's stage | no: unaliased names follow the canonical form | yes | yes | where no expansion is used | yes: the command registers what a play host does |
| O3 expansions only | yes | in the document, not against a play window | yes | where no expansion is used | yes |
| O4 expand when writing | yes | no | at writing only | yes, at the price of physical names in the text | yes |

## Decision

O2, as the maintainer ruled on 2026-12-14: no notebook exists whose stored
results would have to be kept, and one rule — a statement means in a
notebook what it means in play — is worth more than C1. It amends
ADR-0371 §SD10's first bullet under *Collection* and the consequence that
follows from it, and the rule ADR-0380 took from them. The rest of both
stands: collection and the live reading keep a connection and a run path
of their own.

### SD1 — The stage, whole

Before a record's statement is sent, at collection and in a live run,
play's pre-execute stage is applied to it: the passes registered in the
process, the canonicalising pass among them, with the late-bound ones
realised against the column lists of the server the record is sent to.

### SD2 — The stage, and nothing else of play

Play's run path is not taken: no statement parameters, no spliced
expression, no selection condition, no session or introspection table, no
dispatch to another engine, no bound on rows. A record stays one `SELECT`
with no `SET` (ADR-0371 §SD6).

### SD3 — One definition

Play exports the stage for a sender that is not a play client
(`play.SendStage`). The value the late-bound passes are realised against
is put together in one place, for a play client and for that sender. A
test holds the two to the same text for the same statement.

The notebook window, the panes other apps embed and
`boxer markdown notebook` all send through it. The command registers the
passes a play host registers, so the window and the command send the same
text.

`mdnotebook` takes the rewrite as a function among its compute options and
does not import play or the registry. With none given a statement is sent
as written, which is what its tests and a host without play do.

### SD4 — A record is rewritten on its own

Each record's statement goes through the stage by itself and is then
composed with the records before it (ADR-0371 §SD8). The unit a person
wrote, the unit that is hashed and the unit an error names stay one.

The stage is made anew for each run, so a column handle is resolved
against the columns the server has at that run.

### SD5 — A step that fails is passed over, and said

The stage is best-effort, as in play: a pass that fails is skipped and the
text goes on as the passes before left it. When the server then refuses
the record, the failure lists each step that was passed over with its
reason. That is usually the mistake: a macro the stage could not expand
reaches the server as a function it does not know.

A statement the stage leaves unreadable as one `SELECT` is that record's
failure and is not sent.

### SD6 — What the frontmatter keeps

A record's `of` stays the hash of the statement as written, so staleness
(ADR-0371 §SD8) is unchanged: it follows the text.

Beside it the entry keeps `sent`, the hash of the record's statement as
the stage left it, when that differs from the written one. It makes no
record stale. It records that what the stored result came from was not the
text alone, and is what a later check that has a server would compare
against. A reader that does not know the key passes over it, so the
format's number does not move.

`boxer markdown notebook buffer --sent` prints the records as collection
sends them, for a reader who wants to run one without the tool.

### SD7 — A function is expanded before column names are resolved, and mints short names

The maintainer's ruling of 2026-12-14, for the stage wherever it is
applied, play included:

- Every function of the standard set — `gloss`, `descriptiveStatistics`
  and the others — is ordered before the pass that resolves leeway column
  handles. It reads a handle as written; the column is resolved after it.
- A name such a function mints — the alias of `gloss`, the `series` label
  of `descriptiveStatistics` — is the short one: the argument's text with
  each quoted identifier written as the name it denotes. So it holds the
  handle and not the stored column name, and it does not carry the
  quoting of the canonical form. The expression the function reads is
  kept as it came.

`gloss(`symbol:value`, 'gloss/bytes')` is sent as the stored column under
the alias `symbol:value@gloss/bytes`, and
`descriptiveStatistics(`symbol:value`)` labels its series `symbol:value`.

The sugar the canonical form removes is not put back: a ternary's short
name is `if(…)`.

### SD8 — Deferred, recorded

- A check that asks a server whether this build, against today's schema,
  would send what `sent` names.
- What a failure shows of the sent text. It names the steps passed over;
  the server's own message quotes the sent spelling.

## Alternatives

- **O1, with better help.** Built on 2026-12-14 as the first answer to the
  agent's report. It left the Records face and the other two surfaces
  apart.
- **O3.** It keeps a plain statement byte for byte and was the first
  proposal. Not taken: a notebook would then name some columns differently
  from a play window, which is the kind of difference this ADR removes,
  and there was nothing stored to protect.
- **Compose first, then rewrite.** That is what the Records face sends,
  one statement for the whole buffer. Rejected for SD4's reason; it would
  also rewrite an earlier record again for every later one.

## Consequences

### Positive

- A statement that answers in a play window answers in a live run and at
  collection, under the same column names, and the other way round.
- A record can state a column's format where it computes it
  (`gloss(bytes, 'gloss/bytes')`) and read leeway columns by handle.
- A refused macro is reported with the step that could not expand it.

### Negative

- What is stored for a record depends on the passes of the build that
  collected it, and for a handle on the server's column list that day.
  `sent` records that, not what the passes were.
- An unaliased column takes the name of its canonical form, which for some
  expressions is not the name the written form would get (Context). A
  presentation cell and a figure name a record's columns, so a column that
  is read by name wants an alias.
- A statement that uses an expansion is not ClickHouse SQL. A reader
  without the tool can read it and cannot run it; `buffer --sent` is the
  way round.
- A run whose records hold a handle asks the server for a column list per
  table first. A statement without one costs no question.
- The command line links play for the registration.

### Neutral

- Reading a sealed notebook asks no server and applies no pass, as before.
- The read-only test of a record is made on the written text, as play
  makes it on the buffer; the live reading's connection is read-only.

## Open questions

- **Q1 — Handles on a record.** The resolver knows the server's tables. A
  later record that reads an earlier one sees stored column names, and a
  handle on them is not resolved.

## Verification plan — Tier 1

- **Lane.** The default `go test` of `mdnotebook`, `apps/play`,
  `apps/notebook` and the command's package; one scene on the headless
  host with a ClickHouse server.
- **What would fail.**
  - The library: a record is sent as its rewrite leaves it and a later
    record carries the rewritten earlier one; `of` is the written text's
    hash and `sent` the sent one's, kept only where they differ, read
    back, and stable over a second collection; nothing is stale for it;
    a failed record lists what the rewrite passed over, with every record
    judged and with the first failure ending the run; a rewrite that
    leaves no record fails that record alone.
  - Play: the exported stage and a play client make the same text of a
    plain statement, a ternary, a cast, `gloss(…)`,
    `descriptiveStatistics(…)`, a `WITH` list and a column handle, over a
    stand-in server's column list; a failing pass is named; without
    column lists the late-bound passes are left out.
  - The names: the short text of a node; the alias `gloss` mints and the
    label `descriptiveStatistics` gives, for a quoted column, an
    expression and a handle; every unit of the standard set ordered
    before the handle resolver; the whole stage over a stand-in leeway
    column list, giving a short name over the stored column.
  - The window: a live run sends every record through its rewrite, and a
    failure shows what was passed over.
  - The command: `buffer --sent` prints the canonical spelling and asks
    the server nothing for a notebook without a handle.
  - The scene
    [chat-notebookcreator](../../apps/notebookcreator/scenes/chat-notebookcreator.scene.md):
    a record with `gloss(…)` runs and its figures are cited.
- **Gap.** No test holds the canonicalising pass's column names to a
  server; the hand check of the Context is the evidence there is. A column
  handle is tested against a stand-in column list, not a leeway table on a
  server.

## Status

Proposed 2026-12-14 and built the same day, on the maintainer's rulings
for O2, for `sent` and for SD7. The verification plan holds in the tests of the
packages it names. The scene passed against a private server, whose query
log showed the first record arriving in canonical form with
`gloss(…)` expanded to its alias. Not verified: the items of the gap.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md) §SD6, §SD8, §SD10 — the buffer's two readings, collection, and the rule amended here
- [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md) — the live reading, which sends what collection sends
- [ADR-0424](./0424-notebook-creator-app.md) §SD3 — the creator, whose help states the rule
- [ADR-0108](./0108-keelson-sql-pass-registry.md) — the pre-execute stage and, in its update of 2026-07-13, the late-bound passes
- [ADR-0116](./0116-play-leeway-column-handle-resolution.md) — column handles
- [ADR-0161](./0161-play-distribution-panel.md), [ADR-0186](./0186-play-gloss-catalog.md) §SD7 — the two functions whose minted names SD7 changes
