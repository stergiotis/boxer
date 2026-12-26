---
type: adr
status: accepted
date: 2026-12-14
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-26
---

# ADR-0425: A notebook record is sent as a play window sends it, and the frontmatter keeps the hash of what was sent

## Context

Before play sends a statement, it rewrites the text: macros and leeway column
handles become plain ClickHouse SQL. A notebook did not. Under
[ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
§SD10, collecting a notebook's results sent each record's statement as
written, and
[ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md) took the same rule for a live run. This caused three problems:

- **One window gave two answers.** The notebook window showed its records in a
  play pane, which rewrites. *Run live* and *Collect* in the same window did
  not. A record with a column handle
  ([ADR-0116](./0116-play-leeway-column-handle-resolution.md)) or a macro was
  answered in the pane and refused by the server elsewhere.
- **A play buffer could become a notebook that could not be collected**, when
  the buffer used a rewrite.
- **An agent had to translate by hand.** It explored in play, whose help
  teaches the short spellings, and then rewrote each statement for the
  notebook.

ADR-0371 kept notebooks away from play's rewriting because a stored result
should be what the statement answers. That reason covers two separate things:

- **Play's run path**: statement parameters, spliced expressions, selection
  conditions, session and introspection tables, a bound on rows, and dispatch
  to other engines.
- **The pre-execute stage**
  ([ADR-0108](./0108-keelson-sql-pass-registry.md)): a list of registered
  passes over the statement's text.

This ADR changes the rule for the stage only. The stage has two kinds of pass:

- **Expansions** replace a spelling the server does not know, such as an
  identifier macro, `gloss(…)`, `descriptiveStatistics(…)` or a column handle.
  A statement that uses none of them passes through unchanged.
- **The canonicalising pass** runs first and rewrites every statement into one
  canonical form.

### What the canonicalising pass changes

A hand check on 2026-12-14 ran 57 statements against one ClickHouse 26.11
server, with and without that pass. Types and rows were the same for all. 54
kept their column names. The other 3 had an unaliased column that was named
differently:

- a ternary: `multiIf(…)` as written, `if(…)` canonical;
- `IN` over a literal list: `(1, 2)` against `[1, 2]`;
- a cast to a parameterised type: the spacing of `Decimal(10, 2)`.

The statements were written for the check. They show that names can change, and
say nothing about how often.

The pass also changed the names that two functions make up. The alias from
`gloss` and the `series` value from `descriptiveStatistics` took on the
canonical quoting of their argument (`"number"` for `number`). SD7 ends that.

## Options

What does a notebook send to the server for a record?

- **O1: the statement as written**, with the help saying so.
- **O2: what play sends**, the whole stage.
- **O3: the expansions only**, so a statement that uses none is sent as
  written.
- **O4: expand when writing.** A command puts the expanded statement in the
  cell, and collection sends the cell as it is.

| | O1 | O2 | O3 | O4 |
| --- | --- | --- | --- | --- |
| A plain statement keeps its column names, whatever build collects it | yes | no | yes | yes |
| One text gives one answer everywhere, play included | no | yes | in the notebook, not against play | no |
| A record may use the spellings play teaches | no | yes | yes | only while writing |
| The text runs without boxer | yes | if it uses no expansion | if it uses no expansion | yes, with stored column names in it |
| The window and the command line collect alike | yes | yes | yes | yes |

## Decision

O2, by the maintainer's ruling of 2026-12-14: a statement means in a notebook
what it means in play. That rule is worth more than stable names for unaliased
columns, and no notebook existed whose stored results had to be protected.

This amends ADR-0371 §SD10, the first bullet under *Collection* and the
consequence drawn from it, and the rule ADR-0380 took from them.

### SD1 — The whole stage is applied ✓

Collection and a live run apply play's pre-execute stage to each record's
statement before sending it. That is every pass registered in the process, the
canonicalising pass included. Passes that need the server's column lists, such
as the one for column handles, get them from the server the record is sent to.

### SD2 — Nothing else of play is applied ✓

A notebook keeps a connection and a run path of its own, without any part of
play's run path listed in the Context. A record stays one `SELECT` with no
`SET` (ADR-0371 §SD6).

### SD3 — One definition ✓

Play exports the stage for senders outside a play window (`play.SendStage`). A
test holds it to the text a play client makes of the same statement.

The notebook window, the panes other apps embed, and the
`boxer markdown notebook` command all send through it. The command registers
the same passes as a play host, so all of them send the same text.

The `mdnotebook` library takes the rewrite as a function and does not import
play. Without one it sends statements as written.

### SD4 — A record is rewritten on its own ✓

Each record's statement goes through the stage by itself, and is then combined
with the records before it (ADR-0371 §SD8). What a person wrote, what is hashed,
and what an error names stay the same unit.

The stage is made anew for each run, so column handles are resolved against
the server's columns at that time.

### SD5 — A failed step is skipped and reported ✓

As in play, a pass that fails is skipped, and the text continues as the passes
before it left it. If the server then refuses the record, the failure lists the
skipped steps with their reasons. The cause is usually there: a macro that was
not expanded reaches the server as an unknown function.

If the stage leaves something that is not one `SELECT`, the record fails and is
not sent.

### SD6 — The frontmatter keeps two hashes ✓

- **`of`** is the hash of the statement as written. Whether a result is stale
  (ADR-0371 §SD8) still depends on the text alone.
- **`sent`** is the hash of the statement as the stage left it, kept only when
  it differs from the written one. It never makes a record stale. It records
  that the stored result came from more than the text, and gives a later check
  something to compare against.

A reader that does not know `sent` ignores it, so the format's version number
stays the same. Embedded panes sealing live results via
`EmbeddedPane.LiveResults()` omit `sent` hashes, while the notebook window
preserves them via `mdnotebook.SealComputed`.

`boxer markdown notebook buffer --sent` prints the records as collection sends
them, for someone who wants to run one without the tool. It resolves column
handles against `CLICKHOUSE_ENDPOINT` (falling back to `http://localhost:8123/`
via `chclient.ConfigFromEnv`), and leaves them as written when no server
answers.

### SD7 — Functions are expanded before column handles, and make short names ✓

This holds wherever the stage is applied, play included (maintainer's ruling of
2026-12-14).

- **Order.** Every function of the standard set, such as `gloss` or
  `descriptiveStatistics`, is expanded before column handles are resolved. It
  therefore sees a handle as the person wrote it.
- **Names.** A name such a function makes up is its argument's text without the
  canonical quoting. It uses the handle in the generated name, leaving out the
  stored column name. The expression itself is left alone.

``gloss(`symbol:value`, 'gloss/bytes')`` is sent as the stored column under the
alias `symbol:value@gloss/bytes`, and
``descriptiveStatistics(`symbol:value`)`` labels its series `symbol:value`.

Other effects of the canonical form stay: a ternary's short name is `if(…)`.

### SD8 — Deferred

- A check that asks a server whether this build, against its schema,
  would still send what `sent` names.
- Showing the sent text in a failure. A failure names the skipped steps, and
  the server's own message quotes the text it received.

## Alternatives

- **O1, with better help**, was built first, on 2026-12-14. The window still
  gave two answers.
- **O3** was the first proposal. A notebook would name some columns differently
  from a play window, which is the kind of difference this ADR removes.
- **O4** puts stored column names into the text people read, and the written
  spelling is lost.
- **Combine the records first, then rewrite.** An earlier record would be
  rewritten again for every later one, and SD4's single unit would be lost.

## Consequences

### Positive

- A statement gives the same answer, under the same column names, in a play
  window, in a live run, and at collection.
- A record can state a column's format where it computes the column, and read
  leeway columns by handle.
- A refused macro is reported with the step that could not expand it.

### Negative

- A stored result depends on the passes of the build that collected it and, for
  a handle, on the server's columns at that time. `sent` records that a rewrite
  took place without listing which passes made it.
- An unaliased column may be named differently from what the written statement
  suggests. A column that a presentation cell or a figure reads by name needs
  an alias.
- A statement that uses an expansion is not plain ClickHouse SQL. Without the
  tool it can be read directly, while `buffer --sent` outputs the runnable SQL.
- A run with handles first asks the server for a column list per table.
- The command line links play.

### Neutral

- Reading a sealed notebook still asks no server and applies no pass.
- Whether a record only reads is judged on the written text, as in play. A live
  run also uses a read-only connection.

## Open question

A later record that reads an earlier one sees the stored column names. A handle
on them is not resolved, because the resolver knows only the server's tables.

## Verification plan — Tier 1

- **Lane.** Default `go test` of
  [`public/semistructured/markdown/mdnotebook`](../../public/semistructured/markdown/mdnotebook),
  [`apps/play`](../../apps/play), [`apps/notebook`](../../apps/notebook), and
  [`public/app/commands/markdown`](../../public/app/commands/markdown), plus
  one scene with a ClickHouse server.
- **What the tests hold.**
  - *Library:* the text sent for a record and for one that reads it; `of` and
    `sent`, and that `sent` makes nothing stale; the skipped steps in a failed
    record; a rewrite that leaves no record.
  - *Play:* the exported stage and a play client make the same text of the same
    statement; a failing pass is named.
  - *Names:* the names of SD7, and the order of the standard set before the
    handle resolver.
  - *Window and command:* a live run sends what the rewrite leaves, and
    `buffer --sent` prints it.
  - *Scene:*
    [03_check_a_chats_part](../../apps/notebook/scenes/03_check_a_chats_part.scene.md),
    where a record with `gloss(…)` runs and its figures are cited.
- **Gaps.** No test compares the canonicalising pass's column names with a
  server's; the hand check is the only evidence. Column handles are tested
  against a stand-in column list; no test runs them against a live leeway table
  on a server.

## Status

Accepted 2026-12-26. Implemented across SD1–SD7 on
2026-12-14 on the maintainer's rulings for O2, `sent`, and SD7, while SD8
remains deferred. The scene passed that day against a ClickHouse server whose
query log showed the first record arriving in canonical form with `gloss(…)`
expanded.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0371](./0371-sealed-notebooks-a-report-as-a-markdown-document-of-typed-cells.md)
  §SD6, §SD8, §SD10: the buffer, collection, and the rule amended here.
- [ADR-0380](./0380-live-notebooks-records-computed-when-read-and-shown-as-a-bound-notebook.md): the live run, which sends what collection sends.
- [ADR-0433](./0433-one-notebook-window.md): the notebook window this applies
  to. The creator app in which an agent met the problem,
  [ADR-0424](./0424-notebook-creator-app.md) (superseded by ADR-0433), is
  replaced by it.
- [ADR-0108](./0108-keelson-sql-pass-registry.md): the pre-execute stage, and in
  its update of 2026-07-13 the passes that need column lists.
- [ADR-0116](./0116-play-leeway-column-handle-resolution.md): column handles.
- [ADR-0161](./0161-play-distribution-panel.md),
  [ADR-0186](./0186-play-gloss-catalog.md) §SD7: the two functions whose names
  SD7 changes.
