---
name: doc-revision
description: "Use when revising or auditing Markdown documentation in boxer for factual accuracy, clarity, balanced breadth and depth, human voice, and durability. Complements doc/DOCUMENTATION_STANDARD.md with a repeatable six-pass editorial workflow."
type: how-to
audience: contributor or agent revising Markdown documentation in boxer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Revising Markdown documentation

This skill is a six-pass editorial workflow for revising existing Markdown
documents in `boxer`. It complements
[`doc/DOCUMENTATION_STANDARD.md`](../../DOCUMENTATION_STANDARD.md): the standard
defines document types, front-matter, and lint rules, while this page defines
how to audit and rewrite prose so it stays accurate, concise, readable, and
durable.

Run the six passes in order. Trying to fix facts, structure, clarity, voice, and
aging numbers in a single edit usually leaves subtle AI phrasing tics and stale
figures behind.

**Scope note for ADRs.** Accepted ADRs follow the three-tier edit rules in
[`doc/DOCUMENTATION_STANDARD.md`](../../DOCUMENTATION_STANDARD.md#editing-adrs-three-tiers).
Apply this full workflow to overview docs, explanations, how-tos, references,
and `proposed` drafts.

## Pass 1: Ground-truth and link audit

Verify facts and inbound links before changing a word of prose.

1. **Check claims against the codebase.** Verify workflows under
   `.github/workflows/`, lint steps in
   [`scripts/ci/lint.sh`](../../../scripts/ci/lint.sh), toolchain floors in
   [`go.mod`](../../../go.mod), `rust/*/Cargo.toml`, and
   [`public/db/clickhouse/chversion`](../../../public/db/clickhouse/chversion),
   and live registries such as
   [`public/gov/gate`](../../../public/gov/gate) and
   [`doc/env-vars.md`](../../env-vars.md).
2. **Verify every ADR reference on disk.** Never guess an ADR filename slug.
   Confirm both the exact filename and the `status:` line in front-matter. Per
   [`doc/DOCUMENTATION_STANDARD.md`](../../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way),
   name the state whenever citing a non-`accepted` ADR (for example, `proposed`
   or `superseded by ADR-XXXX`).
3. **Collect inbound `#anchor` links.** Find every link in the repository that
   points into the target files with a heading anchor so heading renames do not
   break inbound references.
4. **Record a baseline lint run.**

```sh
# 1. Baseline doclint on the target files
./boxer.sh gov doclint --min-severity info <file1.md> <file2.md>

# 2. Verify exact ADR filenames and front-matter statuses
ls doc/adr/<NNNN>-*.md
rg '^status:' doc/adr/<NNNN>-*.md

# 3. Find inbound anchor links to a target filename across the repo
rg 'target-file\.md#[a-z0-9-]+' -g '*.md' -g '!vendor/**'
```

## Pass 2: Structure and balanced breadth/depth

Fix the document's outline before polishing individual sentences.

- **Equalize peer sections.** Give comparable subsystems or topics comparable
  depth and weight. Trim sections that dive into implementation trivia while
  peer sections stay high-level.
- **Group flat dumps.** Turn long flat lists of packages, commands, or flags
  into conceptual layers or a scannable table.
- **Keep overviews current without status logs.** Add major shipped subsystems
  that are missing from top-level overviews. Remove historical play-by-play
  (milestone logs, date-by-date migration recitals) and perishable status
  inventories. Link to [`doc/adr/INDEX.md`](../../adr/INDEX.md) or live tooling
  when readers need current status.
- **Lead with caveats.** Put maturity, stability, and scope caveats ahead of
  installation or quickstart steps.

## Pass 3: Sentence-level clarity

Read the revised structure once purely for comprehension.

- **Split marathon sentences.** Break up sentences over roughly 40 words,
  stacked semicolons, and nested parentheticals into short, direct sentences.
- **Plain English before house terms.** Explain what a mechanism does in
  ordinary language first, then name the internal package, symbol, or project
  term. A newcomer should grasp the sentence before looking up a name.
- **Break up walls of text.** Split dense paragraphs (roughly 100 words or more)
  into shorter paragraphs, numbered stages, or crisp bullets.

## Pass 4: Human voice (anti-Claudism pass)

AI-assisted edits tend to repeat recognizable rhetorical tics. Strip them in a
dedicated pass so the text reads like a person explaining a system to a peer.

- **Remove prose em-dashes.** Replace em-dashes in normal prose with periods,
  commas, colons, or parentheses. Keep em-dashes only where a repository rule
  requires them:
  - the mandatory `DL004` draft/proposed banner,
  - ADR sub-item declarations (`SD1`, `M1`), and
  - existing heading titles whose `#anchor` other documents link to.
- **Cut antithesis crutches.** Rewrite habitual `not X, but Y`, `not X; Y`, and
  `rather than` sentences into direct positive statements of what the system
  does.
- **Replace repeated abstract nouns and filler verbs.** Watch for vague
  favourites (*posture*, *machinery*, *payoff*, *seam*, *chokepoint*,
  *substrate*, *shape*, *surface*, *enacted by*, *amortizes*, *compounding*,
  *carries*, *sits*, *lands*, *rides*) and substitute concrete nouns and plain
  verbs.
- **Drop formulaic openers and clever labels.** Delete wind-ups such as
  *"In short."*, *"The payoff is that..."*, *"The trade-off is explicit:"*, and
  *"Put differently:"*. Prefer plain labels (*Gains / Costs / Examples* or
  *Pros / Cons*) over stylized ones (*Buys / Costs / Enacted by* or
  *For / Against*).
- **Cut self-praise and undated time words.** Remove evaluative adjectives
  (*robust*, *comprehensive*, *production-grade*, *elegant*, *modern*) and
  undated time words (*today*, *currently*, *for now*, *not yet*, *will be*).
  Rewrite as durable present-tense statements or attach an explicit date (see
  [`doc/DOCUMENTATION_STANDARD.md §4`](../../DOCUMENTATION_STANDARD.md#4-writing-rules)).

## Pass 5: Aging-figure filter

Overly specific numbers age quickly and distract human readers from the design
point. Sort every number into one of two buckets:

| Bucket | Examples | Action |
| --- | --- | --- |
| Keep | Toolchain floors enforced in [`go.mod`](../../../go.mod), `rust/*/Cargo.toml`, or [`public/db/clickhouse/chversion`](../../../public/db/clickhouse/chversion); fixed wire/protocol constants (such as WebSocket channel IDs); dated trial citations that quote §0 with both compared arms ([`doc/trials/README.md`](../../trials/README.md#citing-a-trial)) | Keep verbatim and verify against the source of truth |
| Generalize | Exact image or binary sizes (for example, `118 MB image` -> `small container image`); per-frame millisecond decimals; RAM deltas; pixel-diff percentages; hardcoded lint-step or check counts; default pool sizes or caps; fuzz durations | State the qualitative trade-off in prose and link to the ADR, how-to, or trial under [`doc/trials/`](../../trials/README.md) that owns the dated figure |

## Pass 6: Mechanical verification and review hygiene

Run automated checks and a final sweep before handing the diff to a human
reviewer.

1. **Run `doclint`.** Confirm zero errors and zero new warnings on every edited
   file:

```sh
./boxer.sh gov doclint --min-severity info <file1.md> <file2.md>
```

   Common rules that catch editorial slips
   ([`doc/DOCUMENTATION_STANDARD.md §8`](../../DOCUMENTATION_STANDARD.md#8-enforcement)):
   - `DL006`: never use a bare directory name as Markdown link text; use the
     repo-relative path or full Go import path.
   - `DL007`: every in-repo Markdown link must resolve to an existing
     git-tracked file or directory.
   - `DL016`: no `<file>.go:<line>` line-number pins; name the symbol and link
     the file.
   - `DL017`: every bare backticked in-repo path must resolve to a git-tracked
     file or directory (templates containing `<...>`, `*`, `{`, or `$` are
     skipped).
   - `DL018`: avoid linking from a `stable` or `accepted` doc to a `proposed`
     ADR.
2. **Re-check inbound anchors.** Verify every `#anchor` collected in Pass 1
   still matches a heading in the revised file.
3. **Run targeted prose scans.** Check edited files for stray em-dashes,
   undated time words (include `\byet\b` to catch line-wrapped `not\nyet`),
   aging micro-figures, and private path leaks (`/home/...`, sibling repo names,
   personal details):

```sh
# Stray em-dashes (inspect hits outside draft banners and ADR sub-items)
rg '—' <file1.md> <file2.md>

# Undated time words (also check line-wrapped "not\nyet")
rg -i '\b(today|currently|for now|not yet|will be|yet)\b' <file1.md> <file2.md>

# Potentially aging micro-figures (inspect against Pass 5 rules)
rg '\b[0-9]+(\.[0-9]+)?\s*(MB|KB|GB|ms|µs|us|%)\b' <file1.md> <file2.md>

# Private path leaks (this repository is public)
rg '/home/|/Users/' <file1.md> <file2.md>
```

4. **Leave review stamps untouched.** On `status: stable` documents, keep the
   existing `reviewed-by` and `reviewed-date` fields unchanged. `DL015` compares
   `reviewed-date` against git history so a human owner sees that the edited
   document awaits sign-off.
5. **Leave changes uncommitted unless asked.** Keep edits in the working tree
   for review, and follow the staging and commit rules in
   [`AGENTS.md`](../../../AGENTS.md#version-control) when asked to commit.

## Quick checklist

- [ ] Claims verified against workflows, scripts, registries, and source files
- [ ] Every ADR filename and `status:` verified on disk; non-`accepted` states named
- [ ] Inbound `#anchor` links checked before and after editing
- [ ] Peer sections balanced in depth; flat lists grouped; historical play-by-play cut
- [ ] Long sentences split; plain English precedes house terms and internal symbols
- [ ] Prose em-dashes, antithesis crutches, abstract filler words, self-praise, and undated time words removed
- [ ] Aging micro-figures generalized with links to owning ADRs or trials
- [ ] `./boxer.sh gov doclint --min-severity info <files>` passes with zero errors and zero new warnings
- [ ] No private paths or personal context leaked
- [ ] `reviewed-by` and `reviewed-date` left untouched on `status: stable` docs
